package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"telegramarchivekit/internal/platform"
)

type PlannedArchiveInput struct {
	Source         string
	ChatID         string
	ChatType       string
	Added          int
	MediaKinds     []string
	IncludeHistory bool
	NewMedia       []string
	Rebuild        bool
}

type PlannedArchiveResult struct {
	Slug    string
	Pending []string
}

const (
	plannedArchiveScanTimeout  = 5 * time.Minute
	plannedArchiveBuildTimeout = 30 * time.Minute
)

var ErrPlanArchiveTimeout = errors.New("档案库操作超时")

func (a *App) planWorkspace(chat Chat) (string, bool) {
	for _, meta := range a.listWorkspaces() {
		if meta.Chat.ID == chat.ID && (planPeerFamily(meta.Chat.Type) == planPeerFamily(chat.Type) || meta.Chat.Type == "") {
			return meta.Slug, true
		}
	}
	return "", false
}

func planPeerFamily(kind string) string {
	switch {
	case strings.Contains(kind, "group"):
		return "group"
	case strings.Contains(kind, "channel"):
		return "channel"
	case kind == "personal_chat" || kind == "private_chat":
		return "user"
	}
	return kind
}

// RunPlannedArchive uses the same operation slot and task events as one-click
// sync. Prepare runs inside the reservation, so a library switch or a manual
// download cannot race a staged export into another workspace.
func (f *Facade) RunPlannedArchive(ctx context.Context, libraryID, planID, runID, title, name, resumeTaskID string,
	started func(string) error,
	prepare func(context.Context, func(PreparationProgress)) (PlannedArchiveInput, error),
	committed func(PlannedArchiveResult) error,
) (result PlannedArchiveResult, err error) {
	resumedTask := f.reusablePlanTask(resumeTaskID, planID, runID)
	f.mu.Lock()
	if f.op != nil {
		f.mu.Unlock()
		return result, ErrOperationRunning
	}
	if f.libLock == nil || f.libLock.identity != libraryID || f.remoteSuspended || libraryID == "" {
		f.mu.Unlock()
		return result, ErrLibraryIdentity
	}
	if f.hasRunningTasks() {
		f.mu.Unlock()
		return result, ErrOperationRunning
	}
	root := f.a.Settings.LibraryRoot
	a := appAtLibrary(f.a, root)
	a.Settings.ExpectedLibraryID = libraryID
	f.seq++
	ctx, cancel := context.WithCancel(ctx)
	op := &desktopOp{id: fmt.Sprintf("plan-%d", f.seq), chat: name, cancel: cancel}
	f.op, f.running = op, true
	f.hasDl, f.hasOp, f.hasDone = false, false, false
	f.mu.Unlock()

	defer func() {
		defer cancel()
		f.mu.Lock()
		paused, stopped := op.paused, op.stopped
		f.mu.Unlock()
		if op.task != nil {
			var partial *PartialMediaError
			done := DoneDTO{OpID: op.id, OK: err == nil, Paused: paused, Stopped: stopped || (!paused && errors.Is(err, context.Canceled)), Partial: errors.As(err, &partial), Stage: "完成"}
			if err != nil {
				done.Stage, done.Error = "同步计划未完成", err.Error()
			}
			f.send("tak:done", done)
		}
		f.mu.Lock()
		if f.op == op {
			f.op, f.running = nil, false
		}
		f.mu.Unlock()
		if result.Slug != "" {
			f.invalidateWorkspaceMedia(root, result.Slug)
		}
	}()

	if err = a.guardWritable(); err != nil {
		return result, err
	}
	var task *backgroundTask
	if resumedTask != nil {
		if !resumedTask.resume() {
			f.mu.Lock()
			if f.op == op {
				f.op, f.running = nil, false
			}
			f.mu.Unlock()
			return result, ErrOperationRunning
		}
		task = resumedTask
	} else {
		task = f.createTaskRecord(TaskDTO{Kind: "sync-plan", PlanID: planID, PlanRunID: runID, Title: title, Chat: name})
	}
	task.setTransferConfig(a.Settings)
	f.mu.Lock()
	op.task = task
	f.mu.Unlock()
	if err = started(task.snapshot().ID); err != nil {
		return result, err
	}
	task.setPhase("preparing", 0, "正在连接 Telegram 并初始化同步…")
	rep := &eventReporter{opID: op.id, emit: f.send}
	input, err := prepare(ctx, func(p PreparationProgress) {
		rep.Phase(ctx, "preflight", p.Stage, name)
		task.reportPreparation(p)
	})
	if err != nil {
		return result, err
	}
	if err = ctx.Err(); err != nil {
		return result, err
	}
	if err = a.guardWritable(); err != nil {
		return result, err
	}
	task.setInfo(input.ChatID, "sync-plan", "", "", input.Added, 0)
	if input.Source != "" {
		task.setPhase("preparing", 55, "正在导入并合并新消息记录…")
		meta, _, importErr := a.importResultJSONProgress(input.Source, false, true, task.reportPreparation)
		if importErr != nil {
			return result, importErr
		}
		result.Slug = meta.Slug
	} else {
		result.Slug, _ = a.planWorkspace(Chat{ID: input.ChatID, Type: input.ChatType})
	}
	task.setWorkspace(result.Slug, Chat{ID: input.ChatID, Type: input.ChatType})
	if result.Slug == "" {
		task.setPhase("downloading", 100, "准备完成，无新增消息")
		return result, committed(result)
	}
	// This defer runs before the done event, including on skip, stop, scan
	// failure or checkpoint failure. Never advance checkpoints from a rebuild.
	needsWeb := input.Source != "" || input.Rebuild
	defer func() {
		if !needsWeb {
			return
		}
		_, buildErr := f.finalizeDownload(a, result.Slug, task, op.id)
		err = errors.Join(err, buildErr)
	}()

	if len(input.MediaKinds) > 0 {
		task.setPhase("preparing", 68, "正在扫描档案库缺失媒体…")
		scanCtx, cancelScan := context.WithTimeout(ctx, plannedArchiveScanTimeout)
		result.Pending, err = a.plannedMissingIDsProgress(scanCtx, result.Slug, input, func(done, total int) {
			task.reportPreparation(PreparationProgress{Stage: "正在核对消息与本地媒体", Start: 68, End: 89, Done: done, Total: total, Unit: "条消息"})
		})
		cancelScan()
		if err != nil {
			return result, plannedArchiveTimeoutError(err)
		}
	}
	if err = committed(result); err != nil {
		return result, err
	}
	if len(result.Pending) == 0 {
		task.setPhase("downloading", 100, "准备完成，无新增缺失媒体")
		return result, nil
	}
	task.setPhase("preparing", 90, fmt.Sprintf("正在规划 %d 个缺失媒体的下载清单…", len(result.Pending)))
	only := make(map[string]bool, len(result.Pending))
	for _, id := range result.Pending {
		only[id] = true
	}
	scanCtx, cancelScan := context.WithTimeout(ctx, plannedArchiveScanTimeout)
	_, path, err := a.generateMissingProgress(scanCtx, result.Slug, only, 90, task.reportPreparation)
	cancelScan()
	if err != nil {
		return result, plannedArchiveTimeoutError(err)
	}
	if path == "" {
		result.Pending = nil
		task.setPhase("downloading", 100, "准备完成，媒体已完整")
		return result, committed(result)
	}
	mediaPlan, err := loadDownloadPlan(path)
	if err != nil {
		return result, err
	}
	var prevDone int
	var prevBytes int64
	planTotal, planBytes := mediaPlan.Total, mediaPlan.KnownBytes
	counts := [4]int{mediaPlan.Images, mediaPlan.Videos, mediaPlan.Audio, mediaPlan.Files + mediaPlan.Other}
	if resumedTask != nil {
		prevDone, prevBytes, planTotal, planBytes = task.mergePlannedMediaPlan(mediaPlan, counts)
	} else {
		task.setMediaPlan(mediaPlan, counts)
	}
	task.setDownloadBaseline(0, 0, 0, 0, 0, 0)
	task.setPhase("downloading", 100, fmt.Sprintf("准备完成，开始下载 %d 个媒体", mediaPlan.Total))
	if free := platform.FreeSpaceBytes(a.workspaceDir(result.Slug)); free > 0 && mediaPlan.KnownBytes > 0 && uint64(mediaPlan.KnownBytes)+uint64(downloadSpaceReserve) > free {
		return result, ErrPlanSpace
	}
	needsWeb = true
	dlRep := rep
	if prevDone > 0 || prevBytes > 0 {
		dlRep = &eventReporter{opID: op.id, emit: func(event string, data any) {
			if event == "tak:download" {
				if s, ok := data.(DownloadSnapshot); ok {
					s.Done += prevDone
					s.Bytes += prevBytes
					s.Total = max(planTotal, s.Total+prevDone)
					s.TotalBytes = max(planBytes, s.TotalBytes+prevBytes)
					if s.TotalBytes > 0 {
						s.Percent = float64(s.Bytes) * 100 / float64(s.TotalBytes)
					} else if s.Total > 0 {
						s.Percent = float64(s.Done) * 100 / float64(s.Total)
					}
					if s.Percent > 100 {
						s.Percent = 100
					}
					data = s
				}
			}
			f.send(event, data)
		}}
	}
	dctx, ui, stop := dlRep.BeginDownload(ctx, downloadMeta{Slug: result.Slug, Chat: name, Pass: 1, PassMax: 1})
	err = a.downloadMissingWithin(dctx, result.Slug, path, 1, nil, ui, only)
	stop()
	if ctx.Err() != nil {
		return result, ctx.Err()
	}
	// The persisted candidate set remains available if either the download or
	// the follow-up filesystem reconciliation is interrupted.
	task.setPhase("building", 100, "正在校验已下载媒体并收尾…")
	scanCtx, cancelScan = context.WithTimeout(ctx, plannedArchiveScanTimeout)
	pending, pendingErr := a.plannedMissingIDsContext(scanCtx, result.Slug, PlannedArchiveInput{MediaKinds: input.MediaKinds, NewMedia: result.Pending})
	cancelScan()
	if pendingErr != nil {
		return result, errors.Join(err, plannedArchiveTimeoutError(pendingErr))
	}
	result.Pending = pending
	if checkpointErr := committed(result); checkpointErr != nil {
		return result, errors.Join(err, checkpointErr)
	}
	if err == nil && len(result.Pending) != 0 {
		err = &PartialMediaError{Count: len(result.Pending)}
	}
	return result, err
}

var ErrPlanSpace = errors.New("档案库磁盘空间不足，请释放空间后重试")

func (f *Facade) hasRunningTasks() bool {
	f.taskMu.Lock()
	defer f.taskMu.Unlock()
	for _, task := range f.tasks {
		if task.snapshot().State == "running" {
			return true
		}
	}
	return false
}

func plannedArchiveTimeoutError(err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("%w：档案库操作长时间无响应，已停止本轮；请检查网络盘连接后重试", ErrPlanArchiveTimeout)
	}
	return err
}

func (a *App) plannedMissingIDs(slug string, input PlannedArchiveInput) ([]string, error) {
	return a.plannedMissingIDsContext(context.Background(), slug, input)
}

func (a *App) plannedMissingIDsContext(ctx context.Context, slug string, input PlannedArchiveInput) ([]string, error) {
	return a.plannedMissingIDsProgress(ctx, slug, input, nil)
}

func (a *App) plannedMissingIDsProgress(ctx context.Context, slug string, input PlannedArchiveInput, progress func(int, int)) ([]string, error) {
	plan, _, err := a.estimateMissingPlanProgress(ctx, slug, progress)
	if err != nil {
		return nil, err
	}
	skipped := a.skippedMediaSet(slug)
	var pending []string
	for _, id := range input.NewMedia {
		if skipped[id] {
			continue
		}
		if kind := plan.Kinds[id]; kind != "" && slices.Contains(input.MediaKinds, kind) {
			pending = append(pending, id)
		}
	}
	if input.IncludeHistory {
		pending = pending[:0]
		for id, kind := range plan.Kinds {
			if skipped[id] {
				continue
			}
			if slices.Contains(input.MediaKinds, kind) {
				pending = append(pending, id)
			}
		}
	}
	slices.Sort(pending)
	return slices.Compact(pending), nil
}

// PlanArchiveBaseline reads the existing source by stable peer identity.
func (f *Facade) PlanArchiveBaseline(chatID, chatType string) (string, int, error) {
	slug, messages, err := f.planSourceMessages(chatID, chatType)
	if err != nil {
		return "", 0, err
	}
	high := 0
	for _, msg := range messages {
		id, _ := strconv.Atoi(fmt.Sprint(msg["id"]))
		high = max(high, id)
	}
	return slug, high, nil
}

func (f *Facade) PlanArchiveMessageIDs(chatID, chatType string) (map[string]bool, error) {
	_, messages, err := f.planSourceMessages(chatID, chatType)
	if err != nil {
		return nil, err
	}
	ids := make(map[string]bool, len(messages))
	for _, msg := range messages {
		ids[fmt.Sprint(msg["id"])] = true
	}
	return ids, nil
}

func (f *Facade) planSourceMessages(chatID, chatType string) (string, []map[string]any, error) {
	root := f.libraryRoot()
	a := &App{Settings: Settings{LibraryRoot: root}}
	slug, found := a.planWorkspace(Chat{ID: chatID, Type: chatType})
	if !found {
		return "", nil, nil
	}
	if _, err := checkedWorkspaceDir(root, slug); err != nil {
		return "", nil, err
	}
	raw, _, err := readRawExport(filepath.Join(a.workspaceDir(slug), "source", "result.json"))
	if errors.Is(err, os.ErrNotExist) {
		return slug, nil, nil
	}
	if err != nil {
		return "", nil, err
	}
	return slug, raw.Messages, nil
}
