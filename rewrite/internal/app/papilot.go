package app

import "lanprojectsync/internal/papilot"

func (a *App) PapilotStatus() papilot.Status {
	return a.papilot.Status()
}

func (a *App) PapilotInstall() error {
	return a.papilot.Install()
}

func (a *App) PapilotStart() error {
	return a.papilot.Start()
}

func (a *App) PapilotStop() error {
	return a.papilot.Stop()
}

func (a *App) PapilotCheckUpdate() error {
	return a.papilot.CheckUpdate()
}

func (a *App) PapilotUpdate() error {
	return a.papilot.Update()
}

func (a *App) PapilotReinstall() error {
	return a.papilot.Reinstall()
}

func (a *App) PapilotUninstall(purgeData bool) error {
	return a.papilot.Uninstall(purgeData)
}
