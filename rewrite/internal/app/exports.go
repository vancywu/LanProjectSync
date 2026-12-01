package app

import (
	"context"
	"io/fs"
	"net/http"
)

// 这一组方法只给 main 包用：主函数要把生命周期回调接到 Wails 上，并读取
// 少量启动参数。App 的其余状态仍然不对外暴露。
func (a *App) Startup(ctx context.Context)          { a.startup(ctx) }
func (a *App) Shutdown(ctx context.Context)         { a.shutdown(ctx) }
func (a *App) BeforeClose(ctx context.Context) bool { return a.beforeClose(ctx) }
func (a *App) FrontendAssets() fs.FS                { return a.frontendAssets }
func (a *App) PapilotAssets() http.Handler          { return a.papilot.PanelAssets() }
func (a *App) DataDir() string                      { return a.data }

// DeviceID 用于 WebView 用户数据目录，必须稳定且每台设备不同。
func (a *App) DeviceID() string { return a.cfg.ID }
