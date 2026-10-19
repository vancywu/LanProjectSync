package main

import (
	"context"
	"net"
	"path/filepath"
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
	a, e := NewApp(Args{Data: filepath.Join(t.TempDir(), "data"), Port: freePort(t), NoDiscovery: true})
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { a.shutdown(context.Background()) })
	return a
}
