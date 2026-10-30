// Command release-verifier validates a signed update manifest against its
// artifact. For installer releases, -app-exe also checks the GeneralStore
// executable that the installer is meant to contain.
package main

import (
	"debug/buildinfo"
	"encoding/base64"
	"flag"
	"fmt"
	"os"
	"reflect"
	"strconv"
	"strings"
	"time"

	"lanprojectsync/internal/updater"
)

func main() {
	exe := flag.String("exe", "", "artifact file path")
	appExe := flag.String("app-exe", "", "GeneralStore.exe included by a signed installer")
	manifest := flag.String("manifest", "", "signed update manifest path")
	publicKey := flag.String("public-key", "", "Ed25519 public key PEM path")
	version := flag.String("version", "", "expected version (optional)")
	sequence := flag.Uint64("sequence", 0, "expected release sequence (optional)")
	flag.Parse()
	if *exe == "" || *manifest == "" || *publicKey == "" {
		flag.Usage()
		os.Exit(2)
	}
	if err := verify(*exe, *appExe, *manifest, *publicKey, *version, *sequence); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func verify(exe, appExe, manifestPath, publicKeyPath, expectedVersion string, expectedSequence uint64) error {
	rawKey, err := os.ReadFile(publicKeyPath)
	if err != nil {
		return fmt.Errorf("读取公钥失败：%w", err)
	}
	key, err := updater.ParsePublicKey(rawKey)
	if err != nil {
		return err
	}
	rawManifest, err := os.ReadFile(manifestPath)
	if err != nil {
		return fmt.Errorf("读取更新清单失败：%w", err)
	}
	verified, err := updater.Verify(rawManifest, key, time.Now())
	if err != nil {
		return err
	}
	manifest := verified.Manifest
	if expectedVersion != "" && manifest.Version != expectedVersion {
		return fmt.Errorf("版本不匹配：清单为 %s，期望 %s", manifest.Version, expectedVersion)
	}
	if expectedSequence != 0 && manifest.Sequence != expectedSequence {
		return fmt.Errorf("发布序号不匹配：清单为 %d，期望 %d", manifest.Sequence, expectedSequence)
	}

	// Recompute the manifest from the executable itself. This catches an
	// executable that was rebuilt or modified after signing.
	expected, err := updater.BuildManifestFor(manifest.Product, manifest.Asset, exe, manifest.Version, manifest.Sequence, manifest.Notes, time.Unix(manifest.IssuedAt, 0), time.Unix(manifest.ExpiresAt, 0))
	if err != nil {
		return fmt.Errorf("检查可执行文件失败：%w", err)
	}
	if !reflect.DeepEqual(manifest, expected) {
		return fmt.Errorf("可执行文件与签名清单不一致")
	}

	if manifest.Product == updater.ProductID {
		if appExe == "" && strings.EqualFold(manifest.Asset, "GeneralStore.exe") {
			appExe = exe
		}
		if appExe != "" {
			if err := verifyGoBuildInfo(appExe, manifest, rawKey); err != nil {
				return err
			}
		}
	}

	fmt.Printf("Verified version=%s sequence=%d size=%d chunks=%d sha256=%s\n", manifest.Version, manifest.Sequence, manifest.Size, len(manifest.Chunks), manifest.SHA256)
	return nil
}

func verifyGoBuildInfo(exe string, manifest updater.Manifest, rawKey []byte) error {
	info, err := buildinfo.ReadFile(exe)
	if err != nil {
		return fmt.Errorf("读取 GeneralStore.exe 构建信息失败：%w", err)
	}
	flags := ""
	for _, setting := range info.Settings {
		if setting.Key == "-ldflags" {
			flags = setting.Value
			break
		}
	}
	embedded := map[string]bool{}
	for _, field := range strings.Fields(flags) {
		embedded[field] = true
	}
	for _, value := range []string{
		"main.appVersion=" + manifest.Version,
		"main.releaseSequence=" + strconv.FormatUint(manifest.Sequence, 10),
		"main.updatePublicKey=" + base64.StdEncoding.EncodeToString(rawKey),
	} {
		// Compare whole -X assignments: strings.Contains would accept
		// appVersion=1.2.30 for an expected 1.2.3.
		if !embedded[value] {
			return fmt.Errorf("GeneralStore.exe 未嵌入预期的构建参数：%s", value)
		}
	}
	return nil
}
