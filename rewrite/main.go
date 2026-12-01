package main

import (
	"context"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/windows"

	"lanprojectsync/internal/app"
	"lanprojectsync/internal/updater"
)

// 版本与发布序号的空默认值：正常构建由 build.ps1 用 -ldflags 注入，
// 未注入的构建（wails dev、直接 go build）由 app_version.go 从 VERSION 文件回退。
// 保持空字符串是刻意的：这样才能区分“已注入”和“需要回退”。
//
// 它们必须留在 main 包：-ldflags -X 只能改写主包变量，换了包注入就会静默失效。
var appVersion = ""
var releaseSequence = ""
var updatePublicKey = ""

func runtimeAssets() (fs.FS, error) {
	candidates := make([]string, 0, 4)
	if executable, err := os.Executable(); err == nil {
		if resolved, resolveErr := filepath.EvalSymlinks(executable); resolveErr == nil {
			executable = resolved
		}
		candidates = append(candidates, filepath.Dir(executable))
	}
	if working, err := os.Getwd(); err == nil {
		candidates = append(candidates, working, filepath.Join(working, "rewrite"))
	}
	seen := make(map[string]struct{}, len(candidates))
	for _, root := range candidates {
		root, err := filepath.Abs(root)
		if err != nil {
			continue
		}
		key := filepath.Clean(root)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		index := filepath.Join(root, "frontend", "dist", "index.html")
		info, err := os.Lstat(index)
		if err == nil && info.Mode().IsRegular() && info.Mode()&os.ModeSymlink == 0 {
			return os.DirFS(root), nil
		}
	}
	return nil, fmt.Errorf("未找到前端文件，请重新安装 GeneralStore")
}

func main() {
	if bindingsOnly() {
		return
	}
	if e := requireVersion(); e != nil {
		fmt.Fprintln(os.Stderr, "版本信息无效：", e)
		os.Exit(1)
	}
	args := app.Args{}
	flag.StringVar(&args.Data, "data", "", "独立数据目录")
	flag.IntVar(&args.Port, "port", 0, "传输端口")
	flag.BoolVar(&args.NoDiscovery, "no-discovery", false, "停用广播发现")
	flag.StringVar(&args.SelfTest, "self-test", "", "隔离自检报告")
	flag.BoolVar(&args.Smoke, "ui-test", false, "隔离界面测试")
	flag.StringVar(&args.UpdateHealthFile, "update-health-file", "", "更新启动确认标记")
	flag.StringVar(&args.ApplyUpdateHelper, "apply-update-helper", "", "运行更新替换助手")
	flag.Parse()
	if args.ApplyUpdateHelper != "" {
		if e := updater.RunInstallHelper(args.ApplyUpdateHelper, updatePublicKey); e != nil {
			fmt.Fprintln(os.Stderr, e)
			os.Exit(1)
		}
		return
	}
	assets, e := runtimeAssets()
	if e != nil {
		fmt.Fprintln(os.Stderr, e)
		app.StartupMessage(e)
		os.Exit(1)
	}
	if args.SelfTest != "" {
		if e := app.SelfTest(args.SelfTest, assets); e != nil {
			os.Exit(1)
		}
		return
	}

	core, e := app.NewApp(args, app.Build{
		Version:   appVersion,
		Sequence:  releaseSequence,
		PublicKey: updatePublicKey,
	}, assets)
	if e != nil {
		fmt.Fprintln(os.Stderr, e)
		app.StartupMessage(e)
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
	// 绑定的是 main.App 这层薄壳：Wails 按结构体所在包生成绑定路径，
	// 前端 wailsjs/go/main/App.js 里的 window.go.main.App.* 因此保持不变。
	bound := &App{App: core}
	e = wails.Run(&options.App{Title: "GeneralStore", Frameless: true, Width: 1440, Height: 900, MinWidth: 1040, MinHeight: 700, AssetServer: &assetserver.Options{Assets: core.FrontendAssets(), Handler: core.PapilotAssets()}, Windows: &windows.Options{Theme: windows.Light, DisableWindowIcon: true, WebviewUserDataPath: filepath.Join(core.DataDir(), "webview")}, BackgroundColour: &options.RGBA{R: 243, G: 246, B: 250, A: 255}, OnStartup: core.Startup, OnShutdown: core.Shutdown, OnBeforeClose: core.BeforeClose, Bind: []interface{}{bound}})
	if e != nil {
		core.Shutdown(context.Background())
	}
}
