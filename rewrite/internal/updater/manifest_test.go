package updater

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSignedManifestRejectsTamperingAndWrongKey(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	otherPub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	asset := filepath.Join(t.TempDir(), AssetName)
	body := []byte("complete release payload")
	if err := os.WriteFile(asset, body, 0600); err != nil {
		t.Fatal(err)
	}
	manifest, err := BuildManifest(asset, "1.2.3", 8, "security and reliability", now, now.Add(24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	signed, err := Sign(manifest, priv)
	if err != nil {
		t.Fatal(err)
	}
	verified, err := Verify(signed, pub, now)
	if err != nil {
		t.Fatal(err)
	}
	if verified.Manifest.Sequence != 8 || verified.Manifest.SHA256 == "" {
		t.Fatal("verified fields missing")
	}
	if _, err := Verify(signed, otherPub, now); err == nil {
		t.Fatal("manifest accepted under a different signing key")
	}
	var envelope signedEnvelope
	if err := json.Unmarshal(signed, &envelope); err != nil {
		t.Fatal(err)
	}
	var payload map[string]any
	if err := json.Unmarshal(envelope.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	payload["notes"] = "modified after signing"
	envelope.Payload, _ = json.Marshal(payload)
	tampered, _ := json.Marshal(envelope)
	if _, err := Verify(tampered, pub, now); err == nil {
		t.Fatal("tampered manifest was accepted")
	}
}

func TestPreparePartialRechecksPersistedChunks(t *testing.T) {
	root := t.TempDir()
	data := make([]byte, ChunkSize+19)
	for i := range data {
		data[i] = byte(i*31 + 7)
	}
	asset := filepath.Join(root, AssetName)
	if err := os.WriteFile(asset, data, 0600); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	manifest, err := BuildManifest(asset, "2.0.0", 9, "", now, now.Add(48*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signed, err := Sign(manifest, priv)
	if err != nil {
		t.Fatal(err)
	}
	verified, err := Verify(signed, pub, now)
	if err != nil {
		t.Fatal(err)
	}
	updateRoot := filepath.Join(root, "updates")
	if err := os.MkdirAll(updateRoot, 0700); err != nil {
		t.Fatal(err)
	}
	partial := filepath.Join(updateRoot, verified.Digest+".partial")
	corrupt := append([]byte(nil), data...)
	corrupt[len(corrupt)-1] ^= 0xff
	if err := os.WriteFile(partial, corrupt, 0600); err != nil {
		t.Fatal(err)
	}
	statePath := filepath.Join(updateRoot, verified.Digest+".json")
	if err := jsonWrite(statePath, partialState{Digest: verified.Digest, Chunks: []bool{true, true}}); err != nil {
		t.Fatal(err)
	}
	m := &Manager{data: updateRoot, product: ProductID, asset: AssetName}
	if err := m.preparePartial(&candidate{verified: verified}); err != nil {
		t.Fatal(err)
	}
	if len(m.chunkReady) != 2 || !m.chunkReady[0] || m.chunkReady[1] {
		t.Fatalf("corrupt chunk was not cleared: %v", m.chunkReady)
	}
	if m.view.Progress != ChunkSize {
		t.Fatalf("verified resume progress = %d, want %d", m.view.Progress, ChunkSize)
	}
	first := sha256.Sum256(data[:ChunkSize])
	if hex.EncodeToString(first[:]) != manifest.Chunks[0] {
		t.Fatal("test setup mismatch")
	}
}

func jsonWrite(path string, value any) error {
	body, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return os.WriteFile(path, body, 0600)
}
