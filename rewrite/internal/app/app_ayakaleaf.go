package app

import (
	"errors"
	"strings"

	wr "github.com/wailsapp/wails/v2/pkg/runtime"
)

func (a *App) actionAyakaleafRefresh(Command) error {
	go func() { _ = a.ayakaleaf.Refresh(a.task) }()
	return nil
}

func (a *App) actionAyakaleafBackgroundCheck(cmd Command) error {
	return a.ayakaleaf.SetBackgroundCheck(a.task, cmd.AyakaleafBackgroundCheckEnabled)
}

func (a *App) actionAyakaleafInstall(Command) error {
	return a.ayakaleaf.Install(a.task)
}

func (a *App) actionAyakaleafStart(Command) error {
	return a.ayakaleaf.StartService(a.task)
}

func (a *App) actionAyakaleafStop(Command) error {
	return a.ayakaleaf.StopService(a.task)
}

func (a *App) actionAyakaleafOpen(Command) error {
	state := a.ayakaleaf.View()
	if !state.Installed {
		return errors.New("尚未安装 Ayakaleaf Pro")
	}
	if !state.Running {
		return errors.New("Ayakaleaf Pro 当前没有运行，请先启动服务")
	}
	if a.ctx == nil {
		return errors.New("当前运行模式不能打开桌面浏览器")
	}
	wr.BrowserOpenURL(a.ctx, strings.TrimSpace(state.URL))
	return nil
}

func (a *App) actionAyakaleafCheckUpdates(Command) error {
	return a.ayakaleaf.CheckUpdates(a.task)
}

func (a *App) actionAyakaleafUpdate(Command) error {
	return a.ayakaleaf.Update(a.task)
}

func (a *App) actionAyakaleafLANAccess(cmd Command) error {
	return a.ayakaleaf.SetLAN(a.task, cmd.LANEnabled)
}

func (a *App) actionAyakaleafBackup(Command) error {
	return a.ayakaleaf.CreateBackup(a.task)
}

func (a *App) actionAyakaleafRestore(cmd Command) error {
	return a.ayakaleaf.Restore(a.task, cmd.ID)
}

func (a *App) actionAyakaleafLogs(Command) error {
	return a.ayakaleaf.LoadLogs(a.task)
}

func (a *App) actionAyakaleafCleanCache(Command) error {
	return a.ayakaleaf.CleanCache(a.task)
}

func (a *App) actionAyakaleafInstallDocker(Command) error {
	return a.ayakaleaf.InstallDocker(a.task)
}

func (a *App) actionAyakaleafUninstallDocker(Command) error {
	return a.ayakaleaf.UninstallDocker(a.task)
}

func (a *App) actionAyakaleafUninstallWSL(Command) error {
	return a.ayakaleaf.UninstallWSL(a.task)
}

func (a *App) actionAyakaleafUninstallComplete(Command) error {
	return a.ayakaleaf.UninstallComplete(a.task)
}

func (a *App) actionAyakaleafPullTexImages(Command) error {
	return a.ayakaleaf.PullCompileImages(a.task)
}

func (a *App) actionAyakaleafClearDependencies(Command) error {
	return a.ayakaleaf.ClearDependencies(a.task)
}

func (a *App) actionAyakaleafClearImages(Command) error {
	return a.ayakaleaf.ClearImages(a.task)
}
