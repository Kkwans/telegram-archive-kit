package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"telegramarchivekit/internal/archive"
	"telegramarchivekit/internal/media"
	"telegramarchivekit/internal/platform"
	"telegramarchivekit/internal/transfer"
)

type OfficialMetaDTO struct {
	Name          string `json:"name"`
	Root          string `json:"root"`
	Mode          string `json:"mode"`
	MessageCount  int    `json:"messageCount"`
	MediaMessages int    `json:"mediaMessages"`
	MediaFiles    int    `json:"mediaFiles"`
	Images        int    `json:"images"`
	Videos        int    `json:"videos"`
	Audio         int    `json:"audio"`
	Files         int    `json:"files"`
	TotalBytes    int64  `json:"totalBytes"`
	FirstID       string `json:"firstId,omitempty"`
	LastID        string `json:"lastId,omitempty"`
}

type OfficialPreviewDTO struct {
	Meta      OfficialMetaDTO        `json:"meta"`
	MatchSlug string                 `json:"matchSlug,omitempty"`
	Chats     []ChatDTO              `json:"chats"`
	Batch     []OfficialBatchItemDTO `json:"batch,omitempty"`
	BatchRoot string                 `json:"batchRoot,omitempty"`
}

type StatsDTO struct {
	Messages      int `json:"messages"`
	Media         int `json:"media"`
	Images        int `json:"images"`
	Videos        int `json:"videos"`
	Audio         int `json:"audio"`
	Files         int `json:"files"`
	Missing       int `json:"missing"`
	MissingImages int `json:"missingImages"`
	MissingVideos int `json:"missingVideos"`
}

// BackfillPreviewDTO describes what "按 result.json 补全" would download. It is
// computed read-only so the UI can warn about disk space before a task exists.
type BackfillPreviewDTO struct {
	MaxMessageID int    `json:"maxMessageId,omitempty"`
	Slug         string `json:"slug"`
	Chat         string `json:"chat"`
	Messages     int    `json:"messages"`
	Media        int    `json:"media"`
	Missing      int    `json:"missing"`
	KnownCount   int    `json:"knownCount"`
	KnownBytes   int64  `json:"knownBytes"`
	Images       int    `json:"images"`
	Videos       int    `json:"videos"`
	Audio        int    `json:"audio"`
	Files        int    `json:"files"`
	Other        int    `json:"other"`
	FreeBytes    int64  `json:"freeBytes"`
	SpaceShort   bool   `json:"spaceShort"`
}

const downloadSpaceReserve = int64(256 << 20)

func (f *Facade) PreviewBackfill(slug string) (BackfillPreviewDTO, error) {
	if strings.TrimSpace(slug) == "" {
		return BackfillPreviewDTO{}, errors.New("缺少聊天标识")
	}
	meta, err := f.a.readWorkspaceMeta(slug)
	if err != nil {
		return BackfillPreviewDTO{}, fmt.Errorf("读取聊天失败: %w", err)
	}
	plan, arc, err := f.a.estimateMissingPlan(slug)
	if err != nil {
		return BackfillPreviewDTO{}, err
	}
	out := BackfillPreviewDTO{
		Slug: slug, Chat: meta.Chat.Name,
		Missing: plan.Total, KnownCount: plan.KnownCount, KnownBytes: plan.KnownBytes,
		Images: plan.Images, Videos: plan.Videos, Audio: plan.Audio,
		Files: plan.Files, Other: plan.Other,
	}
	if arc != nil {
		out.Messages = arc.Stats.Messages
		out.Media = arc.Stats.MediaFiles
		for _, message := range arc.Messages {
			if id, err := strconv.Atoi(message.ID); err == nil && id > out.MaxMessageID {
				out.MaxMessageID = id
			}
		}
	}
	comp := f.effectivePlanComposition(slug, plan.Total, out.Images, out.Videos, out.Audio, out.Files)
	comp = normalizePlanComposition(comp, plan.Total)
	out.Images, out.Videos, out.Audio, out.Files = comp[0], comp[1], comp[2], comp[3]
	out.FreeBytes = int64(platform.FreeSpaceBytes(f.a.workspaceDir(slug)))
	out.SpaceShort = out.FreeBytes > 0 && out.KnownBytes > 0 && out.FreeBytes < out.KnownBytes+downloadSpaceReserve
	return out, nil
}

// BulkPreviewDTO is the combined download estimate for "同步全部缺失".
type BulkPreviewDTO struct {
	Chats      int   `json:"chats"`
	Missing    int   `json:"missing"`
	KnownBytes int64 `json:"knownBytes"`
	Images     int   `json:"images"`
	Videos     int   `json:"videos"`
	Audio      int   `json:"audio"`
	Files      int   `json:"files"`
	Other      int   `json:"other"`
	FreeBytes  int64 `json:"freeBytes"`
	SpaceShort bool  `json:"spaceShort"`
}

func (f *Facade) PreviewSyncAll() (BulkPreviewDTO, error) {
	var out BulkPreviewDTO
	for _, c := range f.ListChats() {
		if c.Missing <= 0 {
			continue
		}
		plan, _, err := f.a.estimateMissingPlan(c.Slug)
		if err != nil || plan.Total == 0 {
			continue
		}
		out.Chats++
		out.Missing += plan.Total
		out.KnownBytes += plan.KnownBytes
		out.Images += plan.Images
		out.Videos += plan.Videos
		out.Audio += plan.Audio
		out.Files += plan.Files
		out.Other += plan.Other
	}
	comp := normalizePlanComposition([4]int{out.Images, out.Videos, out.Audio, out.Files}, out.Missing)
	out.Images, out.Videos, out.Audio, out.Files = comp[0], comp[1], comp[2], comp[3]
	out.FreeBytes = int64(platform.FreeSpaceBytes(f.a.Settings.LibraryRoot))
	out.SpaceShort = out.FreeBytes > 0 && out.KnownBytes > 0 && out.FreeBytes < out.KnownBytes+downloadSpaceReserve
	return out, nil
}

type SettingsDTO struct {
	LibraryRoot           string  `json:"libraryRoot"`
	Concurrent            int     `json:"concurrent"`
	Threads               int     `json:"threads"`
	Proxy                 string  `json:"proxy"`
	NetworkRetryMinutes   int     `json:"networkRetryMinutes"`
	UnknownRetryCount     int     `json:"unknownRetryCount"`
	GenerateThumbnails    bool    `json:"generateThumbnails"`
	StallTimeoutSeconds   int     `json:"stallTimeoutSeconds"`
	StalledFileRetries    int     `json:"stalledFileRetries"`
	TransferAdjustment    string  `json:"transferAdjustment"`
	ReconnectTimeout      string  `json:"reconnectTimeout"`
	MaxRepairPasses       int     `json:"maxRepairPasses"`
	OpenAfterBuild        bool    `json:"openAfterBuild"`
	TdlNamespace          string  `json:"tdlNamespace"`
	DownloadEngine        string  `json:"downloadEngine"`
	VideoSeekSeconds      int     `json:"videoSeekSeconds"`
	VideoLongPressRate    float64 `json:"videoLongPressRate"`
	VideoLongPressDelayMS int     `json:"videoLongPressDelayMs"`
	VideoMaxVolume        int     `json:"videoMaxVolume"`
	VideoVolumeStep       int     `json:"videoVolumeStep"`
	VideoFrameAspect      string  `json:"videoFrameAspect"`
	SpeedWindowSeconds    int     `json:"speedWindowSeconds"`
	ViewerBackdrop        string  `json:"viewerBackdrop"`
	ToastSeconds          int     `json:"toastSeconds"`
	AutoCleanLogs         bool    `json:"autoCleanLogs"`
	LogRetentionHours     int     `json:"logRetentionHours"`
	Version               string  `json:"version"`
}

type DiagRow struct {
	Label string `json:"label"`
	Value string `json:"value"`
	State string `json:"state"` // ok | warn | error
}

type LogInfo struct {
	Name    string `json:"name"`
	Size    int64  `json:"size"`
	ModTime string `json:"modTime"`
}

func (f *Facade) ImportJSONFiles(paths []string) ([]ChatDTO, error) {
	if len(paths) == 0 {
		return nil, errors.New("没有选择文件")
	}
	var lastErr error
	ok := 0
	for _, p := range paths {
		if _, _, err := f.a.importResultJSONMode(p, false); err != nil {
			lastErr = fmt.Errorf("%s: %w", filepath.Base(p), err)
			continue
		}
		ok++
	}
	if ok == 0 && lastErr != nil {
		return nil, lastErr
	}
	if err := f.a.buildLibrary(); err != nil {
		return nil, err
	}
	return f.ListChats(), lastErr
}

func (f *Facade) AnalyzeOfficial(folder string) (OfficialPreviewDTO, error) {
	if !fileExists(filepath.Join(folder, "messages.html")) {
		if batch, err := f.AnalyzeOfficialBatch(folder); err == nil {
			return OfficialPreviewDTO{Meta: OfficialMetaDTO{Root: batch.Root}, Batch: batch.Items, BatchRoot: batch.Root, Chats: f.ListChats()}, nil
		}
	}
	meta, _, err := archive.AnalyzeOfficialExport(folder, f.a.Settings.LibraryRoot, "referenced")
	if err != nil {
		return OfficialPreviewDTO{}, err
	}
	out := OfficialPreviewDTO{
		Meta: OfficialMetaDTO{
			Name: meta.Name, Root: meta.Root, Mode: meta.Mode,
			MessageCount: meta.MessageCount, MediaMessages: meta.MediaMessages, MediaFiles: meta.MediaFiles,
			Images: meta.Images, Videos: meta.Videos, Audio: meta.Audio, Files: meta.Files, TotalBytes: meta.TotalBytes,
			FirstID: meta.FirstMessageID, LastID: meta.LastMessageID,
		},
		Chats: f.ListChats(),
	}
	out.MatchSlug = uniqueOfficialWorkspace(f.a.listWorkspaces(), meta.Name)
	return out, nil
}

type OfficialBatchItemDTO struct {
	Root         string `json:"root"`
	Name         string `json:"name"`
	MessageCount int    `json:"messageCount"`
	MediaFiles   int    `json:"mediaFiles"`
	TotalBytes   int64  `json:"totalBytes"`
}

type OfficialBatchPreviewDTO struct {
	Root  string                 `json:"root"`
	Items []OfficialBatchItemDTO `json:"items"`
}

func officialExportFolders(root string) ([]string, error) {
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return nil, errors.New("所选目录无效")
	}
	if fileExists(filepath.Join(root, "messages.html")) {
		return []string{root}, nil
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	var folders []string
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		candidate := filepath.Join(root, entry.Name())
		if fileExists(filepath.Join(candidate, "messages.html")) {
			folders = append(folders, candidate)
		}
	}
	sort.Strings(folders)
	return folders, nil
}

func (f *Facade) AnalyzeOfficialBatch(root string) (OfficialBatchPreviewDTO, error) {
	folders, err := officialExportFolders(root)
	if err != nil {
		return OfficialBatchPreviewDTO{}, err
	}
	if len(folders) == 0 {
		return OfficialBatchPreviewDTO{}, errors.New("所选目录下没有找到包含 messages.html 的官方 ChatExport")
	}
	out := OfficialBatchPreviewDTO{Root: root}
	for _, folder := range folders {
		meta, _, err := archive.AnalyzeOfficialExport(folder, f.a.Settings.LibraryRoot, "referenced")
		if err != nil {
			continue
		}
		name := strings.TrimSpace(meta.Name)
		if name == "" {
			name = filepath.Base(folder)
		}
		out.Items = append(out.Items, OfficialBatchItemDTO{
			Root: folder, Name: name, MessageCount: meta.MessageCount, MediaFiles: meta.MediaFiles, TotalBytes: meta.TotalBytes,
		})
	}
	if len(out.Items) == 0 {
		return OfficialBatchPreviewDTO{}, errors.New("目录中存在 messages.html，但没有可识别的官方聊天")
	}
	return out, nil
}

func (f *Facade) StartImportOfficialBatch(root, mode string) (string, error) {
	switch mode {
	case "reference", "copy", "move", "managed":
	default:
		return "", errors.New("未知的导入模式")
	}
	preview, err := f.AnalyzeOfficialBatch(root)
	if err != nil {
		return "", err
	}
	items := preview.Items
	batch := make([]TaskBatchItemDTO, len(items))
	for i, item := range items {
		batch[i] = TaskBatchItemDTO{Name: item.Name, Messages: item.MessageCount, Media: item.MediaFiles, Bytes: item.TotalBytes, Status: "待导入"}
	}
	return f.startTask("import-official-batch", "批量导入官方 ChatExport", func(t *backgroundTask) error {
		t.setInfo("", mode, root, "", 0, 0)
		t.setBatch(batch)
		t.update(1, fmt.Sprintf("准备导入 %d 个官方聊天", len(items)))
		imported := 0
		var firstErr error
		for i, item := range items {
			base := i * 100 / len(items)
			t.setBatchItemStatus(i, "导入中")
			t.update(base, fmt.Sprintf("正在导入 %d/%d · %s", i+1, len(items), item.Name))
			chat, importErr := f.importOfficial(item.Root, "", mode, func(meta archive.OfficialExportMeta) {
				t.update((i*100+3)/len(items), fmt.Sprintf("%d/%d · %s · %d 条消息 · %d 个媒体", i+1, len(items), meta.Name, meta.MessageCount, meta.MediaFiles))
			}, func(p OperationProgress) {
				if p.Percent > 0 {
					pct := (i*100 + min(99, p.Percent)) / len(items)
					t.update(pct, p.Stage)
				}
			})
			if importErr != nil {
				if firstErr == nil {
					firstErr = importErr
				}
				t.setBatchItemStatus(i, "失败")
				t.update((i+1)*100/len(items), fmt.Sprintf("已跳过失败：%s", item.Name))
				continue
			}
			imported++
			t.updateBatchItem(i, BatchItemUpdate{Slug: chat.Slug, ChatID:chat.ID, ChatType:chat.Type, Status: "已导入", State: "done"})
			t.update((i+1)*100/len(items), fmt.Sprintf("已导入 %d/%d · %s", imported, len(items), item.Name))
		}
		if err := f.a.buildLibrary(); err != nil && firstErr == nil {
			firstErr = err
		}
		if imported == 0 {
			if firstErr != nil {
				return firstErr
			}
			return errors.New("没有导入任何官方聊天")
		}
		if firstErr != nil {
			return fmt.Errorf("成功 %d/%d：%w", imported, len(items), firstErr)
		}
		t.update(100, fmt.Sprintf("已导入 %d 个官方聊天", imported))
		return nil
	}), nil
}

func (f *Facade) ImportOfficial(folder, slug, mode string) (ChatDTO, error) {
	return f.importOfficial(folder, slug, mode, nil, nil)
}

func (f *Facade) importOfficial(folder, slug, mode string, onMeta func(archive.OfficialExportMeta), progress func(OperationProgress)) (ChatDTO, error) {
	if err := f.a.guardWritable(); err != nil {
		return ChatDTO{}, err
	}
	switch mode {
	case "reference", "copy", "move", "managed":
	default:
		return ChatDTO{}, errors.New("未知的导入模式")
	}
	if st, err := os.Stat(folder); err != nil || !st.IsDir() {
		return ChatDTO{}, errors.New("所选目录无效")
	}
	meta, _, err := archive.AnalyzeOfficialExport(folder, f.a.Settings.LibraryRoot, "referenced")
	if err != nil {
		return ChatDTO{}, err
	}
	if onMeta != nil {
		onMeta(meta)
	}
	if strings.TrimSpace(slug) == "" {
		m, err := f.a.ensureProvisionalWorkspace(meta.Name, meta.LastTS)
		if err != nil {
			return ChatDTO{}, err
		}
		slug = m.Slug
	}
	// Validate the selected workspace and its existing records before a copy
	// or move changes either side, including a previously imported export.
	ws, err := checkedWorkspaceDir(f.a.Settings.LibraryRoot, slug)
	if err != nil {
		return ChatDTO{}, err
	}
	if _, err := f.a.readWorkspaceMeta(slug); err != nil {
		return ChatDTO{}, fmt.Errorf("读取目标聊天失败：%w", err)
	}
	if _, err := f.a.loadOfficialIndex(slug); err != nil {
		return ChatDTO{}, fmt.Errorf("读取原官方归档索引失败：%w", err)
	}
	if mode != "reference" {
		dst := f.a.managedOfficialRoot(slug, meta.Name)
		rel, err := filepath.Rel(ws, dst)
		if err != nil || !filepath.IsLocal(rel) {
			return ChatDTO{}, errors.New("无效的官方导出目标目录")
		}
		if err := checkWorkspaceParents(ws, rel, nil); err != nil && !os.IsNotExist(err) {
			return ChatDTO{}, err
		}
	}
	switch mode {
	case "reference":
		if progress != nil {
			progress(OperationProgress{Stage: "登记官方导入", Detail: "引用原目录，不复制文件", Percent: 20})
		}
		if _, err := f.a.registerOfficialExport(slug, folder, "referenced"); err != nil {
			return ChatDTO{}, err
		}
	case "copy":
		dst := f.a.managedOfficialRoot(slug, meta.Name)
		if progress != nil {
			progress(OperationProgress{Stage: "正在复制导出文件", Detail: "准备复制 " + humanBytes(meta.TotalBytes), Percent: 10})
		}
		if _, err := transfer.DirIncremental(context.Background(), folder, dst, false, func(p transfer.Progress) {
			if progress == nil {
				return
			}
			pct := 10
			if p.BytesTotal > 0 {
				pct = 10 + int(p.BytesDone*68/p.BytesTotal)
				if pct > 78 {
					pct = 78
				}
			}
			detail := fmt.Sprintf("已复制 %s / %s · %d/%d 个文件", humanBytes(p.BytesDone), humanBytes(p.BytesTotal), p.FilesDone, p.FilesTotal)
			if p.Current != "" && p.FilesTotal <= 200 {
				detail = fmt.Sprintf("已复制 %s / %s · %s", humanBytes(p.BytesDone), humanBytes(p.BytesTotal), truncatePlain(p.Current, 60))
			}
			progress(OperationProgress{
				Stage: "正在复制导出文件", Detail: detail,
				Current: p.BytesDone, Total: p.BytesTotal, Unit: "字节",
				Percent: pct, FilesDone: p.FilesDone, FilesTotal: p.FilesTotal,
			})
		}); err != nil {
			return ChatDTO{}, err
		}
		if _, err := f.a.registerOfficialExport(slug, dst, "copied"); err != nil {
			return ChatDTO{}, err
		}
	case "move", "managed":
		dst := f.a.managedOfficialRoot(slug, meta.Name)
		if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
			return ChatDTO{}, err
		}
		if progress != nil {
			progress(OperationProgress{Stage: "正在纳管导出目录", Detail: "同盘快速移动，不复制媒体", Percent: 20})
		}
		if err := os.Rename(folder, dst); err != nil {
			return ChatDTO{}, fmt.Errorf("无法直接纳管（通常因为源目录与档案库不在同一磁盘）：请改用“复制”模式。%v", err)
		}
		if _, err := f.a.registerOfficialExport(slug, dst, "managed"); err != nil {
			return ChatDTO{}, err
		}
	}

	// Official HTML exports do not carry result.json, so populate the library
	// metadata directly; otherwise the imported chat looks empty in chat lists.
	wm, err := f.a.readWorkspaceMeta(slug)
	if err != nil {
		return ChatDTO{}, err
	}
	if wm.Chat.Name == "" {
		wm.Chat.Name = meta.Name
	}
	wm.MessageCount = meta.MessageCount
	wm.MediaCount = meta.MediaFiles
	wm.FirstTS = meta.FirstTS
	wm.LastTS = meta.LastTS
	wm.UpdatedAt = time.Now()
	if wm.Slug == "" {
		wm.Slug = slug
	}
	if err := f.a.writeWorkspaceMeta(slug, wm); err != nil {
		return ChatDTO{}, err
	}

	// Official-only workspaces can now build thumbnails and pages from their
	// messages.html. Do the full build here so an import immediately shows covers
	// and a browsable archive instead of an empty shell.
	if fileExists(f.a.sourcePath(slug)) || f.a.hasOfficialExport(slug) {
		buildProgress := progress
		if progress != nil {
			buildProgress = func(p OperationProgress) {
				if p.Percent <= 0 && p.Total > 0 {
					p.Percent = 80 + int(p.Current*18/p.Total)
					if p.Percent > 98 {
						p.Percent = 98
					}
				}
				progress(p)
			}
		}
		if _, err := f.a.buildWorkspaceModeWithProgressCtx(context.Background(), slug, true, buildProgress); err != nil {
			return ChatDTO{}, err
		}
	} else if err := f.a.buildLibrary(); err != nil {
		return ChatDTO{}, err
	}
	for _, c := range f.ListChats() {
		if c.Slug == slug {
			return c, nil
		}
	}
	return ChatDTO{}, nil
}

func (f *Facade) EnsureOfficialSource(slug string) error {
	_, err := f.a.ensureOfficialSource(slug)
	return err
}

// BindChatIdentity attaches the live Telegram id/name to an official-imported
// workspace before an online export, so the new result.json merges into it
// instead of creating a duplicate chat.
func (f *Facade) BindChatIdentity(slug, id, name, chatType string) error {
	if err := f.a.guardWritable(); err != nil {
		return err
	}
	if _, err := checkedWorkspaceDir(f.a.Settings.LibraryRoot, slug); err != nil {
		return err
	}
	meta, err := f.a.readWorkspaceMeta(slug)
	if err != nil {
		return err
	}
	if id = strings.TrimSpace(id); id != "" {
		if current := strings.TrimSpace(meta.Chat.ID); current != "" && (current != id || !CompatibleChatTypes(meta.Chat.Type, chatType)) {
			return errors.New("本地档案已绑定其他聊天 ID 或类型，请选择对应的在线聊天")
		}
		meta.Chat.ID = id
	}
	if name = strings.TrimSpace(name); name != "" {
		meta.Chat.Name = name
	}
	if chatType = strings.TrimSpace(chatType); chatType != "" {
		meta.Chat.Type = chatType
	}
	meta.UpdatedAt = time.Now()
	return f.a.writeWorkspaceMeta(slug, meta)
}

func (f *Facade) DeleteChat(slug string) error {
	if f.Running() || f.hasRunningTasks() {
		return ErrOperationRunning
	}
	return f.a.deleteWorkspace(slug)
}

func (f *Facade) VerifyChat(slug string) (StatsDTO, error) {
	arc, err := f.a.verifyWorkspace(slug)
	if err != nil {
		return StatsDTO{}, err
	}
	s := arc.Stats
	return StatsDTO{
		Messages: s.Messages, Media: s.MediaFiles, Images: s.Images, Videos: s.Videos,
		Audio: s.Audio, Files: s.Files, Missing: s.MissingMedia,
		MissingImages: s.MissingImagePreviews, MissingVideos: s.MissingVideoPreviews,
	}, nil
}

func (f *Facade) RefreshWeb(slug string) error {
	// A failed download can end before the viewer data and thumbnails are
	// written. Rebuilding from source handles both cases and fills missing
	// video covers instead of only re-rendering an old data file.
	_, err := f.a.buildWorkspaceModeWithProgressCtx(context.Background(), slug, true, nil)
	return err
}

func (f *Facade) RefreshAllWeb() (ok, skipped int, err error) {
	var failures []string
	for _, m := range f.a.listWorkspaces() {
		if !fileExists(filepath.Join(f.a.dataDir(m.Slug), "archive-data.js")) {
			skipped++
			continue
		}
		if e := f.a.refreshWorkspaceWeb(m.Slug); e != nil {
			failures = append(failures, m.Chat.Name)
			continue
		}
		ok++
	}
	if err := f.a.buildLibrary(); err != nil {
		return ok, skipped, err
	}
	if len(failures) > 0 {
		return ok, skipped, fmt.Errorf("%d 个聊天重建失败：%s", len(failures), strings.Join(failures, "、"))
	}
	return ok, skipped, nil
}

func (f *Facade) ExportChat(slug, dstRoot string) error {
	if strings.TrimSpace(dstRoot) == "" {
		return errors.New("缺少目标档案库目录")
	}
	if strings.EqualFold(filepath.Clean(dstRoot), filepath.Clean(f.a.Settings.LibraryRoot)) {
		return errors.New("目标与当前档案库相同")
	}
	dst := appAtLibrary(f.a, dstRoot)
	if err := dst.ensureLibraryDirs(); err != nil {
		return err
	}
	if _, err := dst.copyChatFromLibrary(f.a.Settings.LibraryRoot, slug); err != nil {
		return err
	}
	return dst.buildLibrary()
}

// ForgetLibraryHistory removes one recent-library entry. It never deletes
// archive files or changes the current library selection.
func (f *Facade) ForgetLibraryHistory(root string) ([]string, error) {
	root = filepath.Clean(strings.TrimSpace(root))
	if root == "" || root == "." {
		return nil, errors.New("无效的档案库路径")
	}
	f.mu.Lock()
	next := make([]string, 0, len(f.a.Settings.LibraryHistory))
	for _, item := range f.a.Settings.LibraryHistory {
		if !strings.EqualFold(filepath.Clean(item), root) {
			next = append(next, item)
		}
	}
	f.a.Settings.LibraryHistory = next
	err := f.a.saveSettings()
	f.mu.Unlock()
	return append([]string(nil), next...), err
}

func (f *Facade) SwitchLibrary(root string) error {
	return f.switchLibrary(context.Background(), root, "", "", "", false)
}

func (f *Facade) SwitchManagedLibrary(root string) error {
	return f.switchLibrary(context.Background(), root, "", "", "", true)
}

// ClearLibrarySelection leaves the client open without a library.
func (f *Facade) ClearLibrarySelection(root, id string) error {
	chatOrganizationMu.Lock()
	defer chatOrganizationMu.Unlock()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.taskMu.Lock()
	defer f.taskMu.Unlock()
	if root == "" || !strings.EqualFold(filepath.Clean(root), filepath.Clean(f.a.Settings.LibraryRoot)) || id != f.a.Settings.ExpectedLibraryID {
		return ErrLibraryIdentity
	}
	if f.op != nil {
		return ErrOperationRunning
	}
	for _, task := range f.tasks {
		if task.snapshot().State == "running" {
			return ErrOperationRunning
		}
	}
	candidate := appAtLibrary(f.a, "")
	candidate.Settings.LibraryRoot = ""
	candidate.Settings.ExpectedLibraryID = ""
	candidate.Settings.LastWorkspaceSlug = ""
	if err := candidate.saveSettings(); err != nil {
		return err
	}
	f.a.Settings = candidate.Settings
	f.libLock.release()
	f.libLock = nil
	f.remoteSuspended = false
	return nil
}

func (f *Facade) switchLibrary(ctx context.Context, root, expectedID, previousRoot, previousID string, managed bool) error {
	chatOrganizationMu.Lock()
	defer chatOrganizationMu.Unlock()
	root = strings.TrimSpace(root)
	if root == "" {
		return errors.New("缺少档案库目录")
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.taskMu.Lock()
	defer f.taskMu.Unlock()
	old := f.a.Settings.LibraryRoot
	if previousRoot != "" && (!strings.EqualFold(filepath.Clean(previousRoot), filepath.Clean(old)) || previousID != f.a.Settings.ExpectedLibraryID) {
		return ErrLibraryIdentity
	}
	if f.op != nil {
		return ErrOperationRunning
	}
	for _, task := range f.tasks {
		if task.snapshot().State == "running" {
			return ErrOperationRunning
		}
	}
	if expectedID != "" {
		if id, err := ReadLibraryID(root); err != nil || id != expectedID {
			return ErrLibraryIdentity
		}
	}
	if old != "" && strings.EqualFold(filepath.Clean(old), root) && f.libLock != nil {
		if managed {
			id, err := registerLibraryIdentity(root, f.libLock)
			if err != nil {
				return err
			}
			expectedID = id
		}
		if expectedID != "" {
			if err := f.libLock.addIdentity(expectedID); err != nil {
				return err
			}
			if err := platform.ProbeDirectoryWrite(root); err != nil {
				return fmt.Errorf("%w：%v", ErrLibraryReadOnly, err)
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := f.setLibraryIdentityLocked(expectedID); err != nil {
				return err
			}
		}
		f.remoteSuspended = false
		return nil
	}
	lock, err := acquireSessionLockAt(root, f.libLock, expectedID)
	if err != nil {
		return err
	}
	defer func() { lock.release() }()
	if expectedID != "" {
		if err := platform.ProbeDirectoryWrite(root); err != nil {
			return fmt.Errorf("%w：%v", ErrLibraryReadOnly, err)
		}
	}
	candidate := appAtLibrary(f.a, root)
	candidate.Settings.ExpectedLibraryID = expectedID
	candidate.noteLibrary(old)
	candidate.noteLibrary(root)
	if err := candidate.ensureLibraryDirs(); err != nil {
		return err
	}
	if managed {
		id, readErr := ReadLibraryID(root)
		if readErr != nil || f.libLock == nil || f.libLock.identity != id {
			id, err = registerLibraryIdentity(root, lock)
			if err != nil {
				return err
			}
		}
		candidate.Settings.ExpectedLibraryID = id
	}
	if remote, kind := platform.NetworkPathKind(root); remote {
		candidate.Settings.LastRemoteRoot = root
		candidate.Settings.LastRemoteKind = kind
	}
	if expectedID == "" {
		if err := candidate.buildLibrary(); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := candidate.saveSettings(); err != nil {
		return err
	}
	oldLock := f.libLock
	id, _ := ReadLibraryID(root)
	lock.transferIdentityFrom(oldLock, id)
	f.a.Settings = candidate.Settings
	f.libLock = lock
	f.remoteSuspended = false
	lock = nil
	oldLock.release()
	return nil
}

func (f *Facade) MergeLibrary(srcRoot string) (int, int, error) {
	srcRoot = strings.TrimSpace(srcRoot)
	if srcRoot == "" {
		return 0, 0, errors.New("缺少源档案库目录")
	}
	if strings.EqualFold(filepath.Clean(srcRoot), filepath.Clean(f.a.Settings.LibraryRoot)) {
		return 0, 0, errors.New("不能把档案库与自身合并")
	}
	if !looksLikeLibrary(srcRoot) {
		return 0, 0, errors.New("所选目录不是 TelegramArchiveKit 档案库")
	}
	slugs := librarySourceChats(srcRoot)
	if len(slugs) == 0 {
		return 0, 0, errors.New("源档案库没有可合并的聊天")
	}
	ok := 0
	for _, slug := range slugs {
		if _, err := f.a.copyChatFromLibrary(srcRoot, slug); err != nil {
			continue
		}
		ok++
	}
	if err := f.a.buildLibrary(); err != nil {
		return ok, len(slugs), err
	}
	f.a.rememberLibrary(srcRoot)
	return ok, len(slugs), nil
}

func (f *Facade) GetSettings() SettingsDTO {
	s := f.a.Settings
	return SettingsDTO{
		LibraryRoot: s.LibraryRoot, Concurrent: s.Concurrent, Threads: s.Threads,
		Proxy: s.Proxy, NetworkRetryMinutes: s.NetworkRetryMinutes, UnknownRetryCount: s.UnknownRetryCount,
		GenerateThumbnails: s.GenerateThumbnails, StallTimeoutSeconds: s.StallTimeoutSeconds,
		StalledFileRetries: s.StalledFileRetries, TransferAdjustment: s.TransferAdjustment,
		ReconnectTimeout: s.ReconnectTimeout, MaxRepairPasses: s.MaxRepairPasses,
		OpenAfterBuild: s.OpenAfterBuild, TdlNamespace: s.TdlNamespace,
		DownloadEngine: downloadEngineOrDefault(s.DownloadEngine),
		VideoSeekSeconds: s.VideoSeekSeconds, VideoLongPressRate: s.VideoLongPressRate, VideoLongPressDelayMS: s.VideoLongPressDelayMS,
		VideoMaxVolume: s.VideoMaxVolume, VideoVolumeStep: s.VideoVolumeStep, VideoFrameAspect: s.VideoFrameAspect, SpeedWindowSeconds: s.SpeedWindowSeconds,
		ViewerBackdrop:    s.ViewerBackdrop,
		ToastSeconds:      toastSecondsOrDefault(s.ToastSeconds),
		AutoCleanLogs:     autoCleanLogsOrDefault(s.AutoCleanLogs),
		LogRetentionHours: logRetentionHoursOrDefault(s.LogRetentionHours),
		Version:           version,
	}
}

func autoCleanLogsOrDefault(v *bool) bool {
	if v == nil {
		return true
	}
	return *v
}

func logRetentionHoursOrDefault(v int) int {
	if v < 1 || v > 8760 {
		return 72
	}
	return v
}

func toastSecondsOrDefault(v int) int {
	if v < 1 || v > 10 {
		return 3
	}
	return v
}

func downloadEngineOrDefault(v string) string {
	switch strings.TrimSpace(strings.ToLower(v)) {
	case "tdl":
		return "tdl"
	default:
		return "builtin"
	}
}

func (f *Facade) SetSettings(dto SettingsDTO) (SettingsDTO, error) {
	if ns := strings.TrimSpace(dto.TdlNamespace); ns != "" {
		if !ValidTdlNamespace(ns) {
			return f.GetSettings(), errors.New("会话名称不能包含路径、保留文件名或无效字符")
		}
		if ns != f.TdlNamespace() && (f.Running() || f.LoginActive() || f.hasRunningTasks()) {
			return f.GetSettings(), errors.New("任务或登录进行中，请稍后切换会话")
		}
	}
	if dto.Concurrent < 1 || dto.Concurrent > 8 {
		return f.GetSettings(), errors.New("并发文件任务需在 1–8 之间")
	}
	if dto.Threads < 1 || dto.Threads > 16 {
		return f.GetSettings(), errors.New("单文件线程需在 1–16 之间")
	}
	if dto.NetworkRetryMinutes < 1 || dto.NetworkRetryMinutes > 180 {
		return f.GetSettings(), errors.New("网络恢复窗口需在 1–180 分钟之间")
	}
	if dto.UnknownRetryCount < 0 || dto.UnknownRetryCount > 10 {
		return f.GetSettings(), errors.New("未知错误重试需在 0–10 次之间")
	}
	if dto.StallTimeoutSeconds < 30 || dto.StallTimeoutSeconds > 600 {
		return f.GetSettings(), errors.New("无进展阈值需在 30–600 秒之间")
	}
	if dto.StalledFileRetries < 1 || dto.StalledFileRetries > 10 {
		return f.GetSettings(), errors.New("疑难文件重试需在 1–10 次之间")
	}
	switch dto.TransferAdjustment {
	case "increase", "increase-both", "decrease", "keep":
	default:
		return f.GetSettings(), errors.New("未知的重试传输策略")
	}
	if dto.VideoSeekSeconds < 1 || dto.VideoSeekSeconds > 60 {
		return f.GetSettings(), errors.New("视频快进步长需在 1–60 秒之间")
	}
	if dto.VideoLongPressRate < 1.1 || dto.VideoLongPressRate > 10 {
		return f.GetSettings(), errors.New("长按倍速需在 1.1–10.0 之间")
	}
	if dto.VideoLongPressDelayMS < 150 || dto.VideoLongPressDelayMS > 1000 {
		return f.GetSettings(), errors.New("长按触发时间需在 150–1000 毫秒之间")
	}
	if dto.VideoMaxVolume < 100 || dto.VideoMaxVolume > 300 {
		return f.GetSettings(), errors.New("音量上限需在 100–300% 之间")
	}
	if dto.VideoVolumeStep < 1 || dto.VideoVolumeStep > 50 {
		return f.GetSettings(), errors.New("音量步进需在 1–50% 之间")
	}
	switch dto.VideoFrameAspect {
	case "original", "16:9", "4:3":
	default:
		return f.GetSettings(), errors.New("未知的视频容器比例")
	}
	if dto.SpeedWindowSeconds < 60 || dto.SpeedWindowSeconds > 900 {
		return f.GetSettings(), errors.New("速度曲线时间窗需在 60–900 秒之间")
	}
	switch dto.ViewerBackdrop {
	case "ambient", "frosted", "solid":
	default:
		return f.GetSettings(), errors.New("未知的查看器背景模式")
	}
	if dto.ToastSeconds < 1 || dto.ToastSeconds > 10 {
		return f.GetSettings(), errors.New("通知停留时间需在 1–10 秒之间")
	}
	s := f.a.Settings
	s.Concurrent = dto.Concurrent
	s.Threads = dto.Threads
	s.Proxy = strings.TrimSpace(dto.Proxy)
	s.NetworkRetryMinutes = dto.NetworkRetryMinutes
	s.UnknownRetryCount = dto.UnknownRetryCount
	s.GenerateThumbnails = dto.GenerateThumbnails
	s.StallTimeoutSeconds = dto.StallTimeoutSeconds
	s.StalledFileRetries = dto.StalledFileRetries
	s.TransferAdjustment = dto.TransferAdjustment
	if strings.TrimSpace(dto.ReconnectTimeout) != "" {
		s.ReconnectTimeout = strings.TrimSpace(dto.ReconnectTimeout)
	}
	if dto.MaxRepairPasses > 0 {
		s.MaxRepairPasses = dto.MaxRepairPasses
	}
	s.OpenAfterBuild = dto.OpenAfterBuild
	s.VideoSeekSeconds = dto.VideoSeekSeconds
	s.VideoLongPressRate = dto.VideoLongPressRate
	s.VideoLongPressDelayMS = dto.VideoLongPressDelayMS
	s.VideoMaxVolume = dto.VideoMaxVolume
	s.VideoVolumeStep = dto.VideoVolumeStep
	s.VideoFrameAspect = dto.VideoFrameAspect
	s.SpeedWindowSeconds = dto.SpeedWindowSeconds
	s.ViewerBackdrop = dto.ViewerBackdrop
	s.ToastSeconds = dto.ToastSeconds
	autoClean := dto.AutoCleanLogs
	s.AutoCleanLogs = &autoClean
	s.LogRetentionHours = logRetentionHoursOrDefault(dto.LogRetentionHours)
	if strings.TrimSpace(dto.TdlNamespace) != "" {
		s.TdlNamespace = strings.TrimSpace(dto.TdlNamespace)
	}
	if strings.TrimSpace(dto.DownloadEngine) != "" {
		s.DownloadEngine = downloadEngineOrDefault(dto.DownloadEngine)
	}
	f.a.Settings = s
	if err := f.a.saveSettings(); err != nil {
		return f.GetSettings(), err
	}
	return f.GetSettings(), nil
}

type DownloadConfigDTO struct {
	Concurrent          int    `json:"concurrent"`
	Threads             int    `json:"threads"`
	StallTimeoutSeconds int    `json:"stallTimeoutSeconds"`
	StalledFileRetries  int    `json:"stalledFileRetries"`
	NetworkRetryMinutes int    `json:"networkRetryMinutes"`
	UnknownRetryCount   int    `json:"unknownRetryCount"`
	MaxRepairPasses     int    `json:"maxRepairPasses"`
	TransferAdjustment  string `json:"transferAdjustment"`
	ReconnectTimeout    string `json:"reconnectTimeout"`
}

// SetDownloadConfig applies transfer settings immediately. tdl receives these
// values only when its process starts, so an active run is paused and resumed
// as an incremental attempt on the same task.
func (f *Facade) SetDownloadConfig(dto DownloadConfigDTO) (string, error) {
	if dto.Concurrent < 1 || dto.Concurrent > 8 {
		return "", errors.New("并发文件任务需在 1–8 之间")
	}
	if dto.Threads < 1 || dto.Threads > 16 {
		return "", errors.New("单文件线程需在 1–16 之间")
	}
	if dto.StallTimeoutSeconds < 30 || dto.StallTimeoutSeconds > 600 {
		return "", errors.New("卡住判定需在 30–600 秒之间")
	}
	if dto.StalledFileRetries < 1 || dto.StalledFileRetries > 10 {
		return "", errors.New("疑难文件重试需在 1–10 次之间")
	}
	if dto.NetworkRetryMinutes < 1 || dto.NetworkRetryMinutes > 180 {
		return "", errors.New("网络恢复窗口需在 1–180 分钟之间")
	}
	if dto.UnknownRetryCount < 0 || dto.UnknownRetryCount > 10 {
		return "", errors.New("未知错误重试需在 0–10 次之间")
	}
	if dto.MaxRepairPasses < 1 || dto.MaxRepairPasses > 10 {
		return "", errors.New("最大修复轮数需在 1–10 之间")
	}
	switch dto.TransferAdjustment {
	case "increase", "increase-both", "decrease", "keep":
	default:
		return "", errors.New("未知的重试传输策略")
	}
	dto.ReconnectTimeout = strings.TrimSpace(dto.ReconnectTimeout)
	f.mu.Lock()
	if f.op != nil && (f.op.slug == "" || f.op.task == nil || f.op.task.snapshot().Phase == "building") {
		f.mu.Unlock()
		return "", errors.New("当前任务不能重新配置下载，请等待收尾完成")
	}
	s := f.a.Settings
	if s.Concurrent == dto.Concurrent && s.Threads == dto.Threads &&
		s.StallTimeoutSeconds == dto.StallTimeoutSeconds && s.StalledFileRetries == dto.StalledFileRetries &&
		s.NetworkRetryMinutes == dto.NetworkRetryMinutes && s.UnknownRetryCount == dto.UnknownRetryCount &&
		s.MaxRepairPasses == dto.MaxRepairPasses && s.TransferAdjustment == dto.TransferAdjustment &&
		(dto.ReconnectTimeout == "" || s.ReconnectTimeout == dto.ReconnectTimeout) {
		op := f.op
		f.mu.Unlock()
		if op != nil && op.task != nil {
			return op.task.snapshot().ID, nil
		}
		return "", nil
	}
	f.a.Settings.Concurrent = dto.Concurrent
	f.a.Settings.Threads = dto.Threads
	f.a.Settings.StallTimeoutSeconds = dto.StallTimeoutSeconds
	f.a.Settings.StalledFileRetries = dto.StalledFileRetries
	f.a.Settings.NetworkRetryMinutes = dto.NetworkRetryMinutes
	f.a.Settings.UnknownRetryCount = dto.UnknownRetryCount
	f.a.Settings.MaxRepairPasses = dto.MaxRepairPasses
	f.a.Settings.TransferAdjustment = dto.TransferAdjustment
	if dto.ReconnectTimeout != "" {
		f.a.Settings.ReconnectTimeout = dto.ReconnectTimeout
	}
	if err := f.a.saveSettings(); err != nil {
		f.mu.Unlock()
		return "", err
	}
	op := f.op
	if op == nil {
		f.mu.Unlock()
		return "", nil
	}
	slug := op.slug
	op.paused = true
	op.cancel()
	f.mu.Unlock()

	deadline := time.Now().Add(20 * time.Second)
	for {
		f.mu.Lock()
		running := f.op != nil
		f.mu.Unlock()
		if !running {
			break
		}
		if time.Now().After(deadline) {
			return "", errors.New("等待当前下载停下超时，请稍后重试")
		}
		time.Sleep(80 * time.Millisecond)
	}
	taskID, err := f.StartOneClick(slug)
	if err != nil {
		return "", fmt.Errorf("新配置已保存，但重新开始下载失败：%w", err)
	}
	return taskID, nil
}

func (f *Facade) Diagnostics() []DiagRow {
	list := f.a.listWorkspaces()
	mediaTotal, missingTotal := 0, 0
	for _, m := range list {
		mediaTotal += m.MediaCount
		missingTotal += m.MissingCount
	}
	missingState := "ok"
	if missingTotal > 0 {
		missingState = "warn"
	}
	rows := []DiagRow{
		{Label: "版本", Value: version, State: "ok"},
		{Label: "程序目录", Value: f.a.ExeDir, State: "ok"},
		{Label: "配置文件", Value: f.a.ConfigPath, State: "ok"},
		{Label: "档案库", Value: f.a.Settings.LibraryRoot, State: "ok"},
		{Label: "聊天数量", Value: fmt.Sprint(len(list)), State: "ok"},
		{Label: "媒体总数", Value: fmt.Sprint(mediaTotal), State: "ok"},
		{Label: "缺失媒体", Value: fmt.Sprint(missingTotal), State: missingState},
	}
	if p := f.a.resolveTdl(); p != "" {
		rows = append(rows, DiagRow{Label: "tdl", Value: p, State: "ok"})
	} else {
		rows = append(rows, DiagRow{Label: "tdl", Value: "未安装", State: "warn"})
	}
	rows = append(rows, DiagRow{Label: "tdl 版本", Value: fallback(f.a.tdlVersion(), "未知"), State: "ok"})
	rows = append(rows, DiagRow{Label: "tdl 会话目录", Value: tdlDataDir(), State: "ok"})
	if hasTdlSessionData() {
		rows = append(rows, DiagRow{Label: "会话文件", Value: "已发现", State: "ok"})
	} else {
		rows = append(rows, DiagRow{Label: "会话文件", Value: "未发现", State: "warn"})
	}
	rows = append(rows, DiagRow{Label: "Namespace", Value: f.a.Settings.TdlNamespace, State: "ok"})
	if p := media.FindFFmpeg(); p != "" {
		rows = append(rows, DiagRow{Label: "FFmpeg", Value: p, State: "ok"})
	} else {
		rows = append(rows, DiagRow{Label: "FFmpeg", Value: "未安装", State: "warn"})
	}
	if free := platform.FreeSpaceBytes(f.a.Settings.LibraryRoot); free > 0 {
		rows = append(rows, DiagRow{Label: "磁盘剩余", Value: fmt.Sprintf("%.1f GB", float64(free)/(1024*1024*1024)), State: "ok"})
	}
	if remote, kind := platform.NetworkPathKind(f.a.Settings.LibraryRoot); remote {
		st := f.RemoteStatus()
		state := "ok"
		status := "连接正常"
		if !st.Reachable {
			state, status = "warn", "不可访问"
		} else if st.WritableKnown && !st.Writable {
			state, status = "warn", "只读"
		}
		label := "SMB / UNC"
		if kind == "mapped" {
			label = "映射网络盘"
		}
		rows = append(rows,
			DiagRow{Label: "远程库", Value: fmt.Sprintf("%s · %s · %d ms", label, status, st.LatencyMs), State: state},
		)
		if st.CacheBytes > 0 {
			rows = append(rows, DiagRow{Label: "远程缓存", Value: fmt.Sprintf("%.1f MB", float64(st.CacheBytes)/(1024*1024)), State: "ok"})
		}
	}
	return rows
}

func (f *Facade) ListLogs() []LogInfo {
	root := f.libraryRoot()
	out := []LogInfo{}
	if root == "" {
		return out
	}
	dir := filepath.Join(root, ".logs")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return out
	}
	for _, e := range entries {
		if !e.Type().IsRegular() || !strings.EqualFold(filepath.Ext(e.Name()), ".log") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, LogInfo{Name: e.Name(), Size: info.Size(), ModTime: info.ModTime().Format("2006-01-02 15:04:05")})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ModTime > out[j].ModTime })
	if len(out) > 100 {
		out = out[:100]
	}
	return out
}

func (f *Facade) ReadLog(name string) (string, error) {
	root := f.libraryRoot()
	if root == "" || filepath.Base(name) != name || !filepath.IsLocal(name) ||
		strings.ContainsAny(name, `/\:`) || !strings.EqualFold(filepath.Ext(name), ".log") {
		return "", errors.New("日志名称无效")
	}
	dir := filepath.Join(root, ".logs")
	if err := checkWorkspaceDirectory(dir); err != nil {
		return "", err
	}
	path := filepath.Join(dir, name)
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("日志必须是普通文件")
	}
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	const maxBytes = 256 * 1024
	length := min(info.Size(), maxBytes)
	b, err := io.ReadAll(io.NewSectionReader(file, info.Size()-length, length))
	return string(b), err
}

func (f *Facade) LogsDir() string { return f.a.logsDir() }

func (f *Facade) OpenFolderPath(path string) error {
	clean := filepath.Clean(strings.TrimSpace(path))
	if clean == "" || clean == "." {
		return errors.New("路径无效")
	}
	if _, err := os.Stat(clean); err != nil {
		return err
	}
	return openFolder(clean)
}
