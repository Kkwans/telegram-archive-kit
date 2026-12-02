//go:build windows

package platform

import (
	"runtime"
	"syscall"
)

var (
	kernel32Bg           = syscall.NewLazyDLL("kernel32.dll")
	procGetCurrentThread = kernel32Bg.NewProc("GetCurrentThread")
	procSetThreadPrio    = kernel32Bg.NewProc("SetThreadPriority")
)

const (
	threadModeBackgroundBegin = 0x00010000
	threadModeBackgroundEnd   = 0x00020000
)

// Background lowers CPU and I/O priority for the calling OS thread only,
// leaving UI, WebView2, RPC and shutdown threads at normal priority.
func Background() func() {
	runtime.LockOSThread()
	h, _, _ := procGetCurrentThread.Call()
	if h == 0 {
		runtime.UnlockOSThread()
		return func() {}
	}
	r, _, _ := procSetThreadPrio.Call(h, threadModeBackgroundBegin)
	if r == 0 {
		runtime.UnlockOSThread()
		return func() {}
	}
	return func() {
		_, _, _ = procSetThreadPrio.Call(h, threadModeBackgroundEnd)
		runtime.UnlockOSThread()
	}
}
