package main

import (
	"embed"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	static "telegramarchivekit/assets"
	"telegramarchivekit/desktop/webpublish"
	takapp "telegramarchivekit/internal/app"
	"telegramarchivekit/internal/model"
)

//go:embed all:frontend/dist
var embeddedAssets embed.FS

func main() {
	setupDesktopLog()
	defer func() {
		if r := recover(); r != nil {
			log.Printf("desktop panic: %v\n%s", r, debug.Stack())
		}
	}()
	// The desktop exe is a windowed app: CLI output is only useful for the
	// headless smoke test, which writes a file instead of stdout.
	if handleHeadlessCLI(os.Args[1:]) {
		return
	}

	assets, err := fs.Sub(embeddedAssets, "frontend/dist")
	if err != nil {
		log.Fatal(err)
	}
	facade, err := takapp.OpenFacade()
	if err != nil {
		log.Fatal(err)
	}
	facade.SetLoginLauncher(newConPTYLauncher())
	facade.SetTdlProcessStarter(startManagedTdlProcess)
	if _, expected := facade.CurrentLibrarySelection(); expected == "" {
		if err := facade.AcquireLibraryLock(); err != nil {
			log.Printf("library lock: %v", err)
		}
	}
	defer facade.ReleaseLibraryLock()
	bridge := NewBridge(facade)
	bridge.proxyService = NewProxyService(facade.ConfigDir(), func() string { return facade.GetSettings().Proxy })
	facade.SetProxyResolver(bridge.proxyService.ActiveProxyURL)
	nativeDL := newNativeDownloader(bridge.online)
	nativeDL.SetProxyResolver(bridge.proxyService.ActiveProxyURL)
	bridge.proxyService.SetOnRouteChange(nativeDL.NotifyProxySwitched)
	facade.SetNativeDownloader(nativeDL.Download)
	bridge.publication = webpublish.NewController(facade.ConfigDir(), facade.PublicationRoot)
	defer bridge.publication.Close()
	bridge.QueueArgs(os.Args[1:])

	windowsOpts := application.WindowsOptions{
		DisableQuitOnLastWindowClosed: true,
	}
	if os.Getenv("TAK_DEVTOOLS") == "1" {
		windowsOpts.AdditionalBrowserArgs = append(windowsOpts.AdditionalBrowserArgs, "--remote-debugging-port=9222")
	}

	instanceID := "com.kkwans.telegramarchivekit"
	if custom := strings.TrimSpace(os.Getenv("TAK_INSTANCE_ID")); custom != "" {
		instanceID = custom
	}
	appIcon, _ := static.UI.ReadFile("ui/favicon.ico")
	app := application.New(application.Options{
		Name:        "TelegramArchiveKit",
		Icon:        appIcon,
		Description: "Telegram Archive Kit 桌面客户端",
		Assets: application.AssetOptions{
			Handler:    application.BundledAssetFileServer(assets),
			Middleware: bridge.Middleware,
		},
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: instanceID,
			OnSecondInstanceLaunch: func(data application.SecondInstanceData) {
				if archiveStartupInTray(data.Args) {
					return
				}
				bridge.QueueArgs(data.Args)
				bridge.showWindow()
			},
		},
		Windows: windowsOpts,
	})

	bridge.adoptSSHMounts()
	bridge.remoteConnections = newRemoteConnections(bridge)
	bridge.syncPlans, bridge.syncPlansError = NewSyncPlanService(facade.ConfigDir(), SyncPlanHooks{
		CurrentLibraryID: facade.ActivePlanLibraryID,
		Bind:             bridge.bindSyncPlan,
		Check:            bridge.checkSyncPlan,
		Execute:          bridge.executeSyncPlan,
		PreviewTarget:    bridge.previewSyncPlanTarget,
		PeekPreview:      bridge.peekPlanPreview,
		ConsumePreview:   bridge.consumePlanPreview,
		DiscardPreview:   bridge.discardPlanPreview,
		CancelPreview:    bridge.cancelPlanPreview,
		Pause:            facade.PausePlanTask,
		TaskOutcome:      facade.UpdatePlanTaskOutcome,
		DiscardWork:      bridge.discardPlanStage,
		GetLaunchOnLogin: getArchiveLaunchOnLogin,
		SetLaunchOnLogin: setArchiveLaunchOnLogin,
	})
	bounds := loadWindowBounds(facade.ConfigDir())
	win := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:           "main",
		Title:          "TelegramArchiveKit",
		Width:          bounds.Width,
		Height:         bounds.Height,
		MinWidth:       minWindowWidth,
		MinHeight:      minWindowHeight,
		Hidden:         archiveStartupInTray(os.Args[1:]),
		Frameless:      true,
		EnableFileDrop: true,
		// Mica only works with a translucent background on Windows 11 22621+.
		// The frontend detects data-mica="off" and falls back to a solid surface.
		BackgroundType:   application.BackgroundTypeTranslucent,
		BackgroundColour: application.NewRGBA(247, 248, 251, 0),
		URL:              "/",
		Windows: application.WindowsWindow{
			BackdropType:           application.Mica,
			NonClientRegionSupport: true,
		},
	})
	bridge.Attach(win)
	if !archiveStartupInTray(os.Args[1:]) {
		win.Show()
		if bounds.Maximized {
			win.Maximise()
		}
	}

	win.OnWindowEvent(events.Common.WindowFilesDropped, func(e *application.WindowEvent) {
		files := e.Context().DroppedFiles()
		if len(files) > 0 {
			bridge.QueuePaths(files)
			bridge.showWindow()
		}
	})
	win.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if bridge.shuttingDown.Load() {
			return
		}
		e.Cancel()
		go bridge.closeWindow()
	})

	const (
		trayMenuWidth  = 228
		trayMenuHeight = 296
	)
	trayWin := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:             "tray-menu",
		Title:            "TAK 托盘菜单",
		Width:            trayMenuWidth,
		Height:           trayMenuHeight,
		Hidden:           true,
		Frameless:        true,
		AlwaysOnTop:      true,
		DisableResize:    true,
		BackgroundType:   application.BackgroundTypeTranslucent,
		BackgroundColour: application.NewRGBA(247, 248, 251, 0),
		URL:              "/?trayMenu=1",
		Windows: application.WindowsWindow{
			BackdropType:    application.Acrylic,
			HiddenOnTaskbar: true,
		},
	})
	bridge.AttachTrayWindow(trayWin)
	var trayOpenedAt atomic.Int64
	trayWin.OnWindowEvent(events.Common.WindowLostFocus, func(*application.WindowEvent) {
		// Ignore transient focus handoff from Shell_TrayWnd right after right-clicking the tray icon.
		if time.Now().UnixMilli()-trayOpenedAt.Load() < 380 {
			return
		}
		trayWin.Hide()
	})
	trayWin.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if bridge.shuttingDown.Load() {
			return
		}
		e.Cancel()
		trayWin.Hide()
	})

	tray := app.SystemTray.New()
	if len(appIcon) > 0 {
		tray.SetIcon(appIcon)
	}
	tray.SetTooltip("Telegram Archive Kit")
	tray.OnClick(func() {
		trayWin.Hide()
		bridge.showWindow()
	})
	tray.OnRightClick(func() {
		if trayWin.IsVisible() && time.Now().UnixMilli()-trayOpenedAt.Load() >= 380 {
			trayWin.Hide()
			return
		}
		prepareTrayPopupWindow(trayWin)
		if !positionWindowNearCursor(trayWin, trayMenuWidth, trayMenuHeight) {
			_ = tray.PositionWindow(trayWin, 6)
		}
		trayOpenedAt.Store(time.Now().UnixMilli())
		trayWin.ExecJS(`window.dispatchEvent(new Event('tak:tray-open'))`)
		trayWin.Show()
		focusTrayPopupWindow(trayWin)
		trayWin.Focus()
	})
	tray.Show()
	bridge.remoteConnections.start()
	bridge.proxyService.Start()
	bridge.startLogCleaner()
	if bridge.syncPlans != nil {
		bridge.syncPlans.Start()
	}
	defer bridge.shutdownResources()

	if err := app.Run(); err != nil {
		log.Print(err)
	}
}

// resilientLogWriter always writes to primary (desktop.log) first and ignores
// secondary (os.Stderr) write errors, because Windows -H windowsgui binaries
// have an invalid stderr handle that causes io.MultiWriter to drop every line.
type resilientLogWriter struct {
	primary   io.Writer
	secondary io.Writer
}

func (w resilientLogWriter) Write(p []byte) (int, error) {
	n, err := w.primary.Write(p)
	if w.secondary != nil {
		_, _ = w.secondary.Write(p)
	}
	return n, err
}

func setupDesktopLog() {
	base, err := os.UserCacheDir()
	if err != nil || base == "" {
		return
	}
	dir := filepath.Join(base, "TelegramArchiveKit")
	if os.MkdirAll(dir, 0755) != nil {
		return
	}
	f, err := os.OpenFile(filepath.Join(dir, "desktop.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		return
	}
	log.SetOutput(resilientLogWriter{primary: f, secondary: os.Stderr})
	log.SetFlags(log.LstdFlags | log.Lmicroseconds)
	log.Printf("desktop start: %s", filepath.Join(dir, "desktop.log"))
}

func handleHeadlessCLI(args []string) bool {
	if len(args) == 0 {
		return false
	}
	switch args[0] {
	case webpublish.WorkerArg, webpublish.WatchdogArg:
		if len(args) != 3 || !filepath.IsAbs(args[1]) {
			os.Exit(1)
		}
		run := webpublish.RunWorker
		if args[0] == webpublish.WatchdogArg {
			run = webpublish.RunWatchdog
		}
		if err := run(args[1], args[2]); err != nil {
			log.Printf("web publication worker: %v", err)
			os.Exit(1)
		}
		return true
	case restoreWebPublicationArg:
		dir := ""
		if len(args) == 2 {
			dir = args[1]
		} else {
			// Compatibility with the original startup entry.
			dir = strings.TrimSpace(os.Getenv("TAK_CONFIG_DIR"))
			if dir == "" {
				if base, err := os.UserConfigDir(); err == nil {
					dir = filepath.Join(base, "TelegramArchiveKit")
				}
			}
		}
		if !filepath.IsAbs(dir) {
			os.Exit(1)
		}
		restoreSSHMountForWebPublication(dir)
		if err := webpublish.ResumeAfterLogin(dir); err != nil {
			log.Printf("web publication login recovery: %v", err)
			os.Exit(1)
		}
		return true
	case sshMountsStartupArg:
		dir := ""
		if len(args) == 2 {
			dir = args[1]
		} else {
			dir = strings.TrimSpace(os.Getenv("TAK_CONFIG_DIR"))
			if dir == "" {
				if base, err := os.UserConfigDir(); err == nil {
					dir = filepath.Join(base, "TelegramArchiveKit")
				}
			}
		}
		if !filepath.IsAbs(dir) {
			os.Exit(1)
		}
		restoreSSHMountsOnLogin(dir)
		return true
	case "--version":
		// No console under -H windowsgui, so the exit code is the contract.
		for i, a := range args {
			if a == "--out" && i+1 < len(args) {
				_ = os.WriteFile(args[i+1], []byte(`{"version":"`+model.Version+`","platform":"`+runtime.GOOS+`"}`), 0644)
				break
			}
		}
		os.Exit(0)
	case "--selftest":
		for i, a := range args {
			if a == "--out" && i+1 < len(args) {
				_ = os.WriteFile(args[i+1], []byte(`{"ok":true,"version":"`+model.Version+`"}`), 0644)
			}
		}
		os.Exit(0)
	}
	return false
}
