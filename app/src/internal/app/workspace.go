package app

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	static "telegramarchivekit/assets"
	"telegramarchivekit/internal/archive"
	"telegramarchivekit/internal/media"
	"telegramarchivekit/internal/platform"
)

type App struct {
	ExeDir           string
	ConfigDir        string
	ConfigPath       string
	Settings         Settings
	workspaceChanged func(root, slug string)
	startTdlProcess  func(*exec.Cmd) (func(), error)
	proxyResolver    func() string
	nativeDownloader NativeDownloaderFunc
}

func (a *App) effectiveProxy() string {
	if a != nil && a.proxyResolver != nil {
		if p := strings.TrimSpace(a.proxyResolver()); p != "" {
			return p
		}
	}
	if a == nil {
		return ""
	}
	return strings.TrimSpace(a.Settings.Proxy)
}

func newApp() (*App, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	exeDir := filepath.Dir(exe)
	cfgBase, err := os.UserConfigDir()
	if err != nil || cfgBase == "" {
		home, _ := os.UserHomeDir()
		cfgBase = filepath.Join(home, "AppData", "Roaming")
	}
	cfgDir := filepath.Join(cfgBase, "TelegramArchiveKit")
	if custom := strings.TrimSpace(os.Getenv("TAK_CONFIG_DIR")); custom != "" {
		cfgDir = custom
	}
	if err := os.MkdirAll(cfgDir, 0755); err != nil {
		return nil, err
	}
	a := &App{ExeDir: exeDir, ConfigDir: cfgDir, ConfigPath: filepath.Join(cfgDir, "config.json")}
	a.Settings = defaultSettings()
	_ = a.loadSettings()
	if root := strings.TrimSpace(os.Getenv("TAK_LIBRARY_ROOT")); root != "" {
		a.Settings.LibraryRoot = root
		a.Settings.ExpectedLibraryID = ""
	}
	if a.Settings.ExpectedLibraryID == "" {
		a.migrateWorkspaceNames()
	}
	return a, nil
}

// migrateWorkspaceNames moves existing workspaces to the human-friendly
// chat_<name>_<latest message date>_<id> scheme and updates task slugs in the
// same pass so paused tasks remain resumable.
func (a *App) migrateWorkspaceNames() bool {
	if err := a.guardWritable(); err != nil {
		return false
	}
	entries, err := os.ReadDir(a.chatsDir())
	if err != nil {
		return false
	}
	renamed := map[string]string{}
	for _, entry := range entries {
		if !entry.IsDir() || isDatedSlug(entry.Name()) {
			continue
		}
		meta, err := a.readWorkspaceMeta(entry.Name())
		if err != nil || strings.TrimSpace(meta.Chat.Name) == "" {
			continue
		}
		lastTS := meta.LastTS
		if lastTS == 0 {
			for _, ex := range meta.OfficialExports {
				root := filepath.FromSlash(ex.Root)
				if !filepath.IsAbs(root) {
					root = filepath.Join(a.workspaceDir(entry.Name()), root)
				}
				if ts := archive.OfficialExportLastTimestamp(root); ts > lastTS {
					lastTS = ts
				}
			}
		}
		want := datedSlug(meta.Chat, lastTS)
		if want == entry.Name() {
			continue
		}
		if _, err := os.Stat(a.workspaceDir(want)); err == nil {
			continue
		}
		if err := os.Rename(a.workspaceDir(entry.Name()), a.workspaceDir(want)); err != nil {
			continue
		}
		meta.Slug = want
		meta.LastTS = lastTS
		_ = a.writeWorkspaceMeta(want, meta)
		renamed[entry.Name()] = want
		if a.Settings.LastWorkspaceSlug == entry.Name() {
			a.Settings.LastWorkspaceSlug = want
		}
	}
	if len(renamed) == 0 {
		return false
	}
	a.rewriteTaskSlugs(renamed)
	_ = a.saveSettings()
	_ = a.buildLibrary()
	return true
}

func (a *App) rewriteTaskSlugs(renamed map[string]string) {
	path := filepath.Join(a.ConfigDir, "tasks.json")
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var tasks []TaskDetailDTO
	if json.Unmarshal(b, &tasks) != nil {
		return
	}
	changed := false
	for i := range tasks {
		if tasks[i].LibraryKey != "" && tasks[i].LibraryKey != libraryFingerprint(a.Settings.LibraryRoot) {
			continue
		}
		if next, ok := renamed[tasks[i].Slug]; ok {
			tasks[i].Slug = next
			changed = true
		}
		for j, item := range tasks[i].Batch {
			if next, ok := renamed[item.Slug]; ok {
				tasks[i].Batch[j].Slug = next
				changed = true
			}
		}
	}
	if !changed {
		return
	}
	writeTaskHistory(path, tasks)
}

func (a *App) loadSettings() error {
	b, err := os.ReadFile(a.ConfigPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var s Settings
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	d := defaultSettings()
	if s.TdlNamespace == "" {
		s.TdlNamespace = d.TdlNamespace
	}
	if s.DownloadEngine != "builtin" && s.DownloadEngine != "tdl" {
		s.DownloadEngine = d.DownloadEngine
	}
	if s.Concurrent <= 0 {
		s.Concurrent = d.Concurrent
	}
	if s.Threads <= 0 {
		s.Threads = d.Threads
	}
	if s.ReconnectTimeout == "" {
		s.ReconnectTimeout = d.ReconnectTimeout
	}
	if s.MaxRepairPasses <= 0 {
		s.MaxRepairPasses = d.MaxRepairPasses
	}
	if s.NetworkRetryMinutes <= 0 {
		s.NetworkRetryMinutes = d.NetworkRetryMinutes
	}
	if s.UnknownRetryCount < 0 {
		s.UnknownRetryCount = d.UnknownRetryCount
	}
	if s.StallTimeoutSeconds <= 0 {
		s.StallTimeoutSeconds = d.StallTimeoutSeconds
	}
	// v9.5 changes thumbnail generation back to ON by default. Earlier releases
	// defaulted it to false, so pre-9.5 configs would otherwise silently keep the
	// old behavior even after upgrading.
	if s.SchemaVersion < 95 {
		s.GenerateThumbnails = true
		s.AdaptiveConcurrency = false
		s.SchemaVersion = 95
	}
	if s.SchemaVersion < 98 {
		if s.StallTimeoutSeconds == 90 {
			s.StallTimeoutSeconds = 60
		}
		s.AdaptiveConcurrency = false
		s.SchemaVersion = 98
	}
	if s.SchemaVersion < 985 {
		s.StalledFileRetries = 3
		s.TransferAdjustment = "increase"
		s.AdaptiveConcurrency = false
		s.SchemaVersion = 985
	}
	if s.StalledFileRetries < 1 {
		s.StalledFileRetries = 3
	}
	if s.TransferAdjustment != "increase" && s.TransferAdjustment != "increase-both" && s.TransferAdjustment != "decrease" && s.TransferAdjustment != "keep" {
		s.TransferAdjustment = "increase"
	}
	if s.VideoSeekSeconds <= 0 {
		s.VideoSeekSeconds = d.VideoSeekSeconds
	}
	if s.VideoLongPressRate < 1 {
		s.VideoLongPressRate = d.VideoLongPressRate
	}
	if s.VideoLongPressDelayMS <= 0 {
		s.VideoLongPressDelayMS = d.VideoLongPressDelayMS
	}
	if s.VideoMaxVolume <= 0 {
		s.VideoMaxVolume = d.VideoMaxVolume
	}
	if s.VideoVolumeStep <= 0 {
		s.VideoVolumeStep = d.VideoVolumeStep
	}
	if s.VideoFrameAspect != "original" && s.VideoFrameAspect != "16:9" && s.VideoFrameAspect != "4:3" {
		s.VideoFrameAspect = d.VideoFrameAspect
	}
	if s.SpeedWindowSeconds <= 0 {
		s.SpeedWindowSeconds = d.SpeedWindowSeconds
	}
	if s.ViewerBackdrop != "ambient" && s.ViewerBackdrop != "frosted" && s.ViewerBackdrop != "solid" {
		s.ViewerBackdrop = d.ViewerBackdrop
	}
	if s.ToastSeconds < 1 || s.ToastSeconds > 10 {
		s.ToastSeconds = d.ToastSeconds
	}
	if s.SchemaVersion == 0 {
		s.SchemaVersion = d.SchemaVersion
	}
	a.Settings = s
	return nil
}

var settingsMu sync.Mutex

func (a *App) saveSettings() error {
	if err := a.guardWritable(); err != nil {
		return err
	}
	settingsMu.Lock()
	defer settingsMu.Unlock()
	b, err := json.MarshalIndent(a.Settings, "", "  ")
	if err != nil {
		return err
	}
	tmp := a.ConfigPath + ".tmp"
	if err := os.WriteFile(tmp, b, 0644); err != nil {
		return err
	}
	var renamed error
	for attempt := 0; attempt < 3; attempt++ {
		if renamed = os.Rename(tmp, a.ConfigPath); renamed == nil {
			return nil
		}
		time.Sleep(time.Duration(attempt+1) * 80 * time.Millisecond)
	}
	_ = os.Remove(tmp)
	return renamed
}

func recommendedLibraryRoot() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Documents", "Telegram Archive Library")
}

func (a *App) ensureLibraryDirs() error {
	if strings.TrimSpace(a.Settings.LibraryRoot) == "" {
		return fmt.Errorf("尚未设置档案库目录")
	}
	for _, p := range []string{a.Settings.LibraryRoot, a.chatsDir(), a.runtimeDir(), a.logsDir()} {
		if err := os.MkdirAll(p, 0755); err != nil {
			return err
		}
	}
	return nil
}

func (a *App) chatsDir() string     { return filepath.Join(a.Settings.LibraryRoot, "chats") }
func (a *App) runtimeDir() string   { return filepath.Join(a.Settings.LibraryRoot, ".runtime") }
func (a *App) logsDir() string      { return filepath.Join(a.Settings.LibraryRoot, ".logs") }
func (a *App) libraryIndex() string { return filepath.Join(a.Settings.LibraryRoot, "index.html") }

func (a *App) workspaceDir(slug string) string { return filepath.Join(a.chatsDir(), slug) }
func (a *App) sourcePath(slug string) string {
	return filepath.Join(a.workspaceDir(slug), "source", "result.json")
}

func sourceFileReady(path string) bool {
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()
	var head [512]byte
	n, _ := file.Read(head[:])
	for _, b := range head[:n] {
		if b == 32 || b == 9 || b == 13 || b == 10 {
			continue
		}
		return b == 123
	}
	return false
}

func (a *App) mediaDir(slug string) string { return filepath.Join(a.workspaceDir(slug), "media") }

// filesDir holds documents (zip, pdf, stickers...) that are not playable media.
// tdl still downloads everything into media/ so its resume state stays valid;
// organizeDocumentFiles relocates documents here on every build, which also
// migrates libraries created before the split existed.
func (a *App) filesDir(slug string) string { return filepath.Join(a.workspaceDir(slug), "files") }

// storageDirs lists every folder that can hold a chat's own files.
func (a *App) storageDirs(slug string) []string { return []string{a.mediaDir(slug), a.filesDir(slug)} }

func (a *App) dataDir(slug string) string { return filepath.Join(a.workspaceDir(slug), "data") }
func (a *App) reportPath(slug string) string {
	return filepath.Join(a.workspaceDir(slug), "archive-report.json")
}
func (a *App) workspaceMetaPath(slug string) string {
	return filepath.Join(a.workspaceDir(slug), "workspace.json")
}

func readRawExport(path string) (RawExport, map[string]any, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return RawExport{}, nil, err
	}
	var raw RawExport
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.UseNumber()
	if err := dec.Decode(&raw); err != nil {
		return RawExport{}, nil, fmt.Errorf("不是有效的 Telegram result.json: %w", err)
	}
	if len(raw.Messages) == 0 {
		return RawExport{}, nil, fmt.Errorf("JSON 中没有 messages；请选择单个聊天导出的 result.json")
	}
	var root map[string]any
	dec2 := json.NewDecoder(strings.NewReader(string(b)))
	dec2.UseNumber()
	if err := dec2.Decode(&root); err != nil {
		return RawExport{}, nil, err
	}
	return raw, root, nil
}

func chatFromRaw(raw RawExport) Chat {
	name := strings.TrimSpace(raw.Name)
	if name == "" {
		name = "Telegram Archive"
	}
	return Chat{Name: name, Type: raw.Type, ID: archive.AnyString(raw.ID)}
}

func rawLastTimestamp(raw RawExport) int64 {
	var last int64
	for _, message := range raw.Messages {
		value, ok := message["date_unixtime"]
		if !ok {
			continue
		}
		seconds, err := strconv.ParseInt(strings.TrimSpace(fmt.Sprint(value)), 10, 64)
		if err == nil && seconds > last {
			last = seconds
		}
	}
	return last
}

func sanitizePathComponent(s string) string {
	var b strings.Builder
	lastSep := false
	for _, r := range strings.TrimSpace(s) {
		bad := r < 32 || strings.ContainsRune(`<>:"/\\|?*`, r)
		if bad || r == '\t' || r == '\r' || r == '\n' || r == ' ' {
			if !lastSep {
				b.WriteRune('_')
				lastSep = true
			}
			continue
		}
		b.WriteRune(r)
		lastSep = false
	}
	out := strings.Trim(strings.TrimSpace(b.String()), "._ ")
	if out == "" {
		return "Telegram"
	}
	runes := []rune(out)
	if len(runes) > 48 {
		out = string(runes[:48])
	}
	return out
}

func sanitizeASCII(s string) string {
	var b strings.Builder
	lastUnderscore := false
	for _, r := range s {
		ok := (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '-'
		if ok {
			b.WriteRune(r)
			lastUnderscore = false
		} else if !lastUnderscore {
			b.WriteByte('_')
			lastUnderscore = true
		}
	}
	return strings.Trim(b.String(), "_")
}

func stableSlug(chat Chat) string {
	name := sanitizePathComponent(chat.Name)
	id := strings.TrimSpace(chat.ID)
	if id != "" {
		clean := sanitizeASCII(id)
		if clean == "" {
			clean = shortHash(id)
		}
		return "chat_" + name + "__" + clean
	}
	return "chat_" + name + "__legacy_" + shortHash(chat.Name+"|"+chat.Type)
}

func shortHash(s string) string {
	h := sha1.Sum([]byte(s))
	return hex.EncodeToString(h[:])[:12]
}

// datedSlug is the human-friendly workspace name for newly created archives:
// chat_<name>_<latest message date>_<chat id or stable hash>.
func datedSlug(chat Chat, lastTS int64) string {
	name := sanitizePathComponent(chat.Name)
	if name == "" {
		name = "Telegram"
	}
	date := time.Now().Format("2006-01-02")
	if lastTS > 0 {
		date = time.Unix(lastTS, 0).Format("2006-01-02")
	}
	id := strings.TrimSpace(chat.ID)
	if id != "" {
		clean := sanitizeASCII(id)
		if clean == "" {
			clean = shortHash(id)
		}
		return "chat_" + name + "_" + date + "_" + clean
	}
	return "chat_" + name + "_" + date + "_" + shortHash(chat.Name+"|"+chat.Type)
}

func isDatedSlug(slug string) bool {
	for _, part := range strings.Split(slug, "_") {
		if len(part) != 10 || part[4] != '-' || part[7] != '-' {
			continue
		}
		if _, err := time.Parse("2006-01-02", part); err == nil {
			return true
		}
	}
	return false
}

// CompatibleChatTypes compares known peer families across Telegram Desktop
// exports and online dialogs. Legacy and official exports may lack a type.
func CompatibleChatTypes(a, b string) bool {
	family := func(kind string) string {
		kind = strings.ToLower(strings.TrimSpace(kind))
		switch kind {
		case "private", "bot", "bot_chat", "user":
			return "user"
		case "chat":
			return "group"
		}
		switch f := planPeerFamily(kind); f {
		case "user", "group", "channel":
			return f
		}
		return ""
	}
	left, right := family(a), family(b)
	return left == "" || right == "" || left == right
}

func (a *App) findWorkspaceByChat(chat Chat) (string, bool) {
	entries, _ := os.ReadDir(a.chatsDir())
	// Keep looking after a type conflict: two peer families can share a
	// numeric ID. If no compatible ID exists, do not fall back to a title.
	var candidate string
	var conflict, ambiguous bool
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		m, err := a.readWorkspaceMeta(e.Name())
		if err != nil {
			continue
		}
		compatible := CompatibleChatTypes(m.Chat.Type, chat.Type)
		if chat.ID != "" && m.Chat.ID == chat.ID {
			if compatible {
				return e.Name(), true
			}
			conflict = true
			continue
		}
		// A legacy official export may have only a title.
		if m.Chat.ID == "" && compatible && strings.EqualFold(strings.TrimSpace(m.Chat.Name), strings.TrimSpace(chat.Name)) {
			ambiguous = candidate != ""
			candidate = e.Name()
		}
	}
	if candidate != "" && !ambiguous && !conflict {
		return candidate, true
	}
	return stableSlug(chat), false
}

// Never reuse an occupied fallback path when metadata is unreadable or ambiguous.
func (a *App) unusedWorkspaceSlug(chat Chat, lastTS int64) (string, error) {
	for _, slug := range []string{datedSlug(chat, lastTS), stableSlug(chat)} {
		_, err := os.Lstat(a.workspaceDir(slug))
		if os.IsNotExist(err) {
			return slug, nil
		}
		if err != nil {
			return "", err
		}
	}
	return "", errors.New("目标聊天目录已被占用，请先核对档案库")
}

func (a *App) migrateWorkspaceSlug(oldSlug string, chat Chat) string {
	if isDatedSlug(oldSlug) {
		return oldSlug
	}
	want := stableSlug(chat)
	if oldSlug == "" || oldSlug == want {
		return oldSlug
	}
	oldPath := a.workspaceDir(oldSlug)
	newPath := a.workspaceDir(want)
	m, err := a.readWorkspaceMeta(oldSlug)
	if err != nil {
		return oldSlug
	}
	if _, err := os.Lstat(newPath); !os.IsNotExist(err) {
		return oldSlug
	}
	if err := os.Rename(oldPath, newPath); err != nil {
		return oldSlug
	}
	m.Slug = want
	_ = a.writeWorkspaceMeta(want, m)
	if a.Settings.LastWorkspaceSlug == oldSlug {
		a.Settings.LastWorkspaceSlug = want
		_ = a.saveSettings()
	}
	return want
}

func (a *App) importResultJSON(src string) (WorkspaceMeta, bool, error) {
	return a.importResultJSONMode(src, true)
}

// importResultJSONMode keeps the source-data import path cheap. earlier builds rebuilt the whole
// Viewer (including media scans / thumbnails / search pages) *inside* JSON import and
// then the one-click flow rebuilt it again after media sync. On a large archive that
// looked like a 20-40 second freeze. v9 can register/merge source data first and build
// exactly once after synchronization.
func (a *App) importResultJSONMode(src string, buildNow bool) (WorkspaceMeta, bool, error) {
	return a.importResultJSONWithIdentity(src, buildNow, false)
}

func (a *App) importResultJSONWithIdentity(src string, buildNow, strict bool) (WorkspaceMeta, bool, error) {
	return a.importResultJSONProgress(src, buildNow, strict, nil)
}

func (a *App) importResultJSONProgress(src string, buildNow, strict bool, report func(PreparationProgress)) (WorkspaceMeta, bool, error) {
	if err := a.guardWritable(); err != nil {
		return WorkspaceMeta{}, false, err
	}
	if err := a.ensureLibraryDirs(); err != nil {
		return WorkspaceMeta{}, false, err
	}
	src, _ = filepath.Abs(strings.Trim(src, `"`))
	raw, incomingRoot, err := readRawExport(src)
	if err != nil {
		return WorkspaceMeta{}, false, err
	}
	chat := chatFromRaw(raw)
	var slug string
	var existed bool
	if strict {
		slug, existed = a.planWorkspace(chat)
	} else {
		slug, existed = a.findWorkspaceByChat(chat)
	}
	if existed && !strict {
		slug = a.migrateWorkspaceSlug(slug, chat)
	} else if !existed {
		slug, err = a.unusedWorkspaceSlug(chat, rawLastTimestamp(raw))
		if err != nil {
			return WorkspaceMeta{}, false, err
		}
	}
	ws := a.workspaceDir(slug)
	for _, p := range []string{filepath.Join(ws, "source"), filepath.Join(ws, "source", "history"), a.mediaDir(slug), a.filesDir(slug), a.dataDir(slug)} {
		if err := os.MkdirAll(p, 0755); err != nil {
			return WorkspaceMeta{}, existed, err
		}
	}

	stamp := time.Now().Format("20060102-150405") + fmt.Sprintf("-%09d", time.Now().Nanosecond())
	history := filepath.Join(ws, "source", "history", "import-"+stamp+".json")
	if strict {
		stage := sha1.Sum([]byte(src))
		history = filepath.Join(ws, "source", "history", "plan-"+hex.EncodeToString(stage[:])+".json")
	}
	if !fileExists(history) {
		if err := copyFile(src, history); err != nil {
			return WorkspaceMeta{}, existed, fmt.Errorf("无法备份导入源文件：%w", err)
		}
	}

	dst := a.sourcePath(slug)
	var merged map[string]any
	if _, statErr := os.Lstat(dst); statErr == nil {
		existing, existingRoot, er := readRawExport(dst)
		if er != nil {
			return WorkspaceMeta{}, existed, fmt.Errorf("无法读取原有 result.json，已停止合并并保留原文件：%w", er)
		}
		if old := chatFromRaw(existing); old.ID != "" && chat.ID != "" && (old.ID != chat.ID || !CompatibleChatTypes(old.Type, chat.Type)) {
			return WorkspaceMeta{}, existed, errors.New("原有 result.json 的聊天 ID 或类型与本次导入不一致，已停止合并")
		}
		merged = mergeExportRootsProgress(existingRoot, incomingRoot, report)
		if !strict {
			history := filepath.Join(ws, "source", "history", "aggregate-"+stamp+".json")
			if err := copyFile(dst, history); err != nil {
				return WorkspaceMeta{}, existed, fmt.Errorf("无法备份原聊天记录，已停止合并：%w", err)
			}
		}
	} else if !os.IsNotExist(statErr) {
		return WorkspaceMeta{}, existed, statErr
	}
	if merged == nil {
		merged = incomingRoot
	}
	if report != nil {
		report(PreparationProgress{Stage: "正在整理合并后的消息", Start: 63})
	}
	out, err := json.MarshalIndent(merged, "", "  ")
	if err != nil {
		return WorkspaceMeta{}, existed, err
	}
	// Derive source metadata without walking media or generating HTML. Those expensive
	// operations belong to sync/build, not to the instant "I selected a JSON" action.
	var mergedRaw RawExport
	dec := json.NewDecoder(strings.NewReader(string(out)))
	dec.UseNumber()
	if err := dec.Decode(&mergedRaw); err != nil {
		return WorkspaceMeta{}, existed, err
	}
	now := time.Now()
	meta := WorkspaceMeta{Slug: slug, Chat: chatFromRaw(mergedRaw), ImportedAt: now, UpdatedAt: now, MessageCount: len(mergedRaw.Messages), SourceVersion: version}
	if old, er := a.readWorkspaceMeta(slug); er == nil {
		meta.ImportedAt = old.ImportedAt
		meta.MediaCount = old.MediaCount
		meta.MissingCount = old.MissingCount
		meta.OfficialExports = old.OfficialExports
		meta.ExternalStorage = old.ExternalStorage
		if meta.ImportedAt.IsZero() {
			meta.ImportedAt = now
		}
	} else if existed || !os.IsNotExist(er) {
		return WorkspaceMeta{}, existed, fmt.Errorf("无法读取原聊天元数据，已停止合并：%w", er)
	}
	stride := max(1, len(mergedRaw.Messages)/100)
	for index, rm := range mergedRaw.Messages {
		if report != nil && index%stride == 0 {
			report(PreparationProgress{Stage: "正在核对消息时间范围", Start: 64, End: 67, Done: index, Total: len(mergedRaw.Messages), Unit: "条消息"})
		}
		ts := rawMessageTS(rm)
		if ts <= 0 {
			continue
		}
		if meta.FirstTS == 0 || ts < meta.FirstTS {
			meta.FirstTS = ts
		}
		if ts > meta.LastTS {
			meta.LastTS = ts
		}
	}
	if report != nil {
		report(PreparationProgress{Stage: "正在保存聊天记录", Start: 67})
	}
	if err := platform.AtomicWriteFile(dst, out, 0644); err != nil {
		return WorkspaceMeta{}, existed, err
	}
	if err := a.writeWorkspaceMeta(slug, meta); err != nil {
		return WorkspaceMeta{}, existed, err
	}
	if !strict {
		a.Settings.LastWorkspaceSlug = slug
		_ = a.saveSettings()
	}
	if buildNow {
		if _, err := a.buildWorkspace(slug); err != nil {
			return WorkspaceMeta{}, existed, err
		}
		meta, _ = a.readWorkspaceMeta(slug)
	}
	return meta, existed, nil
}

func mergeExportRoots(oldRoot, newRoot map[string]any) map[string]any {
	return mergeExportRootsProgress(oldRoot, newRoot, nil)
}

func mergeExportRootsProgress(oldRoot, newRoot map[string]any, report func(PreparationProgress)) map[string]any {
	merged := map[string]any{}
	for k, v := range oldRoot {
		merged[k] = v
	}
	for k, v := range newRoot {
		if k != "messages" {
			merged[k] = v
		}
	}
	byID := map[string]map[string]any{}
	orderless := make([]map[string]any, 0)
	oldRows, _ := oldRoot["messages"].([]any)
	newRows, _ := newRoot["messages"].([]any)
	total := len(oldRows) + len(newRows)
	stride := max(1, total/100)
	done := 0
	add := func(root map[string]any, prefer bool) {
		arr, _ := root["messages"].([]any)
		for _, it := range arr {
			if report != nil && done%stride == 0 {
				report(PreparationProgress{Stage: "正在合并聊天记录", Start: 55, End: 61, Done: done, Total: total, Unit: "条消息"})
			}
			done++
			m, ok := it.(map[string]any)
			if !ok {
				continue
			}
			id := archive.AnyString(m["id"])
			if id == "" {
				orderless = append(orderless, m)
				continue
			}
			if _, exists := byID[id]; !exists || prefer {
				byID[id] = m
			}
		}
	}
	add(oldRoot, false)
	add(newRoot, true)
	if report != nil {
		report(PreparationProgress{Stage: "正在按时间排序", Start: 61})
	}
	msgs := make([]map[string]any, 0, len(byID)+len(orderless))
	for _, m := range byID {
		msgs = append(msgs, m)
	}
	msgs = append(msgs, orderless...)
	sort.SliceStable(msgs, func(i, j int) bool {
		ti := rawMessageTS(msgs[i])
		tj := rawMessageTS(msgs[j])
		if ti != tj {
			return ti < tj
		}
		ai, _ := strconv.ParseInt(archive.AnyString(msgs[i]["id"]), 10, 64)
		aj, _ := strconv.ParseInt(archive.AnyString(msgs[j]["id"]), 10, 64)
		return ai < aj
	})
	out := make([]any, len(msgs))
	for i := range msgs {
		out[i] = msgs[i]
	}
	merged["messages"] = out
	return merged
}

func rawMessageTS(m map[string]any) int64 {
	if n := archive.AnyInt64(m["date_unixtime"]); n > 0 {
		return n
	}
	return archive.ParseAnyTimestamp(nil, archive.AnyString(m["date"]))
}

func (a *App) readWorkspaceMeta(slug string) (WorkspaceMeta, error) {
	var m WorkspaceMeta
	b, err := os.ReadFile(a.workspaceMetaPath(slug))
	if err != nil {
		return m, err
	}
	err = json.Unmarshal(b, &m)
	return m, err
}

func (a *App) writeWorkspaceMeta(slug string, meta WorkspaceMeta) error {
	if err := writeJSON(a.workspaceMetaPath(slug), meta); err != nil {
		return err
	}
	a.notifyWorkspaceChanged(slug)
	return nil
}

func (a *App) notifyWorkspaceChanged(slug string) {
	if a.workspaceChanged != nil {
		a.workspaceChanged(a.Settings.LibraryRoot, slug)
	}
}

func (a *App) listWorkspaces() []WorkspaceMeta {
	list, _ := a.readWorkspaces()
	return list
}

func (a *App) readWorkspaces() ([]WorkspaceMeta, error) {
	return a.scanWorkspaces(false)
}

// WorkspaceMetadataIssue describes a damaged or unreadable workspace.json file.
type WorkspaceMetadataIssue struct {
	Slug  string `json:"slug"`
	Size  int64  `json:"size"`
	Error string `json:"error"`
}

// LibraryMetadataReport summarizes a read-only metadata integrity scan.
type LibraryMetadataReport struct {
	Total   int                      `json:"total"`
	Valid   int                      `json:"valid"`
	Missing int                      `json:"missing"`
	Damaged []WorkspaceMetadataIssue `json:"damaged"`
}

// CheckLibraryMetadata inspects workspace.json across every chat directory
// without modifying or deleting any file.
func (a *App) CheckLibraryMetadata() (LibraryMetadataReport, error) {
	var report LibraryMetadataReport
	chatsDir := a.chatsDir()
	entries, err := os.ReadDir(chatsDir)
	if err != nil {
		return report, err
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		report.Total++
		_, err := a.readWorkspaceMeta(e.Name())
		if err == nil {
			report.Valid++
			continue
		}
		if os.IsNotExist(err) {
			report.Missing++
			continue
		}
		var size int64
		if info, statErr := os.Stat(filepath.Join(chatsDir, e.Name(), "workspace.json")); statErr == nil {
			size = info.Size()
		}
		report.Damaged = append(report.Damaged, WorkspaceMetadataIssue{
			Slug:  e.Name(),
			Size:  size,
			Error: err.Error(),
		})
	}
	return report, nil
}

// Listing readable chats can tolerate an individual damaged workspace. A
// persistent projection must never replace a valid list with a partial scan.
func (a *App) scanWorkspaces(requireComplete bool) ([]WorkspaceMeta, error) {
	var out []WorkspaceMeta
	var damaged []WorkspaceMetadataIssue
	entries, err := os.ReadDir(a.chatsDir())
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		m, err := a.readWorkspaceMeta(e.Name())
		if err == nil {
			m.Slug = e.Name()
			out = append(out, m)
		} else if requireComplete && !os.IsNotExist(err) {
			damaged = append(damaged, WorkspaceMetadataIssue{Slug: e.Name(), Error: err.Error()})
		}
	}
	if len(damaged) == 1 {
		return nil, fmt.Errorf("读取聊天 %s 的元数据失败，原档案库索引已保留：%s", damaged[0].Slug, damaged[0].Error)
	}
	if len(damaged) > 1 {
		preview := make([]string, 0, min(3, len(damaged)))
		for _, item := range damaged[:min(3, len(damaged))] {
			preview = append(preview, item.Slug)
		}
		suffix := ""
		if len(damaged) > 3 {
			suffix = " 等"
		}
		return nil, fmt.Errorf("有 %d 个聊天的元数据读取失败，原档案库索引已保留：%s%s（首个错误：%s）",
			len(damaged), strings.Join(preview, "、"), suffix, damaged[0].Error)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].UpdatedAt.Equal(out[j].UpdatedAt) {
			return out[i].Chat.Name < out[j].Chat.Name
		}
		return out[i].UpdatedAt.After(out[j].UpdatedAt)
	})
	return out, nil
}

func (a *App) buildArchiveForWorkspace(slug string) (*Archive, error) {
	return a.buildArchiveForWorkspaceContext(context.Background(), slug)
}

func (a *App) buildArchiveForWorkspaceContext(ctx context.Context, slug string) (*Archive, error) {
	arc, _, err := a.readWorkspaceArchiveContext(ctx, slug)
	return arc, err
}

func (a *App) readWorkspaceArchive(slug string) (*Archive, RawExport, error) {
	return a.readWorkspaceArchiveContext(context.Background(), slug)
}

func sourceFileReadyContext(ctx context.Context, path string) bool {
	done := make(chan bool, 1)
	go func() { done <- sourceFileReady(path) }()
	select {
	case <-ctx.Done():
		return false
	case ready := <-done:
		return ready
	}
}

func (a *App) readWorkspaceArchiveContext(ctx context.Context, slug string) (*Archive, RawExport, error) {
	return a.readWorkspaceArchiveProgress(ctx, slug, nil)
}

func (a *App) readWorkspaceSource(ctx context.Context, slug string) (RawExport, error) {
	raw, err := archive.ReadRawExportContext(ctx, a.sourcePath(slug))
	if err != nil {
		return RawExport{}, err
	}
	meta, err := a.readWorkspaceMeta(slug)
	if err != nil && !os.IsNotExist(err) {
		return RawExport{}, fmt.Errorf("读取聊天元数据失败：%w", err)
	}
	chat := chatFromRaw(raw)
	if meta.Chat.ID != "" && chat.ID != "" && (meta.Chat.ID != chat.ID || !CompatibleChatTypes(meta.Chat.Type, chat.Type)) {
		return RawExport{}, errors.New("聊天元数据与 result.json 的聊天 ID 或类型不一致，请核对档案")
	}
	return raw, nil
}

func (a *App) readWorkspaceArchiveProgress(ctx context.Context, slug string, progress func(int, int)) (*Archive, RawExport, error) {
	if err := ctx.Err(); err != nil {
		return nil, RawExport{}, err
	}
	if _, err := checkedWorkspaceDir(a.Settings.LibraryRoot, slug); err != nil {
		return nil, RawExport{}, err
	}
	sourcePath := a.sourcePath(slug)
	if !sourceFileReadyContext(ctx, sourcePath) {
		if err := ctx.Err(); err != nil {
			return nil, RawExport{}, err
		}
		if a.hasOfficialExport(slug) {
			arc, err := a.buildOfficialArchive(slug, false)
			return arc, RawExport{}, err
		}
		return nil, RawExport{}, fmt.Errorf("找不到聊天源数据: %s", sourcePath)
	}
	raw, err := a.readWorkspaceSource(ctx, slug)
	if err != nil {
		return nil, RawExport{}, err
	}
	files, err := a.checkedOfficialMedia(ctx, slug, false)
	if err != nil {
		return nil, RawExport{}, err
	}
	arc, err := archive.BuildArchiveFromExportProgress(ctx, raw, a.storageDirs(slug), files, progress)
	return arc, raw, err
}

func (a *App) buildWorkspace(slug string) (*Archive, error) {
	return a.buildWorkspaceModeWithProgress(slug, true, nil)
}

func (a *App) buildWorkspaceMode(slug string, rebuildLibrary bool) (*Archive, error) {
	return a.buildWorkspaceModeWithProgress(slug, rebuildLibrary, nil)
}

func (a *App) buildWorkspaceModeWithProgress(slug string, rebuildLibrary bool, progress func(OperationProgress)) (*Archive, error) {
	return a.buildWorkspaceModeWithProgressCtx(context.Background(), slug, rebuildLibrary, progress)
}

func (a *App) buildWorkspaceModeWithProgressCtx(ctx context.Context, slug string, rebuildLibrary bool, progress func(OperationProgress)) (*Archive, error) {
	return a.buildWorkspaceWithCovers(ctx, slug, rebuildLibrary, a.Settings.GenerateThumbnails, progress)
}

func (a *App) buildWorkspaceWithCovers(ctx context.Context, slug string, rebuildLibrary, generateThumbnails bool, progress func(OperationProgress)) (*Archive, error) {
	if err := a.guardWritable(); err != nil {
		return nil, err
	}
	stage := func(n int, message, detail string) error {
		if e := ctx.Err(); e != nil {
			return e
		}
		if progress != nil {
			progress(OperationProgress{Stage: fmt.Sprintf("步骤 %d/8 · %s", n, message), Detail: detail, Current: int64(n - 1), Total: 8, Unit: "阶段", Percent: (n - 1) * 100 / 8})
		}
		return nil
	}
	if e := stage(1, "扫描媒体与旧官方归档", "读取聊天源数据、复用已有文件并校验媒体大小"); e != nil {
		return nil, e
	}
	if err := a.ensureLibraryDirs(); err != nil {
		return nil, err
	}
	if _, err := checkedWorkspaceDir(a.Settings.LibraryRoot, slug); err != nil {
		return nil, err
	}
	if _, err := a.organizeDocumentFilesContext(ctx, slug); err != nil {
		return nil, err
	}
	jsonPath := a.sourcePath(slug)
	var arc *Archive
	var err error
	if sourceFileReadyContext(ctx, jsonPath) {
		raw, readErr := a.readWorkspaceSource(ctx, slug)
		if readErr != nil {
			return nil, readErr
		}
		files, loadErr := a.checkedOfficialMedia(ctx, slug, true)
		if loadErr != nil {
			return nil, loadErr
		}
		arc, err = archive.BuildArchiveFromExportContext(ctx, raw, a.storageDirs(slug), files)
	} else {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if a.hasOfficialExport(slug) {
			// Official HTML exports have no result.json. Parse their pages directly so
			// thumbnails, search, date navigation and offline pages still work, then
			// keep a normalized source so later online updates are incremental.
			arc, err = a.buildOfficialArchive(slug, true)
			if err == nil {
				err = a.persistOfficialSource(slug, arc)
			}
		} else {
			return nil, fmt.Errorf("找不到聊天源数据: %s", jsonPath)
		}
	}
	if err != nil {
		return nil, err
	}
	if e := stage(2, "图片/视频缩略图", "增量生成缺失封面；已缓存图片不会重复处理"); e != nil {
		return nil, e
	}
	// v9.5 restores local thumbnails as the default because they materially improve
	// timeline/gallery responsiveness. Generation is cached, background-priority and
	// reports progress to interactive callers, so the first build is visible rather
	// than looking frozen.
	if generateThumbnails {
		plan := a.planThumbnails(ctx, slug, arc)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		decoder := ""
		if len(plan.tasks) > 0 {
			decoder = media.FindFFmpeg()
		}
		if decoder == "" && plan.needsFFmpeg {
			if progress != nil {
				progress(OperationProgress{Stage: "步骤 2/8 · 自动安装视频预览引擎", Detail: "正在下载并校验 FFmpeg，安装完成后继续构建"})
			}
			var e error
			decoder, e = media.EnsureFFmpegInstalled(ctx, func(done, total int64, phase string) {
				if progress != nil {
					progress(OperationProgress{Stage: phase, Detail: "FFmpeg 安装程序正在准备", Current: done, Total: total, Unit: "字节", Percent: 12})
				}
			})
			if e != nil {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				// The thumbnail plan can still render native image formats.
				decoder = ""
				if progress != nil {
					progress(OperationProgress{Stage: "视频预览引擎不可用", Detail: "继续生成图片封面和网页，视频封面可稍后补齐"})
				}
			}
		}
		if err := plan.generate(ctx, arc, decoder, func(done, total int, name string) {
			if progress == nil {
				return
			}
			detail := "缓存图片及视频预览"
			if strings.TrimSpace(name) != "" {
				detail = truncatePlain(name, 72)
			}
			progress(OperationProgress{Stage: "步骤 2/8 · 图片及视频封面", Detail: fmt.Sprintf("已处理 %d/%d 张 · 复用 %d 张 · %s", done, total, plan.cached, detail), Current: int64(done), Total: int64(total), Unit: "张", Percent: (100 + done*100/max(total, 1)) / 8})
		}); err != nil {
			return nil, err
		}
	}
	if e := stage(3, "整理缩略图完整性", "记录不能解码的文件，以便稍后补齐"); e != nil {
		return nil, e
	}
	// A video can exist while its thumbnail is absent (e.g. ffmpeg not installed).
	// Expose that distinction rather than silently implying every video has a poster.
	arc.Stats.MissingVideoPreviews = 0
	arc.Stats.MissingImagePreviews = 0
	for _, m := range arc.Messages {
		for _, media := range m.Media {
			if media.Kind == "video" && media.Thumb == "" {
				arc.Stats.MissingVideoPreviews++
			}
			if media.Kind == "image" && media.Thumb == "" {
				arc.Stats.MissingImagePreviews++
			}
		}
	}
	if e := stage(4, "归档数据序列化", "生成供离线网页直接读取的数据文件"); e != nil {
		return nil, e
	}
	if err := os.MkdirAll(a.dataDir(slug), 0755); err != nil {
		return nil, err
	}
	payload, err := json.Marshal(arc)
	if err != nil {
		return nil, err
	}
	js := append([]byte("window.__TAK_CHAT_DATA__ = "), payload...)
	js = append(js, []byte(";\n")...)
	if err := platform.AtomicWriteFile(filepath.Join(a.dataDir(slug), "archive-data.js"), js, 0644); err != nil {
		return nil, err
	}
	if e := stage(5, "全文搜索索引", "整理消息内容与文件名以支持本地搜索"); e != nil {
		return nil, e
	}
	if err := a.writeSearchIndex(slug, arc); err != nil {
		return nil, err
	}
	if e := stage(6, "全量日期与分页索引", "建立跨页日期导航及消息 ID 到分页的映射"); e != nil {
		return nil, e
	}
	if err := a.writeDateIndex(slug, arc); err != nil {
		return nil, err
	}
	if err := a.writeMediaIndex(slug, arc); err != nil {
		return nil, err
	}
	if e := stage(7, "生成聊天 HTML 页面", "使用 telegram-export-beautifier 的消息视图，保留分页与媒体灯箱"); e != nil {
		return nil, e
	}
	if err := a.buildBeautifierPagesContext(ctx, slug, arc); err != nil {
		return nil, err
	}
	if e := stage(8, "保存统计与归档报告", "写入完整性结果并刷新档案库元数据"); e != nil {
		return nil, e
	}
	report := archive.ReportFromArchive(arc)
	if err := writeJSON(a.reportPath(slug), report); err != nil {
		return nil, err
	}
	first, last := archive.ArchiveTimeRange(arc)
	meta, metaErr := a.readWorkspaceMeta(slug)
	if metaErr != nil && !os.IsNotExist(metaErr) {
		return nil, fmt.Errorf("读取聊天元数据失败：%w", metaErr)
	}
	if meta.Slug == "" {
		meta.Slug = slug
		meta.ImportedAt = time.Now()
	}
	oldChat := meta.Chat
	meta.Chat = arc.Chat
	if meta.Chat.ID == "" {
		meta.Chat.ID = oldChat.ID
	}
	if meta.Chat.Type == "" || (meta.Chat.Type == "official" && oldChat.Type != "") {
		meta.Chat.Type = oldChat.Type
	}
	meta.UpdatedAt = time.Now()
	meta.MessageCount = arc.Stats.Messages
	meta.MediaCount = arc.Stats.MediaFiles
	meta.MissingCount = arc.Stats.MissingMedia
	meta.FirstTS = first
	meta.LastTS = last
	meta.SourceVersion = version
	if err := a.writeWorkspaceMeta(slug, meta); err != nil {
		return nil, fmt.Errorf("保存聊天元数据失败：%w", err)
	}
	if err := a.writeWorkspaceRedirect(slug); err != nil {
		return nil, err
	}
	if rebuildLibrary {
		if err := a.buildLibrary(); err != nil {
			return nil, err
		}
	}
	if progress != nil {
		progress(OperationProgress{Stage: "归档构建完成", Detail: fmt.Sprintf("%d 条消息 · %d 个媒体 · 缺失 %d", arc.Stats.Messages, arc.Stats.MediaFiles, arc.Stats.MissingMedia), Current: 8, Total: 8, Unit: "阶段", Percent: 100})
	}
	return arc, nil
}

func (a *App) writeWorkspaceRedirect(slug string) error {
	html := `<!doctype html><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Telegram Archive</title><script>location.replace('messages.html')</script><p><a href="messages.html">打开聊天归档</a></p>`
	return platform.AtomicWriteFile(filepath.Join(a.workspaceDir(slug), "index.html"), []byte(html), 0644)
}

func formatMetaTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(time.RFC3339)
}

func (a *App) syncLibraryUIAssets() error {
	if strings.TrimSpace(a.Settings.LibraryRoot) == "" {
		return nil
	}
	for _, name := range []string{
		"index.html", "favicon.svg", "favicon.ico", "app.css", "app.js", "tak-lightbox.css", "tak-lightbox.js", "tak-prelude.js", "tak-bridge.css", "tak-bridge.js",
		"themes.js", "theme-icons.js", "reader.css", "reader.js", "reader-chat.css", "reader-chat.js",
		"media-source.js", "media-favorites.js", "cinema.css", "cinema.js", "reader-flow.js",
		"media-light.js", "media-light.css", "reader-calendar.js",
		"gallery.css", "gallery.js", "reader.html", "gallery.html",
	} {
		b, err := fs.ReadFile(static.UI, "ui/"+name)
		if err != nil {
			return err
		}
		dst := filepath.Join(a.Settings.LibraryRoot, name)
		if !strings.HasSuffix(name, ".html") && name != "favicon.svg" && name != "favicon.ico" {
			assets := filepath.Join(a.Settings.LibraryRoot, "assets")
			if err := os.MkdirAll(assets, 0755); err != nil {
				return err
			}
			dst = filepath.Join(assets, name)
		}
		if existing, err := os.ReadFile(dst); err == nil && bytes.Equal(existing, b) {
			continue
		}
		if err := platform.AtomicWriteFile(dst, b, 0644); err != nil {
			return err
		}
	}
	return nil
}

func (a *App) buildLibrary() error {
	libraryProjectionMu.Lock()
	defer libraryProjectionMu.Unlock()
	if err := a.ensureLibraryDirs(); err != nil {
		return err
	}
	workspaces, err := a.scanWorkspaces(true)
	if err != nil {
		return err
	}
	if err := a.ensureBeautifierAssets(nil); err != nil {
		return err
	}
	if err := a.syncLibraryUIAssets(); err != nil {
		return err
	}
	organization, err := readChatOrganization(a.Settings.LibraryRoot)
	if err != nil {
		return fmt.Errorf("无法读取聊天分组：%w", err)
	}
	groups := organization.Groups
	manifest := LibraryManifest{SchemaVersion: schemaVersion, Generator: "TelegramArchiveKit/" + version, GeneratedAt: time.Now().Format(time.RFC3339), Groups: groups}
	for _, meta := range workspaces {
		presentation, err := readChatPresentationFrom(a.Settings.LibraryRoot, meta.Slug, organization)
		if err != nil {
			// A damaged optional presentation file must not stop archive builds.
			// Leave the original file untouched so it can still be recovered.
			presentation = chatPresentation{}
		}
		if presentation.GroupID != "" && !groupExists(groups, presentation.GroupID) {
			presentation.GroupID = ""
		}
		lc := LibraryChat{Slug: meta.Slug, Name: meta.Chat.Name, Type: meta.Chat.Type, ID: meta.Chat.ID, Messages: meta.MessageCount, MediaFiles: meta.MediaCount, Missing: meta.MissingCount, FirstTS: meta.FirstTS, LastTS: meta.LastTS, ImportedAt: formatMetaTime(meta.ImportedAt), UpdatedAt: formatMetaTime(meta.UpdatedAt), FolderName: meta.Slug, OfficialExports: len(meta.OfficialExports), DataScript: "chats/" + meta.Slug + "/data/archive-data.js", SourceRel: "chats/" + meta.Slug + "/source/result.json", ReportRel: "chats/" + meta.Slug + "/archive-report.json", WorkspaceRel: "chats/" + meta.Slug + "/", MessagesRel: "chats/" + meta.Slug + "/messages.html"}
		lc.DisplayName, lc.GroupID = presentation.DisplayName, presentation.GroupID
		if !fileExists(a.sourcePath(meta.Slug)) {
			lc.SourceRel = ""
			// Official-only chats gain generated data/pages after a build. Keep
			// using the Telegram export HTML only until that first build exists.
			if !fileExists(filepath.Join(a.dataDir(meta.Slug), "archive-data.js")) {
				lc.DataScript = ""
				lc.ReportRel = ""
				if rel := a.primaryOfficialMessagesRel(meta.Slug); rel != "" {
					lc.MessagesRel = rel
				}
			}
		}
		var rep Report
		if b, err := os.ReadFile(a.reportPath(meta.Slug)); err == nil && json.Unmarshal(b, &rep) == nil {
			lc.Messages = rep.Stats.Messages
			lc.MediaFiles = rep.Stats.MediaFiles
			lc.Images = rep.Stats.Images
			lc.Videos = rep.Stats.Videos
			lc.Audio = rep.Stats.Audio
			lc.Files = rep.Stats.Files
			lc.Missing = rep.Stats.MissingMedia
		}
		// Count actual generated pagination files rather than guessing from the
		// number of Telegram messages (album groups can reduce visible rows).
		if pages, err := os.ReadDir(a.workspaceDir(meta.Slug)); err == nil {
			for _, entry := range pages {
				n := strings.ToLower(entry.Name())
				if !entry.IsDir() && (n == "messages.html" || (strings.HasPrefix(n, "messages") && strings.HasSuffix(n, ".html") && len(n) > len("messages.html"))) {
					lc.Pages++
				}
			}
		}
		manifest.Chats = append(manifest.Chats, lc)
	}
	b, err := json.Marshal(manifest)
	if err != nil {
		return err
	}
	js := append([]byte("window.__TAK_LIBRARY__ = "), b...)
	js = append(js, []byte(";\n")...)
	if err := platform.AtomicWriteFile(filepath.Join(a.Settings.LibraryRoot, "library-data.js"), js, 0644); err != nil {
		return err
	}
	return writeJSON(filepath.Join(a.Settings.LibraryRoot, "library.json"), manifest)
}

func (a *App) generateMissingJSON(slug string) (int, string, error) {
	return a.generateMissingWithin(slug, nil)
}

func (a *App) generateMissingWithin(slug string, only map[string]bool) (int, string, error) {
	return a.generateMissingWithinContext(context.Background(), slug, only)
}

func (a *App) generateMissingWithinContext(ctx context.Context, slug string, only map[string]bool) (int, string, error) {
	return a.generateMissingProgress(ctx, slug, only, 0, nil)
}

func (a *App) generateMissingProgress(ctx context.Context, slug string, only map[string]bool, start int, report func(PreparationProgress)) (int, string, error) {
	if err := ctx.Err(); err != nil {
		return 0, "", err
	}
	if err := a.guardWritable(); err != nil {
		return 0, "", err
	}
	if _, err := checkedWorkspaceDir(a.Settings.LibraryRoot, slug); err != nil {
		return 0, "", err
	}
	if _, err := a.organizeDocumentFilesContext(ctx, slug); err != nil {
		return 0, "", err
	}
	mid := start + (100-start)*2/3
	arc, _, err := a.readWorkspaceArchiveProgress(ctx, slug, func(done, total int) {
		if report != nil {
			report(PreparationProgress{Stage: "正在核对下载范围", Start: start, End: mid, Done: done, Total: total, Unit: "条消息"})
		}
	})
	if err != nil {
		return 0, "", err
	}
	missing := map[string]bool{}
	for _, id := range arc.Missing {
		if only == nil || only[id] {
			missing[id] = true
		}
	}
	if len(missing) == 0 {
		return 0, "", nil
	}
	b, err := os.ReadFile(a.sourcePath(slug))
	if err != nil {
		return 0, "", err
	}
	var root map[string]any
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.UseNumber()
	if err := dec.Decode(&root); err != nil {
		return 0, "", err
	}
	arr, _ := root["messages"].([]any)
	filtered := make([]any, 0, len(missing))
	stride := max(1, len(arr)/200)
	for i, item := range arr {
		if err := ctx.Err(); err != nil {
			return 0, "", err
		}
		m, ok := item.(map[string]any)
		if ok && missing[archive.AnyString(m["id"])] {
			filtered = append(filtered, item)
		}
		if report != nil && ((i+1)%stride == 0 || i+1 == len(arr)) {
			report(PreparationProgress{Stage: "正在生成下载清单", Start: mid, End: 99, Done: i + 1, Total: len(arr), Unit: "条消息"})
		}
	}
	root["messages"] = filtered
	out, _ := json.MarshalIndent(root, "", "  ")
	work := filepath.Join(a.runtimeDir(), "work", slug)
	if err := os.MkdirAll(work, 0755); err != nil {
		return 0, "", err
	}
	path := filepath.Join(work, "missing.json")
	if only != nil {
		path = filepath.Join(work, "planned-missing.json")
	}
	if err := os.WriteFile(path, out, 0644); err != nil {
		return 0, "", err
	}
	return len(filtered), path, nil
}

func (a *App) verifyWorkspace(slug string) (*Archive, error) {
	return a.buildArchiveForWorkspace(slug)
}

func (a *App) deleteWorkspace(slug string) error {
	if err := a.guardWritable(); err != nil {
		return err
	}
	root, err := checkedWorkspaceDir(a.Settings.LibraryRoot, slug)
	if err != nil {
		return err
	}
	if err := os.RemoveAll(root); err != nil {
		return err
	}
	a.notifyWorkspaceChanged(slug)
	if a.Settings.LastWorkspaceSlug == slug {
		a.Settings.LastWorkspaceSlug = ""
		_ = a.saveSettings()
	}
	return a.buildLibrary()
}

func writeJSON(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return platform.AtomicWriteFile(path, b, 0644)
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		return err
	}
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Close())
}

func (a *App) removeZeroByteMedia(slug string) int {
	count := 0
	for _, dir := range a.storageDirs(slug) {
		_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			if info, er := d.Info(); er == nil && info.Size() == 0 {
				if os.Remove(path) == nil {
					count++
				}
			}
			return nil
		})
	}
	return count
}

// organizeDocumentFiles moves non-media documents out of media/ into files/.
// It is idempotent and never deletes: a destination that already exists with
// the same size means the file was relocated earlier or by another library.
func readDirContext(ctx context.Context, path string) ([]os.DirEntry, error) {
	done := make(chan struct {
		entries []os.DirEntry
		err     error
	}, 1)
	go func() {
		entries, err := os.ReadDir(path)
		done <- struct {
			entries []os.DirEntry
			err     error
		}{entries: entries, err: err}
	}()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case r := <-done:
		return r.entries, r.err
	}
}

func (a *App) organizeDocumentFiles(slug string) (int, error) {
	return a.organizeDocumentFilesContext(context.Background(), slug)
}

func (a *App) organizeDocumentFilesContext(ctx context.Context, slug string) (int, error) {
	src := a.mediaDir(slug)
	dst := a.filesDir(slug)
	for _, dir := range []string{src, dst} {
		if err := checkWorkspaceDirectory(dir); err != nil && !os.IsNotExist(err) {
			return 0, err
		}
	}
	entries, err := readDirContext(ctx, src)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	moved := 0
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return moved, err
		}
		if !e.Type().IsRegular() || !archive.IsDocumentKind(e.Name()) {
			continue
		}
		if archive.IsIncompleteMediaFile(e.Name()) {
			// A stopped/failed download can leave a temporary file in media/.
			// Never move it into files/ while the downloader may still own it.
			continue
		}
		from := filepath.Join(src, e.Name())
		info, er := e.Info()
		if er != nil {
			return moved, er
		}
		if info.Size() == 0 {
			continue
		}
		to := filepath.Join(dst, e.Name())
		// Keep all previous conflicts, including the legacy _<slug> copy.
		for n := 1; ; n++ {
			st, er := os.Lstat(to)
			if os.IsNotExist(er) {
				break
			}
			if er != nil {
				return moved, er
			}
			if st.Mode().IsRegular() && st.Size() == info.Size() {
				to = ""
				break
			}
			ext := filepath.Ext(e.Name())
			to = filepath.Join(dst, fmt.Sprintf("%s_%d%s", strings.TrimSuffix(e.Name(), ext), n, ext))
		}
		if to == "" {
			continue
		}
		if er := os.MkdirAll(dst, 0755); er != nil {
			return moved, er
		}
		if er := os.Rename(from, to); er != nil {
			if os.IsNotExist(er) {
				continue
			}
			if cerr := copyFile(from, to); cerr != nil {
				if os.IsNotExist(cerr) {
					continue
				}
				return moved, fmt.Errorf("移动文档到 files/ 失败: %w", cerr)
			}
			if er := os.Remove(from); er != nil && !os.IsNotExist(er) {
				return moved, er
			}
		}
		moved++
	}
	return moved, nil
}

// estimateMissingMedia reports the number of currently missing media messages and the
// sum of file_size values available in result.json. Telegram JSON does not always carry
// file_size, so knownCount/knownBytes are explicitly partial estimates.
func (a *App) estimateMissingMedia(slug string) (count int, knownCount int, knownBytes int64, err error) {
	arc, err := a.buildArchiveForWorkspace(slug)
	if err != nil {
		return 0, 0, 0, err
	}
	missing := make(map[string]bool, len(arc.Missing))
	for _, id := range arc.Missing {
		missing[id] = true
	}
	for _, m := range arc.Messages {
		if !missing[m.ID] {
			continue
		}
		count++
		if m.ExpectedSize > 0 {
			knownCount++
			knownBytes += m.ExpectedSize
		}
	}
	return count, knownCount, knownBytes, nil
}

// estimateMissingPlan reports every currently missing media message together
// with the expected sizes available in result.json. It is read-only: previews
// use it before a download task exists, without touching the paused task plan.
func (a *App) estimateMissingPlan(slug string) (downloadPlan, *Archive, error) {
	return a.estimateMissingPlanContext(context.Background(), slug)
}

func (a *App) estimateMissingPlanContext(ctx context.Context, slug string) (downloadPlan, *Archive, error) {
	return a.estimateMissingPlanProgress(ctx, slug, nil)
}

func (a *App) estimateMissingPlanProgress(ctx context.Context, slug string, progress func(int, int)) (downloadPlan, *Archive, error) {
	arc, raw, err := a.readWorkspaceArchiveProgress(ctx, slug, progress)
	if err != nil {
		return downloadPlan{}, nil, err
	}
	if len(arc.Missing) == 0 {
		return downloadPlan{}, arc, nil
	}
	missing := make(map[string]bool, len(arc.Missing))
	for _, id := range arc.Missing {
		missing[id] = true
	}
	return downloadPlanForMessages(raw.Messages, missing), arc, nil
}

func (a *App) normalizeWorkspaceSlugs() bool {
	changed := false
	entries, _ := os.ReadDir(a.chatsDir())
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		m, err := a.readWorkspaceMeta(e.Name())
		if err != nil || strings.TrimSpace(m.Chat.Name) == "" {
			continue
		}
		// Dated slugs are the new canonical naming scheme; keep them in place.
		if isDatedSlug(e.Name()) {
			continue
		}
		want := stableSlug(m.Chat)
		if want == e.Name() {
			continue
		}
		if _, err := os.Stat(a.workspaceDir(want)); err == nil {
			continue
		}
		if err := os.Rename(a.workspaceDir(e.Name()), a.workspaceDir(want)); err != nil {
			continue
		}
		m.Slug = want
		_ = a.writeWorkspaceMeta(want, m)
		if a.Settings.LastWorkspaceSlug == e.Name() {
			a.Settings.LastWorkspaceSlug = want
		}
		changed = true
	}
	if changed {
		_ = a.saveSettings()
		_ = a.buildLibrary()
	}
	return changed
}
