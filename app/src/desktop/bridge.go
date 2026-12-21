package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"telegramarchivekit/desktop/webpublish"
	takapp "telegramarchivekit/internal/app"
)

// Bridge exposes the engine over the asset server at /api/rpc. It is a normal
// same-origin HTTP endpoint inside the WebView2 window: no port, no CORS, no
// generated bindings and no WebView message channel to keep alive.
type Bridge struct {
	facade            *takapp.Facade
	window            *application.WebviewWindow
	trayWindow        *application.WebviewWindow
	profile           *ProfileService
	online            *OnlineService
	publication       *webpublish.Controller
	syncPlans         *SyncPlanService
	syncPlansError    error
	remoteConnections *remoteConnections
	proxyService      *ProxyService
	archiveMu         sync.Mutex
	syncPlanBindMu    sync.Mutex

	mu      sync.Mutex
	mountMu sync.Mutex
	mounts  map[string]*rcloneMount
	pending *PendingInput
	notice  *Notice
	dialog  *PickedDialog
	nav     *PendingNav
	seq     int64

	previewMu         sync.Mutex
	previewProgress   OnlineExportProgress
	previewCancel     context.CancelFunc
	previewGeneration uint64
	planPreviewMu     sync.Mutex
	planPreviews      map[string]syncPlanStagedPreview
	planPreviewCancel context.CancelFunc
	planPreviewGen    uint64
	remoteMediaSlots  chan struct{}
	thumbFlights      sync.Map
	remoteCacheSweeps sync.Map

	fsWindow fsWindowState

	shuttingDown atomic.Bool
	quitOnce     sync.Once
	cleanupOnce  sync.Once
	taskbarMu    sync.Mutex
	taskbarLast  taskbarState
}

type taskbarState struct {
	set           bool
	hwnd          uintptr
	active        bool
	indeterminate bool
	permille      uint64
}

// fsWindowState is a screen-covering window placement used instead of Wails'
// fullscreen style switch. SetWindowPos resizes the WebView2 child in the same
// message turn, while the fullscreen style change leaves unpainted pixels for
// several frames on this WebView2 build.
type fsWindowState struct {
	Active    bool
	AlwaysTop bool
}

// SessionCheckReply adds the live Telegram profile to the existing check result.
type SessionCheckReply struct {
	takapp.SessionCheckDTO
	Profile *AccountProfile `json:"profile,omitempty"`
	Source  string          `json:"source,omitempty"`
}

// PickedDialog is the asynchronous result of a native file/folder picker.
type PickedDialog struct {
	Seq     int64    `json:"seq"`
	Kind    string   `json:"kind"`
	Purpose string   `json:"purpose"`
	Paths   []string `json:"paths,omitempty"`
	Folder  string   `json:"folder,omitempty"`
	Error   string   `json:"error,omitempty"`
}

// Notice is a one-shot message (for example a failed tray action) that the
// frontend polls and acknowledges.
type Notice struct {
	Seq  int64  `json:"seq"`
	Text string `json:"text,omitempty"`
}

// PendingInput carries files or folders that arrived through the second
// instance, a shell drop or the command line. The frontend acknowledges it.
type PendingInput struct {
	Seq     int64    `json:"seq"`
	Paths   []string `json:"paths,omitempty"`
	Folders []string `json:"folders,omitempty"`
	Source  string   `json:"source,omitempty"`
}

// PendingNav carries a tray/host page navigation request so the frontend
// reliably switches pages even when waking from a hidden/minimized window.
type PendingNav struct {
	Seq  int64  `json:"seq"`
	Page string `json:"page"`
}

// stateReply flattens DesktopState and adds the pending drop.
type stateReply struct {
	takapp.DesktopState
	Pending *PendingInput    `json:"pending,omitempty"`
	Notice  *Notice          `json:"notice,omitempty"`
	Dialog  *PickedDialog    `json:"dialog,omitempty"`
	Nav     *PendingNav      `json:"nav,omitempty"`
	Proxy   *ProxySummaryDTO `json:"proxy,omitempty"`
}

func NewBridge(f *takapp.Facade) *Bridge {
	online := NewOnlineService(f.ConfigDir())
	online.libraryKey = f.LibraryKey
	return &Bridge{
		facade:           f,
		profile:          NewProfileService(f.ConfigDir()),
		online:           online,
		mounts:           make(map[string]*rcloneMount),
		remoteMediaSlots: make(chan struct{}, 6),
	}
}

func (b *Bridge) clearSessionCaches(ns string) {
	b.OnlineExportPreviewCancel()
	b.online.Clear(ns)
	b.profile.Clear(ns)
}

// sessionCheck queries Telegram directly with the existing tdl auth key. That
// is much faster than `tdl chat ls` and yields the real account identity.
func (b *Bridge) sessionCheck(timeout int) (result SessionCheckReply) {
	info := b.facade.AccountInfo()
	revision := b.online.revision(info.Namespace)
	defer func() {
		if revision != b.online.revision(info.Namespace) || info.Namespace != b.facade.TdlNamespace() {
			result = SessionCheckReply{SessionCheckDTO: takapp.SessionCheckDTO{State: "unknown", Message: "账号已切换，请重新检查会话", Code: -1}}
		}
	}()
	cached := b.profile.Cached(info.Namespace)
	if b.facade.Running() && info.HasSessionFile {
		msg := "下载任务正在运行，Telegram 授权有效"
		if cached != nil {
			msg = fmt.Sprintf("%s（上次验证：%s）", msg, time.UnixMilli(cached.CheckedAt).Format("15:04"))
		}
		return SessionCheckReply{
			SessionCheckDTO: takapp.SessionCheckDTO{State: "ready", Message: msg, Code: 0},
			Profile:         cached, Source: "inferred",
		}
	}
	if !info.HasSessionFile {
		return SessionCheckReply{SessionCheckDTO: takapp.SessionCheckDTO{
			State: "unauthorized", Message: "当前 namespace 没有本地会话，请先登录", Code: -1,
		}}
	}
	if timeout <= 0 || timeout > 20 {
		timeout = 12
	}
	profile, err := b.profile.Fetch(context.Background(), info.Namespace, b.facade.EffectiveProxy(), time.Duration(timeout)*time.Second)
	if err == nil {
		return SessionCheckReply{
			SessionCheckDTO: takapp.SessionCheckDTO{State: "ready", Message: "Telegram 连接正常，账号资料已更新", Code: 0},
			Profile:         &profile, Source: "live",
		}
	}
	state, message := classifyProfileError(err)
	if state == "busy" && info.Running {
		state = "busy"
		message = "tdl 正在运行（下载或登录中），完成后再检查"
	}
	out := SessionCheckReply{
		SessionCheckDTO: takapp.SessionCheckDTO{State: state, Message: message, Detail: err.Error(), Code: 1},
		Source:          "cache",
	}
	if cached != nil {
		out.Profile = cached
	}
	return out
}

func (b *Bridge) Attach(w *application.WebviewWindow)           { b.window = w }
func (b *Bridge) AttachTrayWindow(w *application.WebviewWindow) { b.trayWindow = w }

func (b *Bridge) hideTrayWindow() {
	if b.trayWindow != nil {
		b.trayWindow.Hide()
	}
}

func (b *Bridge) navigatePage(page string) {
	if page != "" {
		b.mu.Lock()
		b.seq++
		b.nav = &PendingNav{Seq: b.seq, Page: page}
		b.mu.Unlock()
	}
	b.showWindow()
	if b.window != nil && page != "" {
		quoted, _ := json.Marshal(page)
		b.window.ExecJS(fmt.Sprintf(`window.dispatchEvent(new CustomEvent('tak:navigate', { detail: %s }))`, string(quoted)))
	}
}

type TrayStateDTO struct {
	Version        string `json:"version"`
	ProxyRunning   bool   `json:"proxyRunning"`
	ProxyNode      string `json:"proxyNode,omitempty"`
	RunningTasks   int    `json:"runningTasks"`
	PubRunning     bool   `json:"pubRunning"`
	HasCurrentChat bool   `json:"hasCurrentChat"`
}

func (b *Bridge) trayState() TrayStateDTO {
	boot := b.facade.Bootstrap()
	out := TrayStateDTO{
		Version:        boot.Version,
		HasCurrentChat: strings.TrimSpace(boot.Current) != "",
	}
	if b.proxyService != nil {
		sum := b.proxyService.Summary()
		out.ProxyRunning = sum.Running
		if sum.EffectiveNode != "" {
			out.ProxyNode = sum.EffectiveNode
		} else {
			out.ProxyNode = sum.NodeName
		}
	}
	for _, t := range b.facade.Tasks() {
		if t.State == "running" || t.State == "retrying" {
			out.RunningTasks++
		}
	}
	if b.publication != nil {
		out.PubRunning = b.publication.Requested()
	}
	return out
}

func (b *Bridge) handleTrayAction(ctx context.Context, action string) (any, error) {
	switch action {
	case "hide":
		b.hideTrayWindow()
		return nil, nil
	case "showMain":
		b.hideTrayWindow()
		b.showWindow()
		return nil, nil
	case "openTasks":
		b.hideTrayWindow()
		b.navigatePage("tasks")
		return nil, nil
	case "openProxy":
		b.hideTrayWindow()
		b.navigatePage("proxy")
		return nil, nil
	case "toggleProxy":
		if b.proxyService != nil {
			next := !b.proxyService.Summary().Running
			raw, _ := json.Marshal(map[string]bool{"enabled": next})
			if _, err := b.proxyService.RPC(ctx, "proxySetEnabled", raw); err != nil {
				return nil, err
			}
		}
		return b.trayState(), nil
	case "syncCurrent":
		b.hideTrayWindow()
		if _, err := b.syncCurrent(); err != nil {
			b.QueueNotice("同步失败：" + err.Error())
		} else {
			b.navigatePage("tasks")
		}
		return nil, nil
	case "openLibrary":
		b.hideTrayWindow()
		if err := b.facade.OpenLibrary(""); err != nil {
			b.QueueNotice("打开档案库网页失败：" + err.Error())
		}
		return nil, nil
	case "revealLibrary":
		b.hideTrayWindow()
		if err := b.facade.RevealLibrary(); err != nil {
			b.QueueNotice("打开档案库目录失败：" + err.Error())
		}
		return nil, nil
	case "openPublish":
		b.hideTrayWindow()
		b.navigatePage("publish")
		return nil, nil
	case "stopPublish":
		if b.publication != nil && b.publication.Requested() {
			if err := b.publication.Stop(); err != nil {
				b.QueueNotice(err.Error())
				return nil, err
			}
		}
		return b.trayState(), nil
	case "revealLogs":
		b.hideTrayWindow()
		if err := b.facade.RevealLogs(); err != nil {
			b.QueueNotice("打开日志目录失败：" + err.Error())
		}
		return nil, nil
	case "quit":
		b.hideTrayWindow()
		go b.quit()
		return nil, nil
	default:
		return nil, errors.New("未知托盘操作: " + action)
	}
}

func (b *Bridge) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/media" {
			b.serveMedia(w, r)
			return
		}
		if r.URL.Path == "/api/chat-avatar" {
			b.serveChatAvatar(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			b.serve(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

type apiRequest struct {
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

type apiReply struct {
	OK     bool   `json:"ok"`
	Result any    `json:"result,omitempty"`
	Error  string `json:"error,omitempty"`
}

func (b *Bridge) serve(w http.ResponseWriter, r *http.Request) {
	defer func() {
		if rec := recover(); rec != nil {
			log.Printf("rpc panic on %s: %v\n%s", r.URL.Path, rec, debug.Stack())
			_ = json.NewEncoder(w).Encode(apiReply{Error: "内部错误，详见桌面日志"})
		}
	}()
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		_ = json.NewEncoder(w).Encode(apiReply{Error: "仅支持 POST"})
		return
	}
	var req apiRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&req); err != nil {
		_ = json.NewEncoder(w).Encode(apiReply{Error: "请求格式错误"})
		return
	}
	result, err := b.dispatch(r.Context(), req.Method, req.Params)
	if err != nil {
		_ = json.NewEncoder(w).Encode(apiReply{Error: err.Error()})
		return
	}
	_ = json.NewEncoder(w).Encode(apiReply{OK: true, Result: result})
}

type apiParams struct {
	Theme               string                   `json:"theme"`
	Slug                string                   `json:"slug"`
	Folder              string                   `json:"folder"`
	Mode                string                   `json:"mode"`
	Root                string                   `json:"root"`
	Dst                 string                   `json:"dst"`
	Path                string                   `json:"path"`
	Drive               string                   `json:"drive"`
	Peer                string                   `json:"peer"`
	Token               string                   `json:"token"`
	Limit               int                      `json:"limit"`
	Name                string                   `json:"name"`
	Action              string                   `json:"action"`
	GroupID             string                   `json:"groupId"`
	Slugs               []string                 `json:"slugs"`
	Title               string                   `json:"title"`
	Initial             string                   `json:"initial"`
	Paths               []string                 `json:"paths"`
	Peers               []string                 `json:"peers"`
	Batch               []onlineBatchRequestItem `json:"batch"`
	Settings            *takapp.SettingsDTO      `json:"settings"`
	Kind                string                   `json:"kind"`
	ID                  string                     `json:"id"`
	IDs                 []string                   `json:"ids"`
	TaskID              string                     `json:"taskId"`
	Items               []takapp.SkippedMediaEntry `json:"items"`
	Text                string                     `json:"text"`
	Timeout             int                      `json:"timeout"`
	Width               int                      `json:"width"`
	Height              int                      `json:"height"`
	Fullscreen          bool                     `json:"fullscreen"`
	Cover               string                   `json:"cover"`
	Sharp               string                   `json:"sharp"`
	From                []int                    `json:"from"`
	To                  []int                    `json:"to"`
	Radius              int                      `json:"radius"`
	Duration            int                      `json:"duration"`
	Fade                int                      `json:"fade"`
	Concurrent          int                      `json:"concurrent"`
	Threads             int                      `json:"threads"`
	StallTimeoutSeconds int                      `json:"stallTimeoutSeconds"`
	StalledFileRetries  int                      `json:"stalledFileRetries"`
	NetworkRetryMinutes int                      `json:"networkRetryMinutes"`
	UnknownRetryCount   int                      `json:"unknownRetryCount"`
	MaxRepairPasses     int                      `json:"maxRepairPasses"`
	TransferAdjustment  string                   `json:"transferAdjustment"`
	ReconnectTimeout    string                   `json:"reconnectTimeout"`
	X                   int                      `json:"x"`
	Y                   int                      `json:"y"`
	Seq                 int64                    `json:"seq"`
	Purpose             string                   `json:"purpose"`
	Query               string                   `json:"query"`
	Sort                string                   `json:"sort"`
	Page                int                      `json:"page"`
	PageSize            int                      `json:"pageSize"`
	Version             string                   `json:"version"`
	Refresh             bool                     `json:"refresh"`
	Retry               bool                     `json:"retry"`
	LibraryKey          string                   `json:"libraryKey"`
	Target              string                   `json:"target"`
	OlderThanHours      int                      `json:"olderThanHours"`
	AvatarColor         string                   `json:"avatarColor"`
	AvatarData          string                   `json:"avatarData"`
	AvatarFont          string                   `json:"avatarFont"`
	AvatarSize          int                      `json:"avatarSize"`
	AvatarInk           string                   `json:"avatarInk"`
	AvatarWeight        int                      `json:"avatarWeight"`
	KeepAvatar          bool                     `json:"keepAvatar"`
	NewRemoteMount      bool                     `json:"newRemoteMount"`
}

func (b *Bridge) dispatch(ctx context.Context, method string, raw json.RawMessage) (any, error) {
	if strings.HasPrefix(method, "webPublish") {
		return b.publicationRPC(method, raw)
	}
	if strings.HasPrefix(method, "syncPlan") {
		if b.syncPlans == nil {
			if b.syncPlansError != nil {
				return nil, b.syncPlansError
			}
			return nil, errors.New("同步计划尚未初始化")
		}
		return b.syncPlans.RPC(ctx, method, raw)
	}
	if strings.HasPrefix(method, "remoteConnection") && b.remoteConnections != nil {
		return b.remoteConnections.rpc(ctx, method, raw)
	}
	if strings.HasPrefix(method, "proxy") && b.proxyService != nil {
		return b.proxyService.RPC(ctx, method, raw)
	}
	if archiveMutation(method) {
		if !b.archiveMu.TryLock() {
			return nil, takapp.ErrOperationRunning
		}
		defer b.archiveMu.Unlock()
		if b.syncPlans != nil {
			defer b.syncPlans.Wake()
		}
	}
	if needsOpenLibrary(method) && b.facade.ManagedRemoteUnavailable() {
		b.facade.TryResumeRemoteLibrary()
	}
	if b.facade.ManagedRemoteUnavailable() && needsOpenLibrary(method) {
		return nil, errors.New("请先重连远程档案库")
	}
	var p apiParams
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &p)
	}
	if needsOpenLibrary(method) && p.LibraryKey != "" && p.LibraryKey != b.facade.LibraryKey() {
		return nil, errors.New("档案库已切换，请在当前档案库重新操作")
	}
	switch method {
	case "ping":
		return b.facade.Ping(), nil
	case "clientLog":
		log.Printf("client: %s", p.Text)
		return nil, nil
	case "bootstrap":
		return b.facade.Bootstrap(), nil
	case "listChats":
		return b.facade.LibraryChats()
	case "editChatOrganization":
		return b.facade.EditChatOrganization(takapp.ChatOrganizationEdit{
			LibraryKey: p.LibraryKey, Action: p.Action, GroupID: p.GroupID,
			Name: p.Name, Slug: p.Slug, Slugs: p.Slugs,
			AvatarColor: p.AvatarColor, AvatarData: p.AvatarData,
			AvatarFont: p.AvatarFont, AvatarSize: p.AvatarSize, AvatarInk: p.AvatarInk, AvatarWeight: p.AvatarWeight,
			KeepAvatar: p.KeepAvatar,
		})
	case "chatMedia":
		return b.facade.ChatMedia(ctx, takapp.MediaQuery{
			Slug: p.Slug, Kind: p.Kind, Sort: p.Sort, Query: p.Query, Page: p.Page, PageSize: p.PageSize,
			Version: p.Version, Refresh: p.Refresh, LibraryKey: p.LibraryKey,
		})
	case "startImportJSON":
		id, err := b.facade.StartImportJSON(p.Paths)
		if err != nil {
			return nil, err
		}
		return map[string]string{"taskId": id}, nil
	case "startImportOfficial":
		id, err := b.facade.StartImportOfficial(p.Folder, p.Slug, p.Mode)
		if err != nil {
			return nil, err
		}
		return map[string]string{"taskId": id}, nil
	case "startImportOfficialBatch":
		id, err := b.facade.StartImportOfficialBatch(p.Root, p.Mode)
		if err != nil {
			return nil, err
		}
		return map[string]string{"taskId": id}, nil
	case "startExportChat":
		id, err := b.facade.StartExportChat(p.Slug, p.Dst)
		if err != nil {
			return nil, err
		}
		return map[string]string{"taskId": id}, nil
	case "startRefreshWeb":
		id, err := b.facade.StartRefreshWeb(p.Slug)
		if err != nil {
			return nil, err
		}
		return map[string]string{"taskId": id}, nil
	case "startRefreshAllWeb":
		id, err := b.facade.StartRefreshAllWeb()
		if err != nil {
			return nil, err
		}
		return map[string]string{"taskId": id}, nil
	case "startSyncAllMissing":
		id, err := b.facade.StartSyncAllMissing()
		if err != nil {
			return nil, err
		}
		return map[string]string{"taskId": id}, nil
	case "startMergeLibrary":
		id, err := b.facade.StartMergeLibrary(p.Root)
		if err != nil {
			return nil, err
		}
		return map[string]string{"taskId": id}, nil
	case "tasks":
		return b.facade.Tasks(), nil
	case "taskDetail":
		return b.facade.TaskDetail(p.ID)
	case "homeStorage":
		return b.facade.HomeStorage(), nil
	case "refreshHomeStorage":
		return b.RefreshHomeStorage(ctx)
	case "refreshLibraryMediaSummaries":
		return b.facade.RefreshLibraryMediaSummaries(ctx)
	case "clearTasks":
		b.facade.ClearFinishedTasks()
		return nil, nil
	case "clearAllTasks":
		b.facade.ClearAllTasks()
		return nil, nil
	case "deleteTask":
		return nil, b.facade.DeleteTask(p.ID)
	case "revealMedia":
		return nil, b.facade.RevealMedia(p.Slug, p.Path, p.LibraryKey)
	case "openMedia":
		return nil, b.facade.OpenMedia(p.Slug, p.Path, p.LibraryKey)
	case "state":
		return b.stateReply(), nil
	case "ackPending":
		b.ackPending(p.Seq)
		return nil, nil
	case "ackNotice":
		b.ackNotice(p.Seq)
		return nil, nil
	case "startOneClick":
		return b.facade.StartOneClick(p.Slug)
	case "previewBackfill":
		return b.facade.PreviewBackfill(p.Slug)
	case "previewSyncAll":
		return b.facade.PreviewSyncAll()
	case "checkLibraryMetadata":
		return b.facade.CheckLibraryMetadata()
	case "pendingMediaList":
		return b.facade.PendingMediaList(p.Slug, p.TaskID)
	case "skipMediaItems":
		return b.facade.SkipMediaItems(p.Slug, p.Items, p.TaskID)
	case "restoreSkippedMedia":
		return b.facade.RestoreSkippedMedia(p.Slug, p.IDs, p.TaskID)
	case "setDownloadConfig":
		return b.facade.SetDownloadConfig(takapp.DownloadConfigDTO{
			Concurrent: p.Concurrent, Threads: p.Threads,
			StallTimeoutSeconds: p.StallTimeoutSeconds, StalledFileRetries: p.StalledFileRetries,
			NetworkRetryMinutes: p.NetworkRetryMinutes, UnknownRetryCount: p.UnknownRetryCount,
			MaxRepairPasses: p.MaxRepairPasses, TransferAdjustment: p.TransferAdjustment,
			ReconnectTimeout: p.ReconnectTimeout,
		})
	case "cancel":
		return map[string]bool{"cancelled": b.facade.Cancel()}, nil
	case "pause":
		return map[string]bool{"paused": b.facade.Pause()}, nil
	case "stopTask":
		return b.facade.StopTask(p.ID)
	case "openLibrary":
		return nil, b.facade.OpenLibraryTheme(p.Slug, p.Theme)
	case "revealChat":
		return nil, b.facade.RevealChat(p.Slug)
	case "revealLogs":
		return nil, b.facade.RevealLogs()
	case "openPath":
		return nil, b.facade.OpenFolderPath(p.Path)

	case "pickJSON":
		b.startPicker("json", "选择 Telegram Desktop 导出的 result.json（可多选）", p.Purpose, p.Initial)
		return map[string]bool{"started": true}, nil
	case "pickFolder":
		b.startPicker("folder", p.Title, p.Purpose, p.Initial)
		return map[string]bool{"started": true}, nil
	case "pickYAML":
		b.startPicker("yaml", "选择 Clash / Mihomo YAML 配置文件", p.Purpose, p.Initial)
		return map[string]bool{"started": true}, nil
	case "pickExe":
		b.startPicker("exe", "选择本地 mihomo.exe 核心文件", p.Purpose, p.Initial)
		return map[string]bool{"started": true}, nil
	case "ackDialog":
		b.ackDialog(p.Seq)
		return nil, nil

	case "importJSON":
		return b.facade.ImportJSONFiles(p.Paths)
	case "analyzeOfficial":
		return b.facade.AnalyzeOfficial(p.Folder)
	case "analyzeOfficialBatch":
		return b.facade.AnalyzeOfficialBatch(p.Root)
	case "importOfficial":
		return b.facade.ImportOfficial(p.Folder, p.Slug, p.Mode)
	case "deleteChat":
		// archiveMu also serializes switches and automatic remote activation.
		if p.LibraryKey == "" {
			return nil, errors.New("档案库已切换，请重新确认要删除的聊天")
		}
		return nil, b.facade.DeleteChat(p.Slug)
	case "verifyChat":
		return b.facade.VerifyChat(p.Slug)
	case "refreshWeb":
		return nil, b.facade.RefreshWeb(p.Slug)
	case "refreshAllWeb":
		ok, skipped, err := b.facade.RefreshAllWeb()
		if err != nil {
			return nil, err
		}
		return map[string]int{"rebuilt": ok, "skipped": skipped}, nil
	case "exportChat":
		return nil, b.facade.ExportChat(p.Slug, p.Dst)
	case "forgetLibrary":
		return b.facade.ForgetLibraryHistory(p.Root)
	case "switchLibrary":
		if b.remoteConnections != nil {
			return b.remoteConnections.switchLibrary(ctx, p.Root, p.NewRemoteMount)
		}
		if b.publication != nil {
			return nil, b.publication.SwitchLibrary(func() error { return b.facade.SwitchLibrary(p.Root) })
		}
		return nil, b.facade.SwitchLibrary(p.Root)
	case "mergeLibrary":
		ok, total, err := b.facade.MergeLibrary(p.Root)
		if err != nil {
			return nil, err
		}
		return map[string]int{"merged": ok, "total": total}, nil
	case "getSettings":
		return b.facade.GetSettings(), nil
	case "setSettings":
		if p.Settings == nil {
			return nil, errors.New("缺少设置内容")
		}
		return b.facade.SetSettings(*p.Settings)
	case "diagnostics":
		return b.facade.Diagnostics(), nil
	case "remoteStatus":
		if strings.TrimSpace(p.Root) != "" {
			if b.remoteConnections != nil {
				if err := b.remoteConnections.validateExplicitProbe(ctx, p.Root, p.NewRemoteMount); err != nil {
					return nil, err
				}
			}
			return b.facade.RemoteStatusFor(p.Root), nil
		}
		if b.remoteConnections != nil {
			return b.remoteConnections.libraryStatus(ctx, p.Retry, p.LibraryKey)
		}
		return b.facade.RemoteStatus(), nil
	case "remoteTools":
		return b.RemoteTools(), nil
	case "remoteMountDrives":
		return b.availableMountDrives()
	case "clearRemoteCache":
		return b.facade.ClearRemoteCache()
	case "rcloneMount":
		return b.StartRcloneMount(ctx, p.Name, p.Path, p.Drive)
	case "sshMount":
		return b.StartSSHMount(ctx, p.Name, p.Path)
	case "sshVerifyHost", "sshBrowse", "sshConnect":
		return b.sshConnectionRPC(ctx, method, raw)
	case "sshMountInstall":
		return nil, installMountTools(ctx)
	case "rcloneUnmount":
		return nil, b.StopRcloneMount(p.Drive)
	case "listLogs":
		return b.facade.ListLogs(), nil
	case "readLog":
		return b.facade.ReadLog(p.Name)

	case "tdlInfo":
		return b.facade.TdlInfo(), nil
	case "accountInfo":
		return b.facade.AccountInfo(), nil
	case "accountProfile":
		return b.profile.Cached(b.facade.AccountInfo().Namespace), nil
	case "logoutTdl":
		ns := b.facade.AccountInfo().Namespace
		if err := b.facade.LogoutTdl(); err != nil {
			return nil, err
		}
		b.clearSessionCaches(ns)
		return nil, nil
	case "sessionCheck":
		return b.sessionCheck(p.Timeout), nil
	case "captureWindow":
		return b.CaptureWindow()
	case "captureViewerBackdrop":
		return b.captureWindow(640, 480, true)
	case "setWindowFullscreen":
		if b.window == nil {
			return nil, errors.New("窗口尚未初始化")
		}
		return map[string]bool{"fullscreen": b.setScreenFullscreen(p.Fullscreen, p.Cover)}, nil
	case "hideFullscreenCover":
		done := hideFsCover(p.Fade, func() {
			if b.fsWindow.Active && b.window != nil {
				raiseActiveFullscreen(uintptr(b.window.NativeWindow()))
			}
		})
		select {
		case <-done:
			return nil, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	case "showFullscreenCover":
		if b.window == nil || b.window.NativeWindow() == nil {
			return map[string]bool{"shown": false}, nil
		}
		hwnd := uintptr(b.window.NativeWindow())
		if p.Sharp != "" && len(p.From) >= 4 {
			return map[string]bool{"shown": showFsCoverAnimated(hwnd, p.Cover, p.Sharp, p.From, p.To, p.Radius, p.Duration)}, nil
		}
		return map[string]bool{"shown": showFsCover(hwnd, p.Cover)}, nil
	case "animateFullscreenCover":
		return map[string]bool{"animated": animateFsCover(p.From, p.To, p.Radius, p.Duration)}, nil
	case "windowFullscreenState":
		return map[string]bool{"fullscreen": application.InvokeSyncWithResult(func() bool { return b.fsWindow.Active })}, nil
	case "onlineChats":
		return b.OnlineChats(p.Timeout)
	case "onlineChatsCached":
		return b.OnlineChatsCached(), nil
	case "onlineChatForSlug":
		return b.OnlineChatForSlug(p.Slug)
	case "onlineAvatars":
		return b.OnlineAvatars(p.Peers, p.Timeout)
	case "onlineExportPreview":
		return b.OnlineExportPreview(p.Peer, p.Timeout, p.Limit, p.Slug)
	case "onlineExportPreviewProgress":
		return b.OnlineExportPreviewProgress(), nil
	case "onlineExportPreviewCancel":
		b.OnlineExportPreviewCancel()
		return nil, nil
	case "onlineExportDiscard":
		b.OnlineExportDiscard(p.Token)
		return nil, nil
	case "onlineExport":
		return b.OnlineExport(p.Peer, p.Timeout, p.Limit, p.Token, p.Slug)
	case "startOnlineUpdateBatch":
		return b.StartOnlineUpdateBatch(p.Batch, p.Mode)
	case "pauseBatchTask":
		return b.PauseOnlineUpdateBatch(p.ID)
	case "resumeOnlineUpdateBatch":
		return b.ResumeOnlineUpdateBatch(p.ID)
	case "retryOnlineUpdateBatch":
		return b.RetryOnlineUpdateBatch(p.ID)
	case "installTdl":
		return b.facade.InstallTdl()
	case "killTdl":
		killed, err := b.facade.KillTdl()
		if err != nil {
			return nil, err
		}
		return map[string]bool{"killed": killed}, nil
	case "openTdlDir":
		return nil, b.facade.OpenTdlDir()
	case "startLogin":
		return b.facade.StartLoginWithCallback(p.Kind, b.clearSessionCaches)
	case "loginInput":
		return nil, b.facade.LoginInput(p.ID, p.Text)
	case "loginCancel":
		return map[string]bool{"cancelled": b.facade.LoginCancel(p.ID)}, nil

	case "windowResize":
		if b.window != nil {
			if p.Width > 0 && p.Height > 0 {
				w := max(minWindowWidth, p.Width)
				h := max(minWindowHeight, p.Height)
				if p.X >= 0 && p.Y >= 0 {
					b.window.SetPosition(p.X, p.Y)
				}
				b.window.SetSize(w, h)
				b.scheduleSaveWindowBounds()
			}
		}
		return nil, nil
	case "windowMinimize":
		if b.window != nil {
			b.window.Minimise()
		}
		return nil, nil
	case "windowToggleMaximize":
		if b.window != nil {
			b.window.ToggleMaximise()
			b.scheduleSaveWindowBounds()
		}
		return nil, nil
	case "windowClose":
		go b.closeWindow()
		return nil, nil
	case "quitApp":
		go b.quit()
		return nil, nil
	case "syncCurrent":
		return b.syncCurrent()
	case "trayState":
		return b.trayState(), nil
	case "trayAction":
		return b.handleTrayAction(ctx, p.Action)
	case "maintenanceStats":
		return b.maintenanceStats(), nil
	case "maintenanceClean":
		return b.cleanMaintenance(p.Target, p.OlderThanHours), nil
	default:
		return nil, errors.New("未知请求: " + method)
	}
}

func (b *Bridge) stateReply() stateReply {
	st := b.facade.State()
	out := stateReply{DesktopState: st}
	if b.proxyService != nil {
		summary := b.proxyService.Summary()
		out.Proxy = &summary
	}
	b.mu.Lock()
	out.Pending = b.pending
	out.Notice = b.notice
	out.Dialog = b.dialog
	out.Nav = b.nav
	b.mu.Unlock()
	b.updateTaskbar(st)
	return out
}

func (b *Bridge) QueueArgs(args []string) {
	b.queue(args, "启动参数")
}

func (b *Bridge) QueuePaths(paths []string) {
	b.queue(paths, "拖放")
}

func (b *Bridge) queue(raw []string, source string) {
	var files, dirs []string
	for _, p := range raw {
		p = strings.TrimSpace(strings.Trim(p, `"`))
		if p == "" || strings.HasPrefix(p, "--") {
			continue
		}
		st, err := os.Stat(p)
		if err != nil {
			continue
		}
		if st.IsDir() {
			dirs = append(dirs, p)
		} else if strings.EqualFold(filepath.Ext(p), ".json") {
			files = append(files, p)
		}
	}
	if len(files) == 0 && len(dirs) == 0 {
		return
	}
	b.mu.Lock()
	b.seq++
	b.pending = &PendingInput{Seq: b.seq, Paths: files, Folders: dirs, Source: source}
	b.mu.Unlock()
}

func (b *Bridge) startPicker(kind, title, purpose, initial string) {
	if purpose == "" {
		purpose = kind
	}
	go func() {
		var paths []string
		var err error
		if kind == "json" {
			paths, err = showFileDialog(b.owner(), fileDialogOptions{
				Title:      title,
				FilterName: "JSON 文件",
				FilterSpec: "*.json",
				InitialDir: initial,
				Multiple:   true,
			})
		} else if kind == "yaml" {
			paths, err = showFileDialog(b.owner(), fileDialogOptions{
				Title:      title,
				FilterName: "Clash / Mihomo 配置文件",
				FilterSpec: "*.yaml;*.yml",
				InitialDir: initial,
				Multiple:   false,
			})
		} else if kind == "exe" {
			paths, err = showFileDialog(b.owner(), fileDialogOptions{
				Title:      title,
				FilterName: "Mihomo 可执行文件",
				FilterSpec: "*.exe",
				InitialDir: initial,
				Multiple:   false,
			})
		} else {
			paths, err = showFileDialog(b.owner(), fileDialogOptions{Title: title, InitialDir: initial, Folder: true})
		}
		if err != nil {
			log.Printf("picker %s failed: %v", kind, err)
		}
		result := &PickedDialog{Kind: kind, Purpose: purpose, Paths: paths}
		if len(paths) > 0 && kind == "folder" {
			result.Folder = paths[0]
		}
		if err != nil {
			result.Error = err.Error()
			log.Printf("picker %s failed: %v", kind, err)
		}
		b.mu.Lock()
		b.seq++
		result.Seq = b.seq
		b.dialog = result
		b.mu.Unlock()
	}()
}

func (b *Bridge) ackDialog(seq int64) {
	b.mu.Lock()
	if b.dialog != nil && b.dialog.Seq == seq {
		b.dialog = nil
	}
	b.mu.Unlock()
}

func (b *Bridge) QueueNotice(text string) {
	b.mu.Lock()
	b.seq++
	b.notice = &Notice{Seq: b.seq, Text: text}
	b.mu.Unlock()
}

func (b *Bridge) ackNotice(seq int64) {
	b.mu.Lock()
	if b.notice != nil && b.notice.Seq == seq {
		b.notice = nil
	}
	b.mu.Unlock()
}

func (b *Bridge) ackPending(seq int64) {
	b.mu.Lock()
	if b.pending != nil && b.pending.Seq == seq {
		b.pending = nil
	}
	b.mu.Unlock()
}

func (b *Bridge) showWindow() {
	if b.window == nil {
		return
	}
	b.window.Show()
	b.window.Focus()
}

// owner stays 0: IFileOpenDialog deadlocks when given the WebView2 child
// window; an unowned dialog still comes to the foreground when shown.
func (b *Bridge) owner() uintptr {
	return 0
}

// Keep the transition cover visible while Wails switches the native window
// style and WebView2 resizes.
func (b *Bridge) setScreenFullscreen(on bool, cover string) bool {
	if b.shuttingDown.Load() {
		return false
	}
	return application.InvokeSyncWithResult(func() bool {
		return b.applyScreenFullscreen(on, cover)
	})
}

func (b *Bridge) applyScreenFullscreen(on bool, cover string) bool {
	hwnd := uintptr(b.window.NativeWindow())
	if hwnd == 0 {
		return false
	}
	if on {
		if b.fsWindow.Active {
			return true
		}
		alwaysOnTop := windowIsTopmost(hwnd)
		r1, r2 := applyDarkWindowFrame(b.window.NativeWindow())
		if r1 != 0 && r2 != 0 {
			log.Printf("dark window frame failed: hr20=%#x hr19=%#x", r1, r2)
		}
		if cover != "" {
			showFsCover(hwnd, cover)
		}
		b.window.Fullscreen()
		if !b.window.IsFullscreen() {
			return false
		}
		b.fsWindow = fsWindowState{Active: true, AlwaysTop: alwaysOnTop}
		b.window.SetAlwaysOnTop(true)
		markFullscreen(hwnd, true)
		b.window.Focus()
		raiseActiveFullscreen(hwnd)
		raiseFsCover()
		return true
	}
	if !b.fsWindow.Active {
		return false
	}
	// The cover is owned by the transition: on exit the frontend keeps it
	// visible while the window shrinks and fades it out after the page cover
	// has settled at the restored size.
	state := b.fsWindow
	b.fsWindow.Active = false
	b.window.UnFullscreen()
	markFullscreen(hwnd, false)
	b.window.SetAlwaysOnTop(state.AlwaysTop)
	return true
}

func (b *Bridge) closeWindow() {
	if b.window == nil || b.shuttingDown.Load() {
		return
	}
	b.captureWindowBounds()
	running := b.facade.Running()
	login := b.facade.LoginActive()
	if !running && !login {
		b.window.Hide()
		return
	}
	what := "下载任务"
	if login && !running {
		what = "登录会话"
	}
	hide := askHideOrQuit(b.owner(), "仍有"+what+"在进行。选择「是」隐藏到托盘并继续；选择「否」停止任务并退出。")
	if hide {
		b.window.Hide()
		return
	}
	b.quit()
}

func (b *Bridge) shutdownResources() {
	b.cleanupOnce.Do(func() {
		b.shuttingDown.Store(true)
		// Immediately cancel running operations and reap owned tdl children
		// via their Job Objects so syncPlans.Close does not stall on downloads.
		b.facade.BeginShutdown()
		b.facade.StopTrackedTdl()

		if b.publication != nil {
			if err := b.publication.Quit(); err != nil {
				log.Printf("stop web publication: %v", err)
			}
		}
		if b.syncPlans != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			if err := b.syncPlans.Close(ctx); err != nil {
				log.Printf("stop sync plans timed out, continuing shutdown: %v", err)
			}
			cancel()
		}
		if b.remoteConnections != nil {
			b.remoteConnections.close()
		}
		if b.proxyService != nil {
			b.proxyService.Close()
		}
		b.facade.Shutdown()
		b.stopAllRcloneMounts()
	})
}

func (b *Bridge) quit() {
	b.quitOnce.Do(func() {
		b.captureWindowBounds()
		b.shuttingDown.Store(true)
		if b.trayWindow != nil {
			b.trayWindow.Hide()
		}
		if b.window != nil {
			b.window.Hide()
		}
		b.shutdownResources()
		// Watchdog: if Wails/WebView2 fails to unwind the main loop within 5s,
		// force exit cleanly so no background ghost process remains.
		go func() {
			time.Sleep(5 * time.Second)
			log.Printf("quit watchdog: forcing process exit")
			os.Exit(0)
		}()
		if app := application.Get(); app != nil {
			app.Quit()
		}
	})
}

func (b *Bridge) syncCurrent() (map[string]string, error) {
	if !b.archiveMu.TryLock() {
		return nil, takapp.ErrOperationRunning
	}
	defer b.archiveMu.Unlock()
	slug, err := b.facade.SyncCurrentChat()
	if err != nil {
		b.QueueNotice("同步失败：" + err.Error())
		return nil, err
	}
	b.showWindow()
	return map[string]string{"slug": slug}, nil
}

func archiveMutation(method string) bool {
	switch method {
	case "startImportJSON", "startImportOfficial", "startImportOfficialBatch", "startExportChat", "startRefreshWeb", "startRefreshAllWeb",
		"startSyncAllMissing", "startMergeLibrary", "startOneClick", "importJSON", "importOfficial", "deleteChat",
		"refreshWeb", "refreshAllWeb", "exportChat", "mergeLibrary", "setSettings", "onlineExport",
		"startOnlineUpdateBatch", "resumeOnlineUpdateBatch", "retryOnlineUpdateBatch", "startLogin", "logoutTdl", "rcloneUnmount", "editChatOrganization", "skipMediaItems", "restoreSkippedMedia":
		return true
	}
	return false
}

func needsOpenLibrary(method string) bool {
	switch method {
	case "startImportJSON", "startImportOfficial", "startImportOfficialBatch", "startExportChat", "startRefreshWeb", "startRefreshAllWeb",
		"startSyncAllMissing", "startMergeLibrary", "startOneClick", "importJSON", "importOfficial", "deleteChat",
		"refreshWeb", "refreshAllWeb", "exportChat", "mergeLibrary", "onlineExport", "onlineExportPreview",
		"startOnlineUpdateBatch", "resumeOnlineUpdateBatch", "retryOnlineUpdateBatch", "previewBackfill", "previewSyncAll", "checkLibraryMetadata", "pendingMediaList", "skipMediaItems", "restoreSkippedMedia", "chatMedia", "homeStorage", "refreshHomeStorage", "refreshLibraryMediaSummaries", "openLibrary", "revealChat", "verifyChat", "editChatOrganization":
		return true
	}
	return false
}

func (b *Bridge) serveChatAvatar(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	query := r.URL.Query()
	root, remote, ok := b.facade.MediaLibrary(query.Get("k"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	if remote {
		select {
		case b.remoteMediaSlots <- struct{}{}:
			defer func() { <-b.remoteMediaSlots }()
		case <-r.Context().Done():
			return
		}
	}
	path, err := b.facade.ChatAvatarFile(root, query.Get("slug"), query.Get("f"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	serveMediaFile(w, r, path, filepath.Base(path), true)
}

func (b *Bridge) serveMedia(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	query := r.URL.Query()
	root, remote, ok := b.facade.MediaLibrary(query.Get("k"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	ctx := r.Context()
	slug, name, version := query.Get("slug"), query.Get("f"), query.Get("v")
	preview := query.Get("preview") == "1"
	var cachePath string
	var size, modTime int64
	if remote && preview && version != "" {
		if n, mtime, ok := b.facade.CachedMediaThumbnail(root, slug, name, version); ok && n > 0 && n <= 8<<20 {
			cachePath = remoteThumbnailPath(b.facade.ConfigDir(), root, slug, name, n, mtime)
			size, modTime = n, mtime
			if cached, err := os.Stat(cachePath); err == nil && cached.Size() == size {
				serveMediaFile(w, r, cachePath, name, true)
				return
			}
		}
	}
	if remote {
		select {
		case b.remoteMediaSlots <- struct{}{}:
			defer func() { <-b.remoteMediaSlots }()
		case <-ctx.Done():
			return
		}
	}
	path, err := b.facade.PlayableMediaPath(ctx, root, slug, name, !remote && !preview && query.Get("prefetch") != "1")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if cachePath != "" {
		if cached := b.cacheRemoteThumbnail(ctx, path, cachePath, size, modTime); cached != "" {
			path = cached
		}
	}
	serveMediaFile(w, r, path, name, version != "")
}

func serveMediaFile(w http.ResponseWriter, r *http.Request, path, name string, versioned bool) {
	if r.Context().Err() != nil {
		return
	}
	f, err := os.Open(path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	if versioned {
		w.Header().Set("Cache-Control", "private, max-age=604800, immutable")
	}
	http.ServeContent(w, r, name, st.ModTime(), mediaReader{r.Context(), f})
}

type mediaReader struct {
	ctx context.Context
	io.ReadSeeker
}

func (r mediaReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.ReadSeeker.Read(p)
}
