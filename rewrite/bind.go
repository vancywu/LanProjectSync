package main

import core "lanprojectsync/internal/app"

// App 是 Wails 绑定用的外壳，真正的实现位于 internal/app。
//
// 之所以还留这一层：Wails 按结构体所在的包生成绑定路径（wailsjs/go/main/App.js），
// 前端 31 处调用都写死了 window.go.main.App.*。把实现搬进 internal/app 的同时
// 保留 main.App 这层嵌入，绑定名与前端代码都不用动；Go 的方法提升让
// reflect.Value.MethodByName 依然能找到全部导出方法。
type App struct {
	*core.App
}
