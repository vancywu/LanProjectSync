package terminal

import (
	"errors"
	"testing"
)

func TestSecretReturnsEmptyWhenEntropyFails(t *testing.T) {
	original := randRead
	randRead = func([]byte) (int, error) { return 0, errors.New("随机源不可用") }
	t.Cleanup(func() { randRead = original })
	if got := Secret(); got != "" {
		t.Fatalf("随机源失败时 Secret() = %q，期望空串", got)
	}
	if validSecret("") {
		t.Fatal("空密钥必须被判为无效，否则失败会静默变成可用的授权")
	}
}
