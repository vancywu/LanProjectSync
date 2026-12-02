//go:build darwin

package netbird

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestDarwinNetbirdProtectRoundTrip(t *testing.T) {
	orig := netbirdKeyPathFunc
	keyFile := filepath.Join(t.TempDir(), "GeneralStore", ".netbird-key")
	netbirdKeyPathFunc = func() (string, error) { return keyFile, nil }
	t.Cleanup(func() { netbirdKeyPathFunc = orig })

	if _, err := protect(nil); err == nil {
		t.Fatal("expected empty secret protect to fail")
	}
	if _, err := unprotect(nil); err == nil {
		t.Fatal("expected empty secret unprotect to fail")
	}

	secret := []byte("wg-private-key-sample-0123456789")
	enc, err := protect(secret)
	if err != nil {
		t.Fatalf("protect failed: %v", err)
	}
	if !bytes.HasPrefix(enc, darwinNetbirdMagic) {
		t.Fatalf("expected GSN1 magic prefix, got %q", enc[:4])
	}
	dec, err := unprotect(enc)
	if err != nil {
		t.Fatalf("unprotect failed: %v", err)
	}
	if !bytes.Equal(dec, secret) {
		t.Fatalf("round-trip mismatch: got %q want %q", dec, secret)
	}

	tampered := append([]byte(nil), enc...)
	tampered[len(tampered)-1] ^= 0xff
	if _, err := unprotect(tampered); err == nil {
		t.Fatal("expected tampered ciphertext to fail authentication")
	}

	badHeader := append([]byte(nil), enc...)
	badHeader[0] = 'X'
	if _, err := unprotect(badHeader); err == nil {
		t.Fatal("expected invalid magic header to fail")
	}

	truncated := enc[:len(darwinNetbirdMagic)+4]
	if _, err := unprotect(truncated); err == nil {
		t.Fatal("expected truncated payload to fail")
	}
}

func TestDarwinReplacePrivateFile(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "tmp-key")
	dst := filepath.Join(dir, "private-key.dat")
	if err := os.WriteFile(dst, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := replacePrivateFile(src, dst); err != nil {
		t.Fatalf("replacePrivateFile failed: %v", err)
	}
	got, err := os.ReadFile(dst)
	if err != nil || string(got) != "new" {
		t.Fatalf("expected replaced contents %q, got %q err=%v", "new", got, err)
	}
}
