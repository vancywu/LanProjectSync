//go:build windows

package main

import "golang.org/x/sys/windows"

// init enables Per-Monitor V2 DPI awareness before Wails creates the main window
// or WebView2 host, preventing Windows from bitmap-stretching the UI on scaled displays.
func init() {
	user32 := windows.NewLazySystemDLL("user32.dll")
	if proc := user32.NewProc("SetProcessDpiAwarenessContext"); proc.Find() == nil {
		// DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 = (DPI_AWARENESS_CONTEXT)-4
		const perMonitorAwareV2 = ^uintptr(3)
		if r1, _, _ := proc.Call(perMonitorAwareV2); r1 != 0 {
			return
		}
	}

	shcore := windows.NewLazySystemDLL("shcore.dll")
	if proc := shcore.NewProc("SetProcessDpiAwareness"); proc.Find() == nil {
		// PROCESS_PER_MONITOR_DPI_AWARE = 2
		if r1, _, _ := proc.Call(2); r1 == 0 {
			return
		}
	}

	if proc := user32.NewProc("SetProcessDPIAware"); proc.Find() == nil {
		_, _, _ = proc.Call()
	}
}
