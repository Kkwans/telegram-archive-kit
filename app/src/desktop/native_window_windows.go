package main

import (
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/application"
	"golang.org/x/sys/windows"
)

var (
	dwmapi                  = windows.NewLazySystemDLL("dwmapi.dll")
	dwmSetWindowAttribute   = dwmapi.NewProc("DwmSetWindowAttribute")
	getWindowLong           = windows.NewLazySystemDLL("user32.dll").NewProc("GetWindowLongW")
	setWindowLong           = windows.NewLazySystemDLL("user32.dll").NewProc("SetWindowLongW")
	getForegroundWindow     = windows.NewLazySystemDLL("user32.dll").NewProc("GetForegroundWindow")
	procSetForegroundWindow = user32.NewProc("SetForegroundWindow")
	procGetCursorPos        = user32.NewProc("GetCursorPos")
	procMonitorFromPoint    = user32.NewProc("MonitorFromPoint")
	procGetMonitorInfoW     = user32.NewProc("GetMonitorInfoW")
)

// prepareTrayPopupWindow strips WS_CAPTION / WS_SYSMENU / sizing borders so
// Windows never draws a native close ("×") button in the top-right corner of
// the frameless tray popup, while enabling Win11 DWM rounded corners.
func prepareTrayPopupWindow(w *application.WebviewWindow) {
	if w == nil {
		return
	}
	hwnd := uintptr(w.NativeWindow())
	if hwnd == 0 {
		return
	}
	const (
		wsCaption     = 0x00C00000
		wsSysMenu     = 0x00080000
		wsThickFrame  = 0x00040000
		wsMinimizeBox = 0x00020000
		wsMaximizeBox = 0x00010000
		wsPopup       = 0x80000000
		swpFrameChg   = 0x0020
	)
	gwlStyle := ^uintptr(15) // GWL_STYLE = -16
	style, _, _ := getWindowLong.Call(hwnd, gwlStyle)
	clean := (style &^ (wsCaption | wsSysMenu | wsThickFrame | wsMinimizeBox | wsMaximizeBox)) | wsPopup
	if clean != style {
		setWindowLong.Call(hwnd, gwlStyle, clean)
		procSetWindowPos.Call(hwnd, 0, 0, 0, 0, 0, swpNoActivate|swpNoMove|swpNoSize|swpFrameChg)
	}
	// DWMWA_WINDOW_CORNER_PREFERENCE = 33, DWMWCP_ROUND = 2
	round := int32(2)
	dwmSetWindowAttribute.Call(hwnd, 33, uintptr(unsafe.Pointer(&round)), unsafe.Sizeof(round))
}

func focusTrayPopupWindow(w *application.WebviewWindow) {
	if w == nil {
		return
	}
	hwnd := uintptr(w.NativeWindow())
	if hwnd != 0 {
		procSetForegroundWindow.Call(hwnd)
	}
}

type winPoint struct {
	X int32
	Y int32
}

type winMonitorInfo struct {
	CbSize    uint32
	RcMonitor winRect
	RcWork    winRect
	DwFlags   uint32
}

// positionWindowNearCursor places a frameless popup window directly above (or
// near) the current mouse cursor while clamping it cleanly inside the monitor's
// work area (excluding the taskbar).
func positionWindowNearCursor(w *application.WebviewWindow, widthDip, heightDip int) bool {
	if w == nil {
		return false
	}
	hwnd := uintptr(w.NativeWindow())
	if hwnd == 0 {
		return false
	}
	var pt winPoint
	r, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	if r == 0 {
		return false
	}
	dpi, _, _ := procGetDpiForWindow.Call(hwnd)
	if dpi == 0 {
		dpi = 96
	}
	wPx := int32((widthDip*int(dpi) + 48) / 96)
	hPx := int32((heightDip*int(dpi) + 48) / 96)
	margin := int32((8*int(dpi) + 48) / 96)

	// Pack POINT into a single 64-bit value (x in low 32 bits, y in high 32 bits) for x64 MonitorFromPoint.
	packedPt := uintptr(uint32(pt.X)) | (uintptr(uint32(pt.Y)) << 32)
	const monitorDefaultToNearest = 2
	hMon, _, _ := procMonitorFromPoint.Call(packedPt, monitorDefaultToNearest)
	var work winRect
	hasWork := false
	if hMon != 0 {
		mi := winMonitorInfo{CbSize: uint32(unsafe.Sizeof(winMonitorInfo{}))}
		if ok, _, _ := procGetMonitorInfoW.Call(hMon, uintptr(unsafe.Pointer(&mi))); ok != 0 {
			work = mi.RcWork
			hasWork = true
		}
	}

	x := pt.X - wPx/2
	y := pt.Y - hPx - margin
	if hasWork {
		if y < work.Top+margin {
			y = pt.Y + margin
		}
		if x+wPx > work.Right-margin {
			x = work.Right - margin - wPx
		}
		if x < work.Left+margin {
			x = work.Left + margin
		}
		if y+hPx > work.Bottom-margin {
			y = work.Bottom - margin - hPx
		}
		if y < work.Top+margin {
			y = work.Top + margin
		}
	}
	procSetWindowPos.Call(hwnd, hwndTopmost, uintptr(x), uintptr(y), uintptr(wPx), uintptr(hPx), swpNoActivate)
	return true
}

func windowIsTopmost(hwnd uintptr) bool {
	const wsExTopmost = 0x00000008
	style, _, _ := getWindowLong.Call(hwnd, ^uintptr(19)) // GWL_EXSTYLE = -20
	return style&wsExTopmost != 0
}

func raiseActiveFullscreen(hwnd uintptr) {
	if foreground, _, _ := getForegroundWindow.Call(); foreground != hwnd || hwnd == 0 {
		return
	}
	markFullscreen(hwnd, true)
	procSetWindowPos.Call(hwnd, hwndTopmost, 0, 0, 0, 0, swpNoActivate|swpNoMove|swpNoSize)
}

// applyDarkWindowFrame switches the native frame to dark mode so the Mica
// backdrop uses its dark base colour. During a window resize the WebView2
// surface lags a frame or two behind the native window; without this the
// exposed strip shows the light Mica base (#F2F2F2) as a white flash.
func applyDarkWindowFrame(hwnd unsafe.Pointer) (int32, int32) {
	if hwnd == nil {
		return -1, -1
	}
	on := int32(1)
	// 20 is DWMWA_USE_IMMERSIVE_DARK_MODE on Windows 10 2004+ and 11;
	// 19 is the same attribute on builds 17763-19041.
	r1, _, _ := dwmSetWindowAttribute.Call(uintptr(hwnd), 20, uintptr(unsafe.Pointer(&on)), unsafe.Sizeof(on))
	r2, _, _ := dwmSetWindowAttribute.Call(uintptr(hwnd), 19, uintptr(unsafe.Pointer(&on)), unsafe.Sizeof(on))
	return int32(r1), int32(r2)
}
