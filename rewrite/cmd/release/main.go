package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"lanprojectsync/internal/updater"
)

func main() {
	generate := flag.Bool("generate-key", false, "生成 Ed25519 更新签名密钥")
	privatePath := flag.String("private", "", "仓库外私钥路径")
	publicPath := flag.String("public", "", "公钥输出路径")
	asset := flag.String("asset", "", "发布文件路径")
	product := flag.String("product", updater.ProductID, "发布产品标识")
	platform := flag.String("platform", runtime.GOOS, "目标平台 (windows/darwin)")
	arch := flag.String("arch", runtime.GOARCH, "目标架构 (amd64/arm64)")
	assetName := flag.String("asset-name", "", "发布文件名（默认按目标平台生成）")
	version := flag.String("version", "", "版本号")
	sequence := flag.Uint64("sequence", 0, "严格递增的发布序号")
	notes := flag.String("notes", "", "简短更新说明")
	out := flag.String("out", "", "签名清单输出路径（默认按目标平台命名）")
	flag.Parse()
	var err error
	if *generate {
		err = generateKey(*privatePath, *publicPath)
	} else {
		targetOS := strings.TrimSpace(*platform)
		if targetOS == "" {
			targetOS = runtime.GOOS
		}
		targetArch := strings.TrimSpace(*arch)
		if targetArch == "" {
			targetArch = runtime.GOARCH
		}
		resolvedAssetName := strings.TrimSpace(*assetName)
		if resolvedAssetName == "" {
			resolvedAssetName = updater.PlatformAssetName(targetOS, targetArch)
		}
		resolvedOut := strings.TrimSpace(*out)
		if resolvedOut == "" {
			resolvedOut = updater.PlatformManifestName(targetOS, targetArch)
		}
		err = signAsset(*asset, *product, resolvedAssetName, targetOS, targetArch, *version, *sequence, *notes, *privatePath, resolvedOut)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func generateKey(privatePath, publicPath string) error {
	if privatePath == "" || publicPath == "" {
		return fmt.Errorf("请同时指定 -private 与 -public 路径")
	}
	privAbs, err := filepath.Abs(privatePath)
	if err != nil {
		return err
	}
	pubAbs, err := filepath.Abs(publicPath)
	if err != nil {
		return err
	}
	if strings.EqualFold(privAbs, pubAbs) {
		return fmt.Errorf("私钥和公钥必须使用不同文件")
	}
	_, source, _, ok := runtime.Caller(0)
	if !ok {
		return fmt.Errorf("无法确认仓库路径，请从仓库源码运行此工具")
	}
	repoRoot, err := filepath.Abs(filepath.Join(filepath.Dir(source), "../../../"))
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(repoRoot, privAbs)
	if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return fmt.Errorf("私钥必须保存在仓库目录之外")
	}
	if err := os.MkdirAll(filepath.Dir(privAbs), 0700); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(pubAbs), 0700); err != nil {
		return err
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	privateDER, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return err
	}
	publicDER, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return err
	}
	privatePEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privateDER})
	publicPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: publicDER})
	if err := writeExclusive(privAbs, privatePEM, 0600); err != nil {
		return err
	}
	if err := updater.SecurePrivate(privAbs); err != nil {
		_ = os.Remove(privAbs)
		return err
	}
	if err := writeExclusive(pubAbs, publicPEM, 0644); err != nil {
		_ = os.Remove(privAbs)
		return err
	}
	fmt.Printf("更新签名密钥已生成\n公钥：%s\n私钥仅保存在：%s\n请另行离线备份私钥，绝不要提交到 Git\n", pubAbs, privAbs)
	return nil
}

func signAsset(asset, product, assetName, targetOS, targetArch, version string, sequence uint64, notes, privatePath, output string) error {
	if asset == "" || version == "" || sequence == 0 || privatePath == "" {
		return fmt.Errorf("签名需指定 -asset、-version、-sequence 和 -private")
	}
	raw, err := os.ReadFile(privatePath)
	if err != nil {
		return err
	}
	block, _ := pem.Decode(raw)
	if block == nil || block.Type != "PRIVATE KEY" {
		return fmt.Errorf("签名私钥格式无效")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return err
	}
	key, ok := parsed.(ed25519.PrivateKey)
	if !ok {
		return fmt.Errorf("签名私钥必须是 Ed25519")
	}
	now := time.Now().UTC()
	manifest, err := updater.BuildManifestForTarget(product, assetName, asset, version, sequence, notes, targetOS, targetArch, now, now.AddDate(1, 0, 0))
	if err != nil {
		return err
	}
	signed, err := updater.Sign(manifest, key)
	if err != nil {
		return err
	}
	if err := os.WriteFile(output, signed, 0600); err != nil {
		return err
	}
	fmt.Printf("签名清单已生成：%s\n版本 %s，序号 %d，文件 %d 字节\n", output, manifest.Version, manifest.Sequence, manifest.Size)
	return nil
}

func writeExclusive(path string, body []byte, mode os.FileMode) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	if _, err := f.Write(body); err != nil {
		f.Close()
		_ = os.Remove(path)
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		_ = os.Remove(path)
		return err
	}
	return f.Close()
}
