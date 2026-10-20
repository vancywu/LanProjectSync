//go:build windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	shell32DLL        = windows.NewLazySystemDLL("shell32.dll")
	user32DLL         = windows.NewLazySystemDLL("user32.dll")
	procShellExecuteW = shell32DLL.NewProc("ShellExecuteW")
	procMessageBoxW   = user32DLL.NewProc("MessageBoxW")
)

const (
	mbYesNo        = 0x00000004
	mbOK           = 0x00000000
	mbIconQuestion = 0x00000020
	idYes          = 6
	swShowNormal   = 1
)

// maybeElevate asks for administrator rights once at startup. The app must
// remain usable without elevation, so declining is not fatal: snapshot controls
// stay disabled while normal sync continues.
func maybeElevate() {
	if windows.GetCurrentProcessToken().IsElevated() {
		return
	}
	if os.Getenv("LPS_NO_ELEVATE") == "1" {
		return
	}
	text := "LanProjectSync 可以以管理员身份启动，以启用一致性快照。\n\n" +
		"是否现在通过 Windows UAC 以管理员身份重新启动？\n" +
		"选择“否”将继续以普通权限运行，快照功能不可用。"
	if messageBox(text, "LanProjectSync", mbYesNo|mbIconQuestion) != idYes {
		return
	}
	exe, err := os.Executable()
	if err != nil {
		return
	}
	exe, err = filepath.Abs(exe)
	if err != nil {
		return
	}
	params := make([]string, 0, len(os.Args)-1)
	for _, arg := range os.Args[1:] {
		params = append(params, syscall.EscapeArg(arg))
	}
	verb, _ := windows.UTF16PtrFromString("runas")
	file, _ := windows.UTF16PtrFromString(exe)
	paramPtr, _ := windows.UTF16PtrFromString(strings.Join(params, " "))
	dir, _ := os.Getwd()
	dirPtr, _ := windows.UTF16PtrFromString(dir)
	result, _, _ := procShellExecuteW.Call(
		0,
		uintptr(unsafe.Pointer(verb)),
		uintptr(unsafe.Pointer(file)),
		uintptr(unsafe.Pointer(paramPtr)),
		uintptr(unsafe.Pointer(dirPtr)),
		swShowNormal,
	)
	if result <= 32 {
		messageBox("未能以管理员身份启动（UAC 被取消或系统拒绝）。\r\n\r\n将继续以普通权限运行，快照功能不可用。", "LanProjectSync", mbOK)
		return
	}
	os.Exit(0)
}

func messageBox(text, title string, flags uint32) int32 {
	textPtr, _ := windows.UTF16PtrFromString(text)
	titlePtr, _ := windows.UTF16PtrFromString(title)
	result, _, _ := procMessageBoxW.Call(
		0,
		uintptr(unsafe.Pointer(textPtr)),
		uintptr(unsafe.Pointer(titlePtr)),
		uintptr(flags),
	)
	return int32(result)
}
