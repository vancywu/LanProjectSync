package updater

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testPublicPEM(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey, []byte) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	return pub, priv, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
}

func TestParsePublicKeyRejectsForeignInput(t *testing.T) {
	_, _, encoded := testPublicPEM(t)
	if _, err := ParsePublicKey(encoded); err != nil {
		t.Fatal(err)
	}
	if _, err := ParsePublicKey([]byte("not a key")); err == nil {
		t.Fatal("garbage accepted as a public key")
	}
	block := pem.EncodeToMemory(&pem.Block{Type: "RSA PUBLIC KEY", Bytes: []byte("x")})
	if _, err := ParsePublicKey(block); err == nil {
		t.Fatal("wrong PEM block type accepted")
	}
	if _, err := ParsePublicKey(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: []byte("bad der")})); err == nil {
		t.Fatal("invalid DER accepted")
	}
}

func TestVerifyInstalledIgnoresExpiryButNotSignature(t *testing.T) {
	pub, priv, _ := testPublicPEM(t)
	asset := filepath.Join(t.TempDir(), AssetName)
	if err := os.WriteFile(asset, []byte("payload"), 0600); err != nil {
		t.Fatal(err)
	}
	issued := time.Now().UTC().Truncate(time.Second)
	manifest, err := BuildManifest(asset, "1.2.3", 7, "", issued, issued.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	signed, err := Sign(manifest, priv)
	if err != nil {
		t.Fatal(err)
	}
	late := issued.Add(48 * time.Hour)
	if _, err := Verify(signed, pub, late); err == nil {
		t.Fatal("expired manifest accepted for a new update")
	}
	if _, err := VerifyInstalled(signed, pub); err != nil {
		t.Fatalf("installed manifest rejected: %v", err)
	}
	otherPub, _, _ := testPublicPEM(t)
	if _, err := VerifyInstalled(signed, otherPub); err == nil {
		t.Fatal("installed manifest accepted under a different key")
	}
}

func TestManagerPreferencesAndReadyGuards(t *testing.T) {
	_, _, encoded := testPublicPEM(t)
	data := t.TempDir()
	key := base64.StdEncoding.EncodeToString(encoded)
	m := NewArtifactManager(data, "ui-test", "ui.zip", "ui-manifest.json", "1.0.0", "3", key, nil, nil)
	if !m.View().HasKey {
		t.Fatal("valid public key was not loaded")
	}
	if m.Preferences().AutoCheck != true {
		t.Fatal("default preferences should auto-check")
	}
	if err := m.SetPreferences(Preferences{AutoCheck: false, AutoDownload: true}); err != nil {
		t.Fatal(err)
	}
	reloaded := NewArtifactManager(data, "ui-test", "ui.zip", "ui-manifest.json", "1.0.0", "3", key, nil, nil)
	if got := reloaded.Preferences(); got.AutoCheck || !got.AutoDownload {
		t.Fatalf("preferences did not persist: %+v", got)
	}
	if _, err := m.ReadyPath(); err == nil {
		t.Fatal("ReadyPath succeeded without a download")
	}
	if _, _, err := m.ReadyInfo(); err == nil {
		t.Fatal("ReadyInfo succeeded without a download")
	}
	if _, _, err := m.ReadyArtifact(); err == nil {
		t.Fatal("ReadyArtifact succeeded without a download")
	}
	m.Cancel()
	m.MarkInstalled()
	if m.View().Available {
		t.Fatal("MarkInstalled without a candidate changed availability")
	}

	broken := NewArtifactManager(t.TempDir(), "ui-test", "ui.zip", "ui-manifest.json", "1.0.0", "3", "%%%not-base64", nil, nil)
	if broken.View().HasKey {
		t.Fatal("invalid public key was accepted")
	}
}

func TestMarkInstalledClearsCandidateAndServesLocalChunks(t *testing.T) {
	pub, priv, encoded := testPublicPEM(t)
	key := base64.StdEncoding.EncodeToString(encoded)
	dataDir := t.TempDir()
	m := NewArtifactManager(dataDir, ProductID, AssetName, "update-manifest.json", "1.0.0", "1", key, nil, nil)

	payload := []byte("verified-installed-payload")
	assetSrc := filepath.Join(t.TempDir(), AssetName)
	if err := os.WriteFile(assetSrc, payload, 0600); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	manifest, err := BuildManifest(assetSrc, "1.1.0", 2, "", now, now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := Sign(manifest, priv)
	if err != nil {
		t.Fatal(err)
	}
	verified, err := Verify(raw, pub, now)
	if err != nil {
		t.Fatal(err)
	}
	readyFile := filepath.Join(m.data, verified.Digest+"-"+AssetName)
	if err := os.WriteFile(readyFile, payload, 0600); err != nil {
		t.Fatal(err)
	}

	m.mu.Lock()
	m.candidate = &candidate{verified: verified}
	m.readyPath = readyFile
	m.chunkReady = []bool{true}
	m.view.Available = true
	m.view.Downloaded = true
	m.view.CanInstall = true
	m.mu.Unlock()

	m.MarkInstalled()
	m.mu.Lock()
	if m.candidate != nil || m.chunkReady != nil || m.readyPath != "" || m.localPath != readyFile || m.local == nil {
		m.mu.Unlock()
		t.Fatalf("MarkInstalled left stale candidate/path state: candidate=%v ready=%q local=%q", m.candidate, m.readyPath, m.localPath)
	}
	m.mu.Unlock()

	gotManifest, ok := m.UpdateManifest(ProductID)
	if !ok || len(gotManifest) == 0 {
		t.Fatalf("UpdateManifest did not fall back to installed local manifest")
	}
	chunk, err := m.ReadUpdateChunk(ProductID, verified.Digest, 0)
	if err != nil || string(chunk) != string(payload) {
		t.Fatalf("ReadUpdateChunk failed after MarkInstalled: chunk=%q err=%v", string(chunk), err)
	}
}

func TestDiscoverReleasePageResolvesRootRelativeURL(t *testing.T) {
	var serverURL string
	server := testDownloadServer(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/releases/latest") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"release":{"release":{"tag":{"name":"v1.0.0"},"attach_files":[{"name":"update-manifest.json","download_url":"` + serverURL + `/manifest.json"},{"name":"GeneralStore.exe","download_url":"/vancywu/lan-project-sync/releases/download/v1.0.0/GeneralStore.exe"}]}}}`))
			return
		}
		if r.URL.Path == "/manifest.json" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"manifest":{},"signature":"sig"}`))
			return
		}
		http.NotFound(w, r)
	})
	serverURL = server.URL
	oldPage := giteeReleasePage
	giteeReleasePage = server.URL + "/releases/latest"
	defer func() { giteeReleasePage = oldPage }()

	_, assetURL, err := discoverReleasePage(context.Background(), server.Client(), "update-manifest.json", "GeneralStore.exe")
	if err != nil {
		t.Fatal(err)
	}
	want := "https://gitee.com/vancywu/lan-project-sync/releases/download/v1.0.0/GeneralStore.exe"
	if assetURL != want {
		t.Fatalf("got %q want %q", assetURL, want)
	}
}
