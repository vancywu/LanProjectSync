package engine

import (
	"errors"
	"testing"
)

func TestIDReturnsEmptyWhenEntropyFails(t *testing.T) {
	original := randRead
	randRead = func([]byte) (int, error) { return 0, errors.New("随机源不可用") }
	t.Cleanup(func() { randRead = original })
	if got := ID(); got != "" {
		t.Fatalf("随机源失败时 ID() = %q，期望空串（由调用方按校验失败处理，而不是 panic）", got)
	}
}
