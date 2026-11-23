package app

import (
	"context"
	"fmt"
	"net"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func freePort(t *testing.T) int {
	t.Helper()
	l, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}
func newTestApp(t *testing.T) *App {
	t.Helper()
	a, e := NewApp(Args{Data: filepath.Join(t.TempDir(), "data"), Port: freePort(t), NoDiscovery: true}, Build{}, nil)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { a.shutdown(context.Background()) })
	return a
}

func testAddress(a *App) string { return fmt.Sprintf("127.0.0.1:%d", a.service.Port()) }

func TestPathLessKeepsSubtreesTogether(t *testing.T) {
	paths := []string{"b", "a2", "a-b", "a/b/c", "a", "a/b"}
	sort.Slice(paths, func(i, j int) bool { return pathLess(paths[i], paths[j]) })
	want := "a,a/b,a/b/c,a-b,a2,b"
	if got := strings.Join(paths, ","); got != want {
		t.Fatalf("order = %s, want %s", got, want)
	}
}
