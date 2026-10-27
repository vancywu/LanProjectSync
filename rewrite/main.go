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

	"lanprojectsync/internal/app"
	"lanprojectsync/internal/campus"
	"lanprojectsync/internal/updater"
)

// 版本与发布序号的空默认值：正常构建由 build.ps1 用 -ldflags 注入，
// 未注入的构建（wails dev、直接 go build）由 app_version.go 从 VERSION 文件回退。
// 保持空字符串是刻意的：这样才能区分“已注入”和“需要回退”。
//
// 它们必须留在 main 包：-ldflags -X 只能改写主包变量，换了包注入就会静默失效。
var appVersion = ""
var releaseSequence = ""
var frontendVersion = ""
var frontendSequence = ""
var updatePublicKey = ""

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	if bindingsOnly() {
		return
	}
	if e := requireVersion(); e != nil {
		fmt.Fprintln(os.Stderr, "版本信息无效：", e)
		os.Exit(1)
	}
	args := app.Args{}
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
		if e := app.SelfTest(args.SelfTest, assets); e != nil {
			os.Exit(1)
		}
		return
	}
	if !args.Serve && !args.Web && !args.Smoke {
		app.MaybeElevate()
	}
	core, e := app.NewApp(args, app.Build{
		Version:          appVersion,
		Sequence:         releaseSequence,
		PublicKey:        updatePublicKey,
		FrontendVersion:  frontendVersion,
		FrontendSequence: frontendSequence,
	}, assets)
	if e != nil {
		fmt.Fprintln(os.Stderr, e)
		if !args.Serve {
			app.StartupMessage()
		}
		os.Exit(1)
		return
	}
	if args.Smoke {
		closePeer, err := app.SmokeFixture(core)
		if err != nil {
			core.Shutdown(context.Background())
			return
		}
		defer closePeer()
	}
	if args.Serve {
		if e = core.OpenBrowser(); e != nil {
			core.Shutdown(context.Background())
			return
		}
		fmt.Println(core.ControlURL())
		quit, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		select {
		case <-quit.Done():
		case <-core.TaskContext().Done():
		}
		core.Shutdown(context.Background())
		return
	}
	// 绑定的是 main.App 这层薄壳：Wails 按结构体所在包生成绑定路径，
	// 前端 wailsjs/go/main/App.js 里的 window.go.main.App.* 因此保持不变。
	bound := &App{App: core}
	e = wails.Run(&options.App{Title: "", Frameless: true, Width: 1440, Height: 900, MinWidth: 1040, MinHeight: 700, AssetServer: &assetserver.Options{Assets: core.FrontendAssets()}, Windows: &windows.Options{Theme: windows.Light, DisableWindowIcon: true, WebviewUserDataPath: filepath.Join(os.TempDir(), "LanProjectSync-WebView", core.DeviceID())}, BackgroundColour: &options.RGBA{R: 244, G: 246, B: 249, A: 255}, StartHidden: args.Web, OnStartup: func(ctx context.Context) {
		core.Startup(ctx)
		if args.Web {
			core.OpenBrowser()
		}
	}, OnShutdown: core.Shutdown, OnBeforeClose: core.BeforeClose, Bind: []interface{}{bound}})
	if e != nil {
		core.Shutdown(context.Background())
	}
}
