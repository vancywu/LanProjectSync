//go:build windows

package main

import (
	"path/filepath"

	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/windows"

	"lanprojectsync/internal/app"
)

func platformAppOptions(core *app.App, bound *App) *options.App {
	return &options.App{
		Title:     "GeneralStore",
		Frameless: true,
		Width:     1440,
		Height:    900,
		MinWidth:  1040,
		MinHeight: 700,
		AssetServer: &assetserver.Options{
			Assets:  core.FrontendAssets(),
			Handler: core.PapilotAssets(),
		},
		Windows: &windows.Options{
			Theme:               windows.Light,
			DisableWindowIcon:   true,
			WebviewUserDataPath: filepath.Join(core.DataDir(), "webview"),
		},
		BackgroundColour: &options.RGBA{R: 243, G: 246, B: 250, A: 255},
		OnStartup:        core.Startup,
		OnShutdown:       core.Shutdown,
		OnBeforeClose:    core.BeforeClose,
		Bind:             []interface{}{bound},
	}
}
