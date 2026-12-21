package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gotd/td/tgerr"
	takapp "telegramarchivekit/internal/app"
	"telegramarchivekit/internal/platform"
)

var errPlanAccount = errors.New("当前 Telegram 账号与计划绑定的账号不同")

func (b *Bridge) bindSyncPlan(ctx context.Context, inputs []SyncPlanTargetInput) (SyncPlanBinding, error) {
	b.syncPlanBindMu.Lock()
	defer b.syncPlanBindMu.Unlock()
	root := b.facade.PublicationRoot()
	account := b.facade.AccountInfo()
	profile := b.profile.Cached(account.Namespace)
	if profile == nil || profile.UserID == 0 {
		fetched, err := b.profile.Fetch(ctx, account.Namespace, b.facade.EffectiveProxy(), 6*time.Second)
		if err != nil {
			return SyncPlanBinding{}, classifySyncPlanArchiveError(err)
		}
		profile = &fetched
	}
	binding := SyncPlanBinding{
		AccountID:    strconv.FormatInt(profile.UserID, 10),
		Namespace:    account.Namespace,
		LibraryLabel: root,
	}
	for _, input := range inputs {
		name := strings.TrimSpace(input.Name)
		if name == "" {
			name = input.Peer
		}
		binding.Targets = append(binding.Targets, SyncPlanTarget{Peer: input.Peer, Slug: input.Slug, Name: name})
	}
	if root != b.facade.PublicationRoot() {
		return SyncPlanBinding{}, takapp.ErrLibraryIdentity
	}
	binding.LibraryID = b.facade.ActivePlanLibraryID()
	if binding.LibraryID == "" {
		id, err := b.facade.RegisterCurrentLibrary()
		binding.LibraryID = id
		return binding, err
	}
	return binding, nil
}

func (b *Bridge) checkSyncPlan(ctx context.Context, plan SyncPlan) error {
	if err := b.checkSyncPlanLocal(plan); err != nil {
		return err
	}
	account := b.facade.AccountInfo()
	profile, err := b.profile.Fetch(ctx, account.Namespace, b.facade.EffectiveProxy(), 12*time.Second)
	if err != nil {
		return classifySyncPlanArchiveError(err)
	}
	if strconv.FormatInt(profile.UserID, 10) != plan.AccountID {
		return SyncPlanBlocked(SyncPlanBlockAccount, errPlanAccount.Error())
	}
	return nil
}

func (b *Bridge) checkSyncPlanLocal(plan SyncPlan) error {
	if b.facade.ActivePlanLibraryID() != plan.LibraryID {
		_, expected := b.facade.CurrentLibrarySelection()
		if expected == plan.LibraryID {
			return SyncPlanBlocked(SyncPlanBlockRemote, "等待恢复远程档案库")
		}
		return SyncPlanBlocked(SyncPlanBlockLibrary, "等待打开计划的档案库")
	}
	account := b.facade.AccountInfo()
	if account.Namespace != plan.Namespace {
		return SyncPlanBlocked(SyncPlanBlockAccount, errPlanAccount.Error())
	}
	if b.facade.LoginActive() {
		return SyncPlanBlocked(SyncPlanBlockBusy, "等待当前 Telegram 登录结束")
	}
	return nil
}

func classifySyncPlanArchiveError(err error) error {
	if err == nil || errors.Is(err, context.Canceled) {
		return err
	}
	if errors.Is(err, takapp.ErrPlanArchiveTimeout) {
		return SyncPlanBlocked(SyncPlanBlockRemote, "档案库操作超时，请检查网络盘连接后重试")
	}
	var partial *takapp.PartialMediaError
	if errors.As(err, &partial) {
		msg := fmt.Sprintf("仍有 %d 个媒体待补齐", partial.Count)
		if partial.Cause != nil {
			if strings.Contains(partial.Cause.Error(), "单文件持续返回限流") {
				msg += "（单文件持续返回限流 / 0 字节，可能已失效或受限，可查看详情并永久跳过）"
			} else if _, ok := tgerr.AsFloodWait(partial.Cause); ok {
				msg += "（Telegram 限流）"
			} else if cause := strings.TrimSpace(strings.Split(partial.Cause.Error(), "\n")[0]); cause != "" {
				if r := []rune(cause); len(r) > 80 {
					cause = string(r[:80]) + "…"
				}
				msg += "：" + cause
			}
		}
		return SyncPlanFailed(SyncPlanReasonMedia, msg)
	}
	if wait, ok := tgerr.AsFloodWait(err); ok {
		return SyncPlanTransient(SyncPlanReasonFloodWait, "Telegram 暂时限制请求频率", wait)
	}
	var download *takapp.TdlFailure
	if errors.As(err, &download) {
		switch download.Kind {
		case "auth":
			return SyncPlanBlocked(SyncPlanBlockSession, "Telegram 会话已失效，请重新登录")
		case "network":
			return SyncPlanTransient(SyncPlanReasonNetwork, "网络连接暂时不可用，正在重试", 0)
		case "content":
			return SyncPlanFailed(SyncPlanBlockTarget, "Telegram 无法读取所选媒体，可能已删除或当前账号无权访问")
		}
	}
	switch {
	case errors.Is(err, takapp.ErrOperationRunning):
		return SyncPlanBlocked(SyncPlanBlockBusy, "等待当前任务结束")
	case errors.Is(err, takapp.ErrLibraryIdentity):
		return SyncPlanBlocked(SyncPlanBlockRemote, "档案库尚未连接或身份不符")
	case errors.Is(err, takapp.ErrLibraryReadOnly), errors.Is(err, os.ErrPermission):
		return SyncPlanBlocked(SyncPlanBlockReadOnly, "档案库不可写，请检查权限")
	case errors.Is(err, takapp.ErrPlanSpace):
		return SyncPlanBlocked(SyncPlanBlockSpace, err.Error())
	case errors.Is(err, errPlanAccount):
		return SyncPlanBlocked(SyncPlanBlockAccount, err.Error())
	}
	state, message := classifyProfileError(err)
	switch state {
	case "unauthorized":
		return SyncPlanBlocked(SyncPlanBlockSession, message)
	case "busy":
		return SyncPlanBlocked(SyncPlanBlockBusy, message)
	case "timeout", "network":
		return SyncPlanTransient(SyncPlanReasonNetwork, message, 0)
	}
	if tgerr.Is(err, "CHANNEL_PRIVATE", "CHAT_ADMIN_REQUIRED", "PEER_ID_INVALID") {
		return SyncPlanFailed(SyncPlanBlockTarget, "当前账号无法读取该聊天")
	}
	return err
}

func (b *Bridge) executeSyncPlan(ctx context.Context, plan SyncPlan, target SyncPlanTarget, cp SyncPlanCheckpoint, save func(SyncPlanCheckpoint) error) (SyncPlanTargetResult, error) {
	var out SyncPlanTargetResult
	if !b.archiveMu.TryLock() {
		return out, classifySyncPlanArchiveError(takapp.ErrOperationRunning)
	}
	defer b.archiveMu.Unlock()
	if err := b.checkSyncPlanLocal(plan); err != nil {
		return out, err
	}
	dir := b.planStageDir(plan, target, cp)
	taskResult, err := b.facade.RunPlannedArchive(ctx, plan.LibraryID, plan.ID, plan.ActiveRunID, plan.Name+" · "+target.Name, target.Name, cp.TaskID,
		func(taskID string) error {
			cp.TaskID = taskID
			return save(cp)
		},
		func(ctx context.Context, stage func(takapp.PreparationProgress)) (takapp.PlannedArchiveInput, error) {
			return b.stagePlanArchive(ctx, plan, target, dir, &cp, save, stage)
		},
		func(result takapp.PlannedArchiveResult) error {
			cp.Cursor = max(cp.Cursor, cp.Through)
			cp.Stage = "committed"
			cp.PendingMedia, cp.Missing = result.Pending, len(result.Pending)
			return save(cp)
		},
	)
	out = SyncPlanTargetResult{
		Slug: taskResult.Slug, Cursor: cp.Cursor, AddedMessages: cp.AddedMessages, AddedMedia: cp.AddedMedia,
		Missing: cp.Missing, TaskID: cp.TaskID, PendingMedia: cp.PendingMedia,
	}
	if err != nil && ctx.Err() == nil && b.facade.ActivePlanLibraryID() != plan.LibraryID {
		return out, SyncPlanBlocked(SyncPlanBlockRemote, "远程档案库断开，等待重连")
	}
	if err == nil {
		removePlanStage(dir)
	}
	return out, classifySyncPlanArchiveError(err)
}

func (b *Bridge) planStageDir(plan SyncPlan, target SyncPlanTarget, cp SyncPlanCheckpoint) string {
	key := sha256.Sum256([]byte(plan.ID + "\x00" + target.Peer + "\x00" + cp.WorkID))
	return filepath.Join(b.facade.ConfigDir(), "sync-plan-work", hex.EncodeToString(key[:]))
}

type syncPlanStagedPreview struct {
	planID    string
	peer      string
	target    SyncPlanTarget
	cp        SyncPlanCheckpoint
	createdAt time.Time
}

func (b *Bridge) prunePlanPreviewsLocked(now time.Time) []syncPlanStagedPreview {
	var expired []syncPlanStagedPreview
	for token, item := range b.planPreviews {
		if now.Sub(item.createdAt) > 30*time.Minute {
			expired = append(expired, item)
			delete(b.planPreviews, token)
		}
	}
	return expired
}

func (b *Bridge) cancelPlanPreview() {
	b.planPreviewMu.Lock()
	cancel := b.planPreviewCancel
	b.planPreviewMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (b *Bridge) discardPlanPreview(token string) {
	if token == "" {
		return
	}
	b.planPreviewMu.Lock()
	item, ok := b.planPreviews[token]
	if ok {
		delete(b.planPreviews, token)
	}
	b.planPreviewMu.Unlock()
	if ok {
		removePlanStage(b.planStageDir(SyncPlan{ID: item.planID}, item.target, item.cp))
	}
}

func (b *Bridge) peekPlanPreview(token, planID, peer string) (SyncPlanCheckpoint, bool) {
	if token == "" {
		return SyncPlanCheckpoint{}, false
	}
	b.planPreviewMu.Lock()
	expired := b.prunePlanPreviewsLocked(time.Now())
	item, ok := b.planPreviews[token]
	b.planPreviewMu.Unlock()
	for _, old := range expired {
		removePlanStage(b.planStageDir(SyncPlan{ID: old.planID}, old.target, old.cp))
	}
	if !ok || item.planID != planID || item.peer != peer {
		return SyncPlanCheckpoint{}, false
	}
	return cloneSyncCheckpoint(item.cp), true
}

func (b *Bridge) consumePlanPreview(token, planID, peer string) (SyncPlanCheckpoint, bool) {
	if token == "" {
		return SyncPlanCheckpoint{}, false
	}
	b.planPreviewMu.Lock()
	expired := b.prunePlanPreviewsLocked(time.Now())
	item, ok := b.planPreviews[token]
	if ok {
		delete(b.planPreviews, token)
	}
	b.planPreviewMu.Unlock()
	for _, old := range expired {
		removePlanStage(b.planStageDir(SyncPlan{ID: old.planID}, old.target, old.cp))
	}
	if !ok || item.planID != planID || item.peer != peer {
		if ok {
			removePlanStage(b.planStageDir(SyncPlan{ID: item.planID}, item.target, item.cp))
		}
		return SyncPlanCheckpoint{}, false
	}
	return item.cp, true
}

func (b *Bridge) previewSyncPlanTarget(ctx context.Context, plan SyncPlan, target SyncPlanTarget, baseCP SyncPlanCheckpoint) (SyncPlanPreview, error) {
	out := SyncPlanPreview{Peer: target.Peer, Name: target.Name, Slug: target.Slug}
	if err := b.checkSyncPlanLocal(plan); err != nil {
		return out, err
	}
	account := b.facade.AccountInfo()
	profile := b.profile.Cached(account.Namespace)
	if profile == nil || profile.UserID == 0 {
		fetched, err := b.profile.Fetch(ctx, account.Namespace, b.facade.EffectiveProxy(), 8*time.Second)
		if err != nil {
			return out, classifySyncPlanArchiveError(err)
		}
		profile = &fetched
	}
	if strconv.FormatInt(profile.UserID, 10) != plan.AccountID {
		return out, SyncPlanBlocked(SyncPlanBlockAccount, errPlanAccount.Error())
	}
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		return out, err
	}
	token := hex.EncodeToString(buf)

	pCtx, cancel := context.WithCancel(ctx)
	b.planPreviewMu.Lock()
	if b.planPreviewCancel != nil {
		b.planPreviewCancel()
	}
	b.planPreviewGen++
	gen := b.planPreviewGen
	b.planPreviewCancel = cancel
	expired := b.prunePlanPreviewsLocked(time.Now())
	b.planPreviewMu.Unlock()
	for _, old := range expired {
		removePlanStage(b.planStageDir(SyncPlan{ID: old.planID}, old.target, old.cp))
	}
	defer func() {
		cancel()
		b.planPreviewMu.Lock()
		if b.planPreviewGen == gen {
			b.planPreviewCancel = nil
		}
		b.planPreviewMu.Unlock()
	}()

	cp := SyncPlanCheckpoint{
		Cursor:       baseCP.Cursor,
		PendingMedia: slices.Clone(baseCP.PendingMedia),
		WorkID:       "preview-" + token,
	}
	dir := b.planStageDir(plan, target, cp)
	input, err := b.stagePlanArchive(pCtx, plan, target, dir, &cp, func(next SyncPlanCheckpoint) error {
		cp = next
		return nil
	}, func(takapp.PreparationProgress) {})
	if err != nil {
		removePlanStage(dir)
		return out, classifySyncPlanArchiveError(err)
	}
	existing, _ := b.facade.PlanArchiveMessageIDs(input.ChatID, input.ChatType)
	stats := countPlanStageStats(dir, plan.MediaKinds, existing)
	out.AddedMessages = cp.AddedMessages
	out.AddedMedia = stats.images + stats.videos + stats.audio + stats.files
	out.Images = stats.images
	out.Videos = stats.videos
	out.Audio = stats.audio
	out.Files = stats.files
	out.Bytes = stats.bytes
	if plan.IncludeHistory && target.Slug != "" && len(plan.MediaKinds) > 0 {
		if bf, err := b.facade.PreviewBackfill(target.Slug); err == nil {
			addHist := 0
			if slices.Contains(plan.MediaKinds, "image") {
				addHist += bf.Images
			}
			if slices.Contains(plan.MediaKinds, "video") {
				addHist += bf.Videos
			}
			if slices.Contains(plan.MediaKinds, "audio") {
				addHist += bf.Audio
			}
			if slices.Contains(plan.MediaKinds, "file") {
				addHist += bf.Files + bf.Other
			}
			out.Missing = addHist
		}
	}
	out.UpToDate = out.AddedMessages == 0 && len(cp.PendingMedia) == 0 && out.Missing == 0
	if out.UpToDate {
		removePlanStage(dir)
		return out, nil
	}
	out.Token = token
	b.planPreviewMu.Lock()
	if b.planPreviews == nil {
		b.planPreviews = make(map[string]syncPlanStagedPreview)
	}
	b.planPreviews[token] = syncPlanStagedPreview{
		planID: plan.ID, peer: target.Peer, target: target, cp: cp, createdAt: time.Now(),
	}
	b.planPreviewMu.Unlock()
	return out, nil
}

type planStageStats struct {
	images, videos, audio, files int
	bytes                        int64
}

func countPlanStageStats(dir string, kinds []string, existing map[string]bool) planStageStats {
	var out planStageStats
	pages, err := planStagePages(dir)
	if err != nil {
		return out
	}
	for _, offset := range pages {
		raw, err := os.ReadFile(filepath.Join(dir, fmt.Sprintf("page-%d.json", offset)))
		if err != nil {
			continue
		}
		var page []json.RawMessage
		if json.Unmarshal(raw, &page) != nil {
			continue
		}
		for _, msg := range page {
			id, kind := plannedMedia(msg)
			if id == "" || existing[id] || kind == "" || !slices.Contains(kinds, kind) {
				continue
			}
			switch kind {
			case "image":
				out.images++
			case "video":
				out.videos++
			case "audio":
				out.audio++
			default:
				out.files++
			}
			var sz struct {
				FileSize int64 `json:"file_size"`
			}
			if json.Unmarshal(msg, &sz) == nil && sz.FileSize > 0 {
				out.bytes += sz.FileSize
			}
		}
	}
	return out
}

func (b *Bridge) discardPlanStage(plan SyncPlan, target SyncPlanTarget, cp SyncPlanCheckpoint) {
	if cp.WorkID != "" {
		removePlanStage(b.planStageDir(plan, target, cp))
	}
}

func (b *Bridge) stagePlanArchive(ctx context.Context, plan SyncPlan, target SyncPlanTarget, dir string, cp *SyncPlanCheckpoint, save func(SyncPlanCheckpoint) error, stage func(takapp.PreparationProgress)) (takapp.PlannedArchiveInput, error) {
	stage(takapp.PreparationProgress{Stage: "正在解析 Telegram 聊天信息…"})
	chat, err := b.resolveOnlineChatContext(ctx, target.Peer, 20*time.Second)
	if err != nil {
		return takapp.PlannedArchiveInput{}, err
	}
	input := takapp.PlannedArchiveInput{
		ChatID: strconv.FormatInt(chat.ID, 10), ChatType: desktopChatType(chat),
		MediaKinds: plan.MediaKinds, IncludeHistory: plan.IncludeHistory,
		NewMedia: cp.PendingMedia, Added: cp.AddedMessages, Rebuild: cp.Stage == "committed",
	}
	if target.Slug != "" && cp.Cursor == 0 {
		stage(takapp.PreparationProgress{Stage: "正在核对本地归档基线…", Start: 3})
		_, maxID, err := b.facade.PlanArchiveBaseline(input.ChatID, input.ChatType)
		if err != nil {
			return input, err
		}
		cp.Cursor = maxID
		if err := save(*cp); err != nil {
			return input, err
		}
	}
	if cp.Stage == "committed" {
		return input, nil
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return input, err
	}
	// Older builds could persist a staged checkpoint after an empty history
	// fetch and then report the chat as successfully archived. Re-fetch it
	// instead of importing the empty staged source.
	if cp.Stage == "staged" && plan.FirstScope == "all" && cp.Cursor == 0 && cp.AddedMessages == 0 &&
		cp.Through == 0 && len(cp.PendingMedia) == 0 && chat.LastMessageID > 0 {
		cp.Stage, cp.Offset, cp.Through = "", 0, 0
		if err := save(*cp); err != nil {
			return input, err
		}
	}
	if cp.Stage != "staged" {
		var since int64
		if cp.Cursor == 0 && target.Slug == "" {
			addedAt := target.AddedAt
			if addedAt == 0 {
				addedAt = plan.CreatedAt
			}
			switch plan.FirstScope {
			case "now":
				since = time.UnixMilli(addedAt).Unix()
			case "30d":
				since = time.UnixMilli(addedAt).AddDate(0, 0, -30).Unix()
			}
		}
		accountID, _ := strconv.ParseInt(plan.AccountID, 10, 64)
		scan := &plannedMessageScan{Account: accountID, Offset: cp.Offset, Since: since}
		scan.Progress = func(done, total int) {
			stage(takapp.PreparationProgress{Stage: "正在读取 Telegram 消息", Start: 5, End: 44, Done: done, Total: total, Unit: "条消息"})
		}
		scan.Page = func(messages []map[string]any, next, high int, finished bool) error {
			if len(messages) > 0 {
				page, err := json.Marshal(messages)
				if err != nil {
					return err
				}
				if err := platform.AtomicWriteFile(filepath.Join(dir, fmt.Sprintf("page-%d.json", cp.Offset)), page, 0600); err != nil {
					return err
				}
			}
			cp.Offset, cp.Through = next, max(cp.Through, high)
			cp.Stage = "fetch"
			if finished {
				cp.Stage = "fetched"
			}
			return save(*cp)
		}
		if cp.Stage != "fetched" {
			stage(takapp.PreparationProgress{Stage: "正在读取 Telegram 消息…", Start: 5})
			_, _, _, err = b.online.scanMessages(ctx, plan.Namespace, b.facade.EffectiveProxy(), chat, 300*time.Second, cp.Cursor, 0, nil, scan)
			if err != nil {
				return input, err
			}
		}
		stage(takapp.PreparationProgress{Stage: "正在整理并校验新增消息与媒体…", Start: 45})
		existing, readErr := b.facade.PlanArchiveMessageIDs(input.ChatID, input.ChatType)
		if readErr != nil {
			return input, readErr
		}
		input.Source, cp.AddedMessages, cp.AddedMedia, cp.PendingMedia, err = assemblePlanSourceProgress(ctx, dir, chat, plan.MediaKinds, cp.PendingMedia, existing, stage)
		if err != nil {
			return input, err
		}
		if err := validateInitialPlanHistory(plan, target, chat, *cp, existing); err != nil {
			// A previous version could persist an empty fetched checkpoint and
			// report success. Force the next retry to request history again.
			cp.Stage, cp.Offset, cp.Through = "", 0, 0
			if saveErr := save(*cp); saveErr != nil {
				return input, errors.Join(err, saveErr)
			}
			return input, err
		}
		cp.Stage = "staged"
		if err = save(*cp); err != nil {
			return input, err
		}
	} else if cp.AddedMessages > 0 {
		input.Source = filepath.Join(dir, "export.json")
	}
	input.NewMedia, input.Added = cp.PendingMedia, cp.AddedMessages
	return input, nil
}

func validateInitialPlanHistory(plan SyncPlan, target SyncPlanTarget, chat OnlineChat, cp SyncPlanCheckpoint, existing map[string]bool) error {
	if plan.FirstScope == "all" && cp.Cursor == 0 && cp.AddedMessages == 0 && cp.Through == 0 &&
		len(existing) == 0 && chat.LastMessageID > 0 {
		return SyncPlanFailed(SyncPlanReasonHistory, "在线聊天显示有历史消息，但本次未取得可归档内容，请刷新在线聊天后重试")
	}
	return nil
}

func planStagePages(dir string) ([]int, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var pages []int
	for _, entry := range entries {
		var offset int
		if n, _ := fmt.Sscanf(entry.Name(), "page-%d.json", &offset); n == 1 && entry.Name() == fmt.Sprintf("page-%d.json", offset) {
			pages = append(pages, offset)
		}
	}
	sort.Slice(pages, func(i, j int) bool {
		if pages[i] == 0 || pages[j] == 0 {
			return pages[i] != 0 && pages[j] == 0
		}
		return pages[i] < pages[j]
	})
	return pages, nil
}

func assemblePlanSource(dir string, chat OnlineChat, kinds, previous []string, existing map[string]bool) (string, int, int, []string, error) {
	return assemblePlanSourceProgress(context.Background(), dir, chat, kinds, previous, existing, nil)
}

func assemblePlanSourceProgress(ctx context.Context, dir string, chat OnlineChat, kinds, previous []string, existing map[string]bool, report func(takapp.PreparationProgress)) (string, int, int, []string, error) {
	pages, err := planStagePages(dir)
	if err != nil || len(pages) == 0 {
		return "", 0, 0, previous, err
	}
	file, err := os.CreateTemp(dir, "export-*.tmp")
	if err != nil {
		return "", 0, 0, previous, err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	header, err := json.Marshal(map[string]any{"id": chat.ID, "name": chat.Name, "type": desktopChatType(chat)})
	if err != nil {
		return "", 0, 0, previous, err
	}
	writer := bufio.NewWriter(file)
	if _, err := writer.WriteString(string(header[:len(header)-1]) + `,"messages":[`); err != nil {
		return "", 0, 0, previous, err
	}
	count, media := 0, 0
	pending := slices.Clone(previous)
	for index, offset := range pages {
		if err := ctx.Err(); err != nil {
			return "", 0, 0, previous, err
		}
		raw, err := os.ReadFile(filepath.Join(dir, fmt.Sprintf("page-%d.json", offset)))
		if err != nil {
			return "", 0, 0, previous, err
		}
		var page []json.RawMessage
		if err = json.Unmarshal(raw, &page); err != nil {
			return "", 0, 0, previous, err
		}
		slices.Reverse(page)
		for _, message := range page {
			id, kind := plannedMedia(message)
			selected := id != "" && slices.Contains(kinds, kind)
			if selected {
				pending = append(pending, id)
			}
			if existing[id] {
				continue
			}
			if count != 0 {
				if err := writer.WriteByte(','); err != nil {
					return "", 0, 0, previous, err
				}
			}
			if _, err := writer.Write(message); err != nil {
				return "", 0, 0, previous, err
			}
			count++
			if selected {
				media++
			}
		}
		if report != nil && ((index+1)%max(1, len(pages)/100) == 0 || index+1 == len(pages)) {
			report(takapp.PreparationProgress{Stage: "正在整理消息分页", Start: 45, End: 54, Done: index + 1, Total: len(pages), Unit: "页"})
		}
	}
	slices.Sort(pending)
	pending = slices.Compact(pending)
	if count == 0 {
		return "", 0, 0, pending, nil
	}
	if _, err := writer.WriteString("]}"); err != nil {
		return "", 0, 0, previous, err
	}
	if err := writer.Flush(); err != nil {
		return "", 0, 0, previous, err
	}
	if err := errors.Join(file.Sync(), file.Close()); err != nil {
		return "", 0, 0, previous, err
	}
	path := filepath.Join(dir, "export.json")
	if err := os.Rename(file.Name(), path); err != nil {
		return "", 0, 0, previous, err
	}
	return path, count, media, pending, nil
}

func plannedMedia(raw json.RawMessage) (string, string) {
	var fields struct {
		ID        json.Number `json:"id"`
		MediaType string      `json:"media_type"`
		File      string      `json:"file"`
		Photo     string      `json:"photo"`
	}
	if json.Unmarshal(raw, &fields) != nil {
		return "", ""
	}
	if fields.MediaType == "" && fields.File == "" && fields.Photo == "" {
		return fields.ID.String(), ""
	}
	kind := "file"
	switch fields.MediaType {
	case "photo":
		kind = "image"
	case "video_file", "video_message", "animation":
		kind = "video"
	case "voice_message", "audio_file":
		kind = "audio"
	}
	if fields.Photo != "" && fields.MediaType == "" {
		kind = "image"
	}
	return fields.ID.String(), kind
}

func removePlanStage(dir string) {
	pages, _ := planStagePages(dir)
	for _, offset := range pages {
		_ = os.Remove(filepath.Join(dir, fmt.Sprintf("page-%d.json", offset)))
	}
	_ = os.Remove(filepath.Join(dir, "export.json"))
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() && (strings.HasPrefix(name, ".tak-write-") || (strings.HasPrefix(name, "export-") && strings.HasSuffix(name, ".tmp"))) {
			_ = os.Remove(filepath.Join(dir, name))
		}
	}
	_ = os.Remove(dir)
}
