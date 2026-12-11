package updater

import (
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"lanprojectsync/internal/engine"
)

func testCandidate(version string, sequence uint64, digest, source, name string) *candidate {
	return &candidate{
		verified: VerifiedManifest{Manifest: Manifest{Version: version, Sequence: sequence, SHA256: digest, Size: 1}, Digest: digest},
		source:   source, sourceName: name,
	}
}

func TestChooseCandidatePrefersLANOnlyWhenNotOlder(t *testing.T) {
	lan := testCandidate("1.0.1", 8, "lan", UpdateSourceLAN, "workstation")
	lan.peers = []PeerSource{{Address: "10.0.0.2:47831", Name: "workstation"}}
	gitee := testCandidate("1.0.0", 7, "gitee", UpdateSourceGitee, "Gitee")
	selected := chooseCandidate([]*candidate{lan}, gitee, 7)
	if selected == nil || selected.source != UpdateSourceLAN || selected.sourceName != "workstation" {
		t.Fatalf("LAN was not selected: %+v", selected)
	}
	if len(selected.peers) != 1 {
		t.Fatalf("LAN peers not attached: %+v", selected.peers)
	}

	giteeNewer := testCandidate("1.0.2", 9, "gitee-new", UpdateSourceGitee, "Gitee")
	selected = chooseCandidate([]*candidate{lan}, giteeNewer, 7)
	if selected == nil || selected.source != UpdateSourceGitee {
		t.Fatalf("newer Gitee release was not selected: %+v", selected)
	}
}

func TestChooseCandidateUsesLANForSameSequence(t *testing.T) {
	lan := testCandidate("1.0.1", 8, "same", UpdateSourceLAN, "peer")
	gitee := testCandidate("1.0.1", 8, "same", UpdateSourceGitee, "Gitee")
	gitee.assetURL = "https://example.invalid/asset"
	selected := chooseCandidate([]*candidate{lan}, gitee, 7)
	if selected == nil || selected.source != UpdateSourceLAN || len(selected.peers) != 0 {
		t.Fatalf("same-sequence LAN release not selected: %+v", selected)
	}
	if selected.assetURL != gitee.assetURL {
		t.Fatalf("Gitee fallback URL not attached: %q", selected.assetURL)
	}
}

func TestUseGiteeAllowsAuthoritativeDowngrade(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	root := t.TempDir()
	asset := filepath.Join(root, AssetName)
	if err := os.WriteFile(asset, []byte("authoritative release"), 0600); err != nil {
		t.Fatal(err)
	}
	manifest, err := BuildManifest(asset, "1.0.0", 8, "authoritative", now, now.Add(24*time.Hour))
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
	m := &Manager{data: filepath.Join(root, "updates"), product: ProductID, asset: AssetName, manifest: "update-manifest.json", current: "1.1.0", sequence: 9, key: pub}
	m.view = View{CurrentVersion: "1.1.0", Preferences: Preferences{}}
	if err := os.MkdirAll(m.data, 0700); err != nil {
		t.Fatal(err)
	}
	m.gitee = &candidate{verified: verified, assetURL: "https://example.invalid/LanProjectSync.exe", source: UpdateSourceGitee}
	if err := m.UseGitee(t.Context()); err != nil {
		t.Fatal(err)
	}
	view := m.View()
	if !view.Available || view.Source != UpdateSourceGitee || !view.Downgrade || view.LatestVersion != "1.0.0" {
		t.Fatalf("authoritative fallback view = %+v", view)
	}
}

func TestLocalManifestServesCurrentExecutableChunks(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	root := t.TempDir()
	asset := filepath.Join(root, AssetName)
	body := make([]byte, ChunkSize+17)
	for i := range body {
		body[i] = byte(i*13 + 5)
	}
	if err := os.WriteFile(asset, body, 0600); err != nil {
		t.Fatal(err)
	}
	manifest, err := BuildManifest(asset, "1.0.0", 8, "", now, now.Add(time.Hour))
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
	m := &Manager{data: filepath.Join(root, "updates"), product: ProductID, asset: AssetName, current: "1.0.0", sequence: 8, key: pub, local: &verified, localPath: asset}
	m.view = View{CurrentVersion: "1.0.0"}
	envelope, ok := m.UpdateManifest(ProductID)
	if !ok || len(envelope) == 0 {
		t.Fatal("local manifest not shared")
	}
	chunk, err := m.ReadUpdateChunk(ProductID, verified.Digest, 0)
	if err != nil || len(chunk) == 0 {
		t.Fatalf("local chunk: %v", err)
	}
}

func TestPartialCandidateIsNotAdvertised(t *testing.T) {
	m := &Manager{data: t.TempDir(), product: ProductID, asset: AssetName}
	m.candidate = &candidate{verified: VerifiedManifest{Manifest: Manifest{Chunks: []string{"a", "b"}}}}
	m.chunkReady = []bool{true, false}
	if _, ok := m.UpdateManifest(ProductID); ok {
		t.Fatal("partial candidate was advertised to LAN peers")
	}
}

func TestCheckIgnoresUpdateFromOtherPlatform(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	otherOS, otherArch := "darwin", "arm64"
	if runtime.GOOS == otherOS {
		otherOS, otherArch = "windows", "amd64"
	}
	assetName := PlatformAssetName(otherOS, otherArch)
	asset := filepath.Join(t.TempDir(), assetName)
	if err := os.WriteFile(asset, []byte("different platform"), 0600); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	manifest, err := BuildManifestForTarget(ProductID, assetName, asset, "1.0.1", 2, "", otherOS, otherArch, now, now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	signed, err := Sign(manifest, priv)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &engine.Config{ID: engine.ID(), Name: "Update peer", Code: "paired-update-test"}
	peer, err := engine.NewService(t.TempDir(), cfg, nil, 0, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	peer.Updates = &Manager{product: ProductID, local: &VerifiedManifest{Envelope: signed}}
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	oldAPI, oldPage := giteeReleaseAPI, giteeReleasePage
	giteeReleaseAPI, giteeReleasePage = server.URL, server.URL
	t.Cleanup(func() { giteeReleaseAPI, giteeReleasePage = oldAPI, oldPage })

	m := &Manager{product: ProductID, asset: DefaultAssetName(), manifest: DefaultManifestName(), current: "1.0.0", sequence: 1, key: pub}
	m.view.HasKey = true
	m.peers = func() []PeerSource {
		return []PeerSource{{Address: fmt.Sprintf("127.0.0.1:%d", peer.Port()), Code: cfg.Code}}
	}
	if err := m.Check(t.Context()); err != nil {
		t.Fatal(err)
	}
	if view := m.View(); view.Error != "" || view.Available || view.Status != "已是最新版本" {
		t.Fatalf("foreign asset affected update status: %+v", view)
	}
}

func TestLoadPendingInstallManifestKeepsPreviousShareUntilStartup(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	assetName := DefaultAssetName()
	asset := filepath.Join(root, assetName)
	if err := os.WriteFile(asset, []byte("installed update"), 0600); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	manifest, err := BuildManifestFor(ProductID, assetName, asset, "1.0.1", 2, "", now, now.Add(time.Hour))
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
	cache := filepath.Join(root, verified.Digest+"-"+assetName)
	if err := os.Rename(asset, cache); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, InstallManifestName), signed, 0600); err != nil {
		t.Fatal(err)
	}
	share := filepath.Join(root, shareManifestName)
	if err := os.WriteFile(share, []byte("previous release"), 0600); err != nil {
		t.Fatal(err)
	}
	m := &Manager{data: root, product: ProductID, asset: assetName, manifest: DefaultManifestName(), current: "1.0.1", sequence: 2, key: pub}
	m.loadLocalManifest()
	if m.local == nil || m.local.Digest != verified.Digest || m.localPath != cache {
		t.Fatalf("matching staged update not available: %v, %q", m.local, m.localPath)
	}
	if raw, err := os.ReadFile(share); err != nil || string(raw) != "previous release" {
		t.Fatalf("previous LAN share changed before startup confirmation: %q, %v", raw, err)
	}
}

func TestSourcesIncludePeerName(t *testing.T) {
	out := Sources([]engine.Peer{{ID: "id", Name: "Workstation", Address: "10.0.0.2:47831", Verified: true, Seen: engine.Now()}}, "code")
	if len(out) != 1 || out[0].Name != "Workstation" {
		t.Fatalf("peer source name missing: %+v", out)
	}
}
