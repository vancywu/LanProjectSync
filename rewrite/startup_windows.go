package main

import "golang.org/x/sys/windows"

func startupMessage() {
	message, _ := windows.UTF16PtrFromString("无法启动\n请关闭正在运行的软件，或检查端口和设置")
	title, _ := windows.UTF16PtrFromString("邻同步")
	windows.MessageBox(0, message, title, windows.MB_OK|windows.MB_ICONERROR)
}
