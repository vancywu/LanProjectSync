package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"

	"lanprojectsync/internal/updater"
)

// idYes 是 Windows MessageBox MB_YESNO 对话框“是”按钮的返回值。
const idYes int32 = 6

// showMessageBox 显示原生弹窗并返回按钮值。
func showMessageBox(message, title string, flags uint32) int32 {
	m, _ := windows.UTF16PtrFromString(message)
	t, _ := windows.UTF16PtrFromString(title)
	r, _ := windows.MessageBox(0, m, t, flags)
	return r
}

// consumeUpdateResult 读取更新助手留下的结果文件并弹窗提示，然后删除该文件。
func (a *App) consumeUpdateResult() {
	path := filepath.Join(a.data, "update-result.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	defer os.Remove(path)
	var r struct {
		Status  string `json:"status"`
		Message string `json:"message"`
	}
	_ = json.Unmarshal(raw, &r)
	switch r.Status {
	case "success":
		msg := "更新成功，已升级到最新版本"
		if r.Message != "" {
			msg = strings.TrimRight(r.Message, "。")
		}
		showMessageBox(msg, "杂货铺", windows.MB_OK|windows.MB_ICONINFORMATION)
	default:
		msg := "更新未完成，已恢复旧版本"
		if r.Message != "" {
			msg += "\n原因：" + r.Message
		}
		showMessageBox(msg, "杂货铺", windows.MB_OK|windows.MB_ICONERROR)
	}
}

// promptUpdateInstall 在自动检查发现新版本时弹窗询问是否立即更新。
func (a *App) promptUpdateInstall(view updater.View) {
	msg := fmt.Sprintf("发现新版本 %s，是否立即下载并安装？", view.LatestVersion)
	if r := showMessageBox(msg, "杂货铺", windows.MB_YESNO|windows.MB_ICONINFORMATION); r != idYes {
		return
	}
	v := a.updates.View()
	if !v.Downloaded {
		if err := a.updates.Download(a.task); err != nil {
			showMessageBox("下载更新失败："+err.Error(), "杂货铺", windows.MB_OK|windows.MB_ICONERROR)
			return
		}
	}
	if err := a.actionInstallUpdate(Command{}); err != nil {
		showMessageBox("安装更新失败："+err.Error(), "杂货铺", windows.MB_OK|windows.MB_ICONERROR)
	}
}
