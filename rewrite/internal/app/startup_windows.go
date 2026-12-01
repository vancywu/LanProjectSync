package app

import "golang.org/x/sys/windows"

func StartupMessage(err error) {
	message, _ := windows.UTF16PtrFromString("无法启动\n\n" + err.Error())
	title, _ := windows.UTF16PtrFromString("杂货铺")
	windows.MessageBox(0, message, title, windows.MB_OK|windows.MB_ICONERROR)
}
