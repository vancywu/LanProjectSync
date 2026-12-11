//go:build darwin

package updater

import (
	"archive/zip"
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestDarwinManifestAssetAndSignVerify(t *testing.T) {
	assetName := PlatformAssetName("darwin", "arm64")
	manifestName := PlatformManifestName("darwin", "arm64")
	if assetName != "GeneralStore-darwin-arm64.zip" {
		t.Fatalf("unexpected darwin asset name: %q", assetName)
	}
	if manifestName != "update-manifest-darwin-arm64.json" {
		t.Fatalf("unexpected darwin manifest name: %q", manifestName)
	}

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	assetPath := filepath.Join(t.TempDir(), DefaultAssetName())
	if err := os.WriteFile(assetPath, []byte("zip-payload"), 0644); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	m, err := BuildManifestFor(ProductID, DefaultAssetName(), assetPath, "0.14.6", 62, "macOS update", now, now.Add(time.Hour))
	if err != nil {
		t.Fatalf("BuildManifestFor failed: %v", err)
	}
	if m.Platform != "darwin" || m.Arch != runtime.GOARCH || m.Asset != DefaultAssetName() {
		t.Fatalf("unexpected manifest fields: %+v", m)
	}
	signed, err := Sign(m, priv)
	if err != nil {
		t.Fatalf("Sign failed: %v", err)
	}
	verified, err := Verify(signed, pub, now.Add(time.Minute))
	if err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	if verified.Manifest.Asset != DefaultAssetName() {
		t.Fatalf("verified asset mismatch: %q", verified.Manifest.Asset)
	}
}

func TestDarwinAppBundleRoot(t *testing.T) {
	valid := "/Applications/GeneralStore.app/Contents/MacOS/GeneralStore"
	root, err := appBundleRoot(valid)
	if err != nil || root != "/Applications/GeneralStore.app" {
		t.Fatalf("expected /Applications/GeneralStore.app, got %q err=%v", root, err)
	}

	for _, bad := range []string{
		"/usr/local/bin/GeneralStore",
		"/Applications/Other.app/Contents/MacOS/Other",
		"/Applications/.app/Contents/MacOS/GeneralStore",
		"/Applications/GeneralStore.app/Contents/Resources/GeneralStore",
	} {
		if _, err := appBundleRoot(bad); err == nil {
			t.Errorf("expected appBundleRoot(%q) to fail", bad)
		}
	}
}

func TestDarwinExtractAppBundleZipSecurityAndSymlinks(t *testing.T) {
	writeZip := func(path string, write func(*zip.Writer)) {
		t.Helper()
		f, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		zw := zip.NewWriter(f)
		write(zw)
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("valid bundle preserves exec bit and relative symlink", func(t *testing.T) {
		tmp := t.TempDir()
		zipPath := filepath.Join(tmp, "valid.zip")
		writeZip(zipPath, func(zw *zip.Writer) {
			hdr := &zip.FileHeader{Name: "GeneralStore.app/Contents/MacOS/GeneralStore", Method: zip.Deflate}
			hdr.SetMode(0755)
			w, err := zw.CreateHeader(hdr)
			if err != nil {
				t.Fatal(err)
			}
			_, _ = w.Write([]byte("#!/bin/sh\necho ok\n"))

			sym := &zip.FileHeader{Name: "GeneralStore.app/Contents/MacOS/Current"}
			sym.SetMode(os.ModeSymlink | 0777)
			sw, err := zw.CreateHeader(sym)
			if err != nil {
				t.Fatal(err)
			}
			_, _ = sw.Write([]byte("GeneralStore"))

			meta := &zip.FileHeader{Name: "__MACOSX/GeneralStore.app/._Info.plist"}
			mw, _ := zw.CreateHeader(meta)
			_, _ = mw.Write([]byte("ignored"))
		})

		stage := filepath.Join(tmp, "stage")
		if err := os.MkdirAll(stage, 0755); err != nil {
			t.Fatal(err)
		}
		bundle, err := extractAppBundleZip(zipPath, stage)
		if err != nil {
			t.Fatalf("extractAppBundleZip failed: %v", err)
		}
		exeInfo, err := os.Lstat(filepath.Join(bundle, "Contents", "MacOS", "GeneralStore"))
		if err != nil || exeInfo.Mode().Perm()&0100 == 0 {
			t.Fatalf("expected executable binary, info=%v err=%v", exeInfo, err)
		}
		linkTarget, err := os.Readlink(filepath.Join(bundle, "Contents", "MacOS", "Current"))
		if err != nil || linkTarget != "GeneralStore" {
			t.Fatalf("expected symlink to GeneralStore, got %q err=%v", linkTarget, err)
		}
		if _, err := os.Lstat(filepath.Join(stage, "__MACOSX")); !os.IsNotExist(err) {
			t.Fatalf("expected __MACOSX metadata to be skipped")
		}
	})

	t.Run("rejects zip slip", func(t *testing.T) {
		tmp := t.TempDir()
		zipPath := filepath.Join(tmp, "slip.zip")
		writeZip(zipPath, func(zw *zip.Writer) {
			w, _ := zw.Create("GeneralStore.app/../../escape.txt")
			_, _ = w.Write([]byte("bad"))
		})
		if _, err := extractAppBundleZip(zipPath, filepath.Join(tmp, "stage")); err == nil {
			t.Fatal("expected zip-slip entry to fail")
		}
	})

	t.Run("rejects escaping symlink", func(t *testing.T) {
		tmp := t.TempDir()
		zipPath := filepath.Join(tmp, "symlink-escape.zip")
		writeZip(zipPath, func(zw *zip.Writer) {
			sym := &zip.FileHeader{Name: "GeneralStore.app/Contents/escape"}
			sym.SetMode(os.ModeSymlink | 0777)
			w, _ := zw.CreateHeader(sym)
			_, _ = w.Write([]byte("../../../etc/passwd"))
		})
		if _, err := extractAppBundleZip(zipPath, filepath.Join(tmp, "stage")); err == nil {
			t.Fatal("expected escaping symlink to fail")
		}
	})

	t.Run("rejects missing binary", func(t *testing.T) {
		tmp := t.TempDir()
		zipPath := filepath.Join(tmp, "missing-bin.zip")
		writeZip(zipPath, func(zw *zip.Writer) {
			w, _ := zw.Create("GeneralStore.app/Contents/Info.plist")
			_, _ = w.Write([]byte("<plist/>"))
		})
		if _, err := extractAppBundleZip(zipPath, filepath.Join(tmp, "stage")); err == nil {
			t.Fatal("expected bundle without GeneralStore binary to fail")
		}
	})
}

func TestDarwinSwapAppBundleAndRollback(t *testing.T) {
	tmp := t.TempDir()
	current := filepath.Join(tmp, "GeneralStore.app")
	extracted := filepath.Join(tmp, "stage", "GeneralStore.app")
	rollback := filepath.Join(tmp, ".rollback.app")

	if err := os.MkdirAll(filepath.Join(current, "Contents", "MacOS"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(current, "Contents", "MacOS", "version.txt"), []byte("old"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(extracted, "Contents", "MacOS"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(extracted, "Contents", "MacOS", "version.txt"), []byte("new"), 0644); err != nil {
		t.Fatal(err)
	}

	if err := swapAppBundle(current, extracted, rollback); err != nil {
		t.Fatalf("swapAppBundle failed: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(current, "Contents", "MacOS", "version.txt"))
	if err != nil || string(got) != "new" {
		t.Fatalf("expected swapped bundle to have new version, got %q err=%v", got, err)
	}
	if _, err := os.Lstat(rollback); err != nil {
		t.Fatalf("expected rollback backup to exist, got err=%v", err)
	}

	// Failure to swap missing extracted bundle must restore current cleanly.
	if err := os.RemoveAll(rollback); err != nil {
		t.Fatal(err)
	}
	if err := swapAppBundle(current, filepath.Join(tmp, "does-not-exist.app"), rollback); err == nil {
		t.Fatal("expected swapAppBundle with missing extracted dir to fail")
	}
	restored, err := os.ReadFile(filepath.Join(current, "Contents", "MacOS", "version.txt"))
	if err != nil || string(restored) != "new" {
		t.Fatalf("expected rollback restore on swap error, got %q err=%v", restored, err)
	}
}

func TestDarwinFinishInstallKeepsShareManifestInData(t *testing.T) {
	data := t.TempDir()
	updates := filepath.Join(data, "updates")
	if err := os.Mkdir(updates, 0700); err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join(updates, InstallManifestName)
	if err := os.WriteFile(manifest, []byte("verified release"), 0600); err != nil {
		t.Fatal(err)
	}
	staged := filepath.Join(updates, "example-"+DefaultAssetName())
	if err := finishInstall(filepath.Join(data, "update-install.json"), "", "", "", staged, manifest); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(filepath.Join(updates, shareManifestName)); err != nil || string(raw) != "verified release" {
		t.Fatalf("installed share manifest = %q, %v", raw, err)
	}
}

func TestCrossPlatformManifestBuildAndSign(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	assetPath := filepath.Join(t.TempDir(), PlatformAssetName("windows", "amd64"))
	if err := os.WriteFile(assetPath, []byte("win-installer-stub"), 0644); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	m, err := BuildManifestForTarget(ProductID, PlatformAssetName("windows", "amd64"), assetPath, "0.14.6", 62, "cross sign", "windows", "amd64", now, now.Add(time.Hour))
	if err != nil {
		t.Fatalf("BuildManifestForTarget(windows/amd64) failed: %v", err)
	}
	if m.Platform != "windows" || m.Arch != "amd64" || m.Asset != "GeneralStore-Setup.exe" {
		t.Fatalf("unexpected cross-platform manifest: %+v", m)
	}
	signed, err := Sign(m, priv)
	if err != nil {
		t.Fatalf("Sign failed for cross-platform manifest: %v", err)
	}
	// On darwin host, Verify must still reject a windows/amd64 manifest as non-matching platform.
	if _, err := Verify(signed, pub, now.Add(time.Minute)); err == nil {
		t.Fatal("expected Verify on darwin to reject windows/amd64 manifest")
	}
}
