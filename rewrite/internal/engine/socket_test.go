package engine

import (
	"context"
	"net"
	"testing"
	"time"
)

func TestApplyUnicastInterfaceIgnoresUnboundPaths(t *testing.T) {
	if err := applyUnicastInterface(nil, 3, "tcp4", "10.0.0.2:47831"); err != nil {
		t.Fatalf("nil raw connection was rejected: %v", err)
	}
	if err := applyUnicastInterface(nil, 0, "tcp4", "10.0.0.2:47831"); err != nil {
		t.Fatalf("unbound interface was rejected: %v", err)
	}
}

func TestBoundInterfaceStillConnects(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Skipf("loopback listener unavailable: %v", err)
	}
	defer listener.Close()
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			conn.Close()
		}
	}()
	client := newClient(listener.Addr().String(), Key("test"), net.ParseIP("127.0.0.1"))
	defer client.Close()
	client.bindInterface(1)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	conn, err := client.Transport.DialContext(ctx, "tcp4", listener.Addr().String())
	if err != nil {
		t.Fatalf("interface binding broke a working route: %v", err)
	}
	conn.Close()
}

func TestBindingStoresFailuresWithoutBreakingDials(t *testing.T) {
	client := newClient("127.0.0.1:1", Key("test"), net.ParseIP("127.0.0.1"))
	defer client.Close()
	client.bindInterface(1)
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if _, err := client.Transport.DialContext(ctx, "tcp4", "127.0.0.1:1"); err == nil {
		t.Fatal("dial to a closed port reported success")
	}
	client.mu.Lock()
	index := client.ifIndex
	client.mu.Unlock()
	if index != 1 {
		t.Fatalf("interface pin was not stored: %d", index)
	}
}

func TestBindingSurvivesConcurrentDials(t *testing.T) {
	client := newClient("127.0.0.1:1", Key("test"), net.ParseIP("127.0.0.1"))
	defer client.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	done := make(chan struct{})
	for i := 0; i < 4; i++ {
		go func() {
			defer func() { done <- struct{}{} }()
			client.bindInterface(1)
			client.Transport.DialContext(ctx, "tcp4", "127.0.0.1:1")
		}()
	}
	for i := 0; i < 4; i++ {
		<-done
	}
}
