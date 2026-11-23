package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

// TestBindingSurfaceMatchesFrontend keeps the methods used by the frontend
// bridge aligned with the methods exposed by the Wails application.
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

	var source strings.Builder
	err := filepath.WalkDir(filepath.Join("frontend", "src"), func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || (!strings.HasSuffix(path, ".ts") && !strings.HasSuffix(path, ".tsx")) {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		source.Write(raw)
		return nil
	})
	if err != nil {
		t.Fatalf("读取前端源码失败：%v", err)
	}
	calls := regexp.MustCompile(`window\.go\.main\.App\.(\w+)\(`).FindAllStringSubmatch(source.String(), -1)
	methods := make(map[string]struct{}, len(calls))
	for _, call := range calls {
		methods[call[1]] = struct{}{}
	}
	if len(methods) < 20 {
		t.Fatalf("前端源码里只找到 %d 个 Wails 方法调用，像是解析失败", len(methods))
	}
	for name := range methods {
		if _, ok := typ.MethodByName(name); !ok {
			t.Errorf("前端调用了 %s，但 *main.App 上找不到该方法", name)
		}
	}
}
