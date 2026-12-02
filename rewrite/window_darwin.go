//go:build darwin

package main

import (
	"github.com/wailsapp/wails/v2/pkg/menu"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/mac"

	"lanprojectsync/internal/app"
)

func platformAppOptions(core *app.App, bound *App) *options.App {
	appMenu := menu.NewMenu()
	appMenu.Append(menu.AppMenu())
	appMenu.Append(menu.EditMenu())
	appMenu.Append(menu.WindowMenu())

	aboutMsg := "GeneralStore · LAN Project Sync"
	if appVersion != "" {
		aboutMsg = "GeneralStore " + appVersion + " · LAN Project Sync"
	}

	return &options.App{
		Title:     "GeneralStore",
		Frameless: false,
		Width:     1440,
		Height:    900,
		MinWidth:  1040,
		MinHeight: 700,
		Menu:      appMenu,
		AssetServer: &assetserver.Options{
			Assets:  core.FrontendAssets(),
			Handler: core.PapilotAssets(),
		},
		Mac: &mac.Options{
			TitleBar: mac.TitleBarDefault(),
			About: &mac.AboutInfo{
				Title:   "GeneralStore",
				Message: aboutMsg,
			},
		},
		BackgroundColour: &options.RGBA{R: 243, G: 246, B: 250, A: 255},
		OnStartup:        core.Startup,
		OnShutdown:       core.Shutdown,
		OnBeforeClose:    core.BeforeClose,
		Bind:             []interface{}{bound},
	}
}
