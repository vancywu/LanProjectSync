package engine

import (
	"net"
	"testing"
)

func TestTestBinaryBindsLoopback(t *testing.T) {
	if !testBinary() {
		t.Skip("只在 go test 下有意义")
	}
	cfg := &Config{ID: ID(), Name: "Loopback", Code: "loopback-test-pairing-code", Projects: map[string]Project{}}
	s, e := NewService(t.TempDir(), cfg, nil, 0, false, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	addr := s.Listener.Addr().(*net.TCPAddr)
	if !addr.IP.IsLoopback() {
		t.Fatalf("测试二进制应只绑回环，实际 %s", addr)
	}
}
