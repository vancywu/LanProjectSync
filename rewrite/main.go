package main

import (
	"context"
	"embed"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/windows"

	"lanprojectsync/internal/campus"
	"lanprojectsync/internal/updater"
)

var appVersion = "0.10.6"
var releaseSequence = "24"
var frontendVersion = "0.10.6"
var frontendSequence = "24"
var updatePublicKey = ""

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	if bindingsOnly() {
		return
	}
	args := Args{}
	var networkScheduled, networkNow, networkPortal bool
	flag.BoolVar(&networkScheduled, "network-check", false, "运行每日网络认证")
	flag.BoolVar(&networkNow, "network-check-now", false, "立即检查网络并认证")
	flag.BoolVar(&networkPortal, "network-portal", false, "打开网络认证页")
	flag.StringVar(&args.Data, "data", "", "独立数据目录")
	flag.IntVar(&args.Port, "port", 0, "传输端口")
	flag.BoolVar(&args.NoDiscovery, "no-discovery", false, "停用广播发现")
	flag.StringVar(&args.SelfTest, "self-test", "", "隔离自检报告")
	flag.BoolVar(&args.Web, "web", false, "只启动浏览器服务")
	flag.BoolVar(&args.Serve, "serve", false, "只启动本机控制服务")
	flag.BoolVar(&args.Smoke, "ui-test", false, "隔离界面测试")
	flag.StringVar(&args.Ready, "ready", "", "测试就绪信息")
	flag.StringVar(&args.UpdateHealthFile, "update-health-file", "", "更新启动确认标记")
	flag.StringVar(&args.ApplyUpdateHelper, "apply-update-helper", "", "运行更新替换助手")
	flag.Parse()
	if networkScheduled || networkNow || networkPortal {
		mode := "scheduled"
		if networkNow {
			mode = "check"
		}
		if networkPortal {
			mode = "open"
		}
		if e := campus.Run(args.Data, mode); e != nil {
			fmt.Fprintln(os.Stderr, e)
			os.Exit(1)
		}
		return
	}
	if args.ApplyUpdateHelper != "" {
		if e := updater.RunInstallHelper(args.ApplyUpdateHelper); e != nil {
			fmt.Fprintln(os.Stderr, e)
			os.Exit(1)
		}
		return
	}
	if args.SelfTest != "" {
		if e := SelfTest(args.SelfTest); e != nil {
			os.Exit(1)
		}
		return
	}
	if !args.Serve && !args.Web && !args.Smoke {
		maybeElevate()
	}
	app, e := NewApp(args)
	if e != nil {
		fmt.Fprintln(os.Stderr, e)
		if !args.Serve {
			startupMessage()
		}
		os.Exit(1)
		return
	}
	if args.Smoke {
		closePeer, err := SmokeFixture(app)
		if err != nil {
			app.shutdown(context.Background())
			return
		}
		defer closePeer()
	}
	if args.Serve {
		if e = app.OpenBrowser(); e != nil {
			app.shutdown(context.Background())
			return
		}
		fmt.Println(app.control.URL)
		quit, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		select {
		case <-quit.Done():
		case <-app.task.Done():
		}
		app.shutdown(context.Background())
		return
	}
	e = wails.Run(&options.App{Title: "", Frameless: true, Width: 1440, Height: 900, MinWidth: 1040, MinHeight: 700, AssetServer: &assetserver.Options{Assets: app.frontendAssets}, Windows: &windows.Options{Theme: windows.Light, DisableWindowIcon: true, WebviewUserDataPath: filepath.Join(os.TempDir(), "LanProjectSync-WebView", app.cfg.ID)}, BackgroundColour: &options.RGBA{R: 244, G: 246, B: 249, A: 255}, StartHidden: args.Web, OnStartup: func(ctx context.Context) {
		app.startup(ctx)
		if args.Web {
			app.OpenBrowser()
		}
	}, OnShutdown: app.shutdown, OnBeforeClose: app.beforeClose, Bind: []interface{}{app}})
	if e != nil {
		app.shutdown(context.Background())
	}
}
