package updater

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"os"
	"path/filepath"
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
