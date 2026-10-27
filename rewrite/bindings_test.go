package main

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

// TestBindingSurfaceMatchesFrontend 把"前端能调到哪些方法"变成一条可执行的断言。
//
// Wails 生成绑定分两步：按结构体所在包算出命名空间（这里必须是 main），
// 再逐个绑定导出方法。实现搬到 internal/app 之后，main.App 只是嵌入了
// *app.App 的薄壳，方法靠 Go 的方法提升暴露出来——这个方法集如果少了谁，
// 前端调用会在运行时变成 undefined，而编译器不会报错。所以这里直接拿
// 生成好的 wailsjs/go/main/App.js 反查：
//
//  1. 绑定命名空间仍由 "main" 推导；
//  2. App.js 里导出的每个函数都能在 *main.App 上通过反射找到。
func TestBindingSurfaceMatchesFrontend(t *testing.T) {
	typ := reflect.TypeOf(&App{})
	if typ.Kind() != reflect.Ptr || typ.Elem().Kind() != reflect.Struct {
		t.Fatalf("绑定目标必须是指向结构体的指针，实际 %v", typ)
	}
	structName := typ.Elem().Name()
	if structName != "App" {
		t.Fatalf("结构体名必须保持 App，实际 %q", structName)
	}
	// 与 wails 的 internal/binding 相同的推导方式：去掉 ".App" 前缀即包名。
	pkgPath := strings.TrimSuffix(typ.Elem().String(), "."+structName)
	if pkgPath != "main" {
		t.Fatalf("绑定命名空间变成 %q，前端写死的 window.go.main.App.* 会全部失效", pkgPath)
	}

	raw, err := os.ReadFile(filepath.Join("frontend", "wailsjs", "go", "main", "App.js"))
	if err != nil {
		t.Fatalf("读取生成的绑定文件失败：%v", err)
	}
	exports := regexp.MustCompile(`export function (\w+)\(`).FindAllStringSubmatch(string(raw), -1)
	if len(exports) < 20 {
		t.Fatalf("绑定文件里只找到 %d 个导出函数，像是解析失败", len(exports))
	}
	for _, match := range exports {
		name := match[1]
		if _, ok := typ.MethodByName(name); !ok {
			t.Errorf("前端绑定导出了 %s，但 *main.App 上找不到该方法（前端调用会报 undefined）", name)
		}
	}
}
