package updater

import (
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"runtime"
	"strings"
	"time"
)

const (
	ProductID   = "lan-project-sync"
	AssetName   = "GeneralStore-Setup.exe"
	ChunkSize   = int64(1 << 20)
	MaxAsset    = int64(2 << 30)
	MaxManifest = 256 << 10
)

func PlatformAssetName(goos, goarch string) string {
	switch goos {
	case "darwin":
		if goarch == "" {
			goarch = runtime.GOARCH
		}
		return "GeneralStore-darwin-" + goarch + ".zip"
	default:
		return AssetName
	}
}

func PlatformManifestName(goos, goarch string) string {
	switch goos {
	case "darwin":
		if goarch == "" {
			goarch = runtime.GOARCH
		}
		return "update-manifest-darwin-" + goarch + ".json"
	default:
		return "update-manifest.json"
	}
}

func DefaultAssetName() string {
	return PlatformAssetName(runtime.GOOS, runtime.GOARCH)
}

func DefaultManifestName() string {
	return PlatformManifestName(runtime.GOOS, runtime.GOARCH)
}

func isAllowedAssetForPlatform(asset, goos, goarch string) bool {
	if asset == "" {
		return false
	}
	return asset == AssetName || asset == PlatformAssetName(goos, goarch)
}

var versionPattern = regexp.MustCompile(`^v?[0-9]+\.[0-9]+\.[0-9]+(?:[-+][0-9A-Za-z.-]+)?$`)
var errPlatformMismatch = errors.New("该更新不适用于此设备")

// Manifest is the signed description of one immutable release artifact.
// Asset URLs are deliberately not trusted from metadata discovery; the release
// host only supplies a transport URL for the asset named here.
type Manifest struct {
	Product   string   `json:"product"`
	Channel   string   `json:"channel"`
	Version   string   `json:"version"`
	Sequence  uint64   `json:"sequence"`
	Platform  string   `json:"platform"`
	Arch      string   `json:"arch"`
	Asset     string   `json:"asset"`
	Size      int64    `json:"size"`
	SHA256    string   `json:"sha256"`
	ChunkSize int64    `json:"chunk_size"`
	Chunks    []string `json:"chunks"`
	IssuedAt  int64    `json:"issued_at"`
	ExpiresAt int64    `json:"expires_at"`
	Notes     string   `json:"notes,omitempty"`
}

type signedEnvelope struct {
	Payload   json.RawMessage `json:"payload"`
	Signature string          `json:"signature"`
}

type VerifiedManifest struct {
	Manifest Manifest
	Envelope []byte
	Digest   string
}

func ParsePublicKey(raw []byte) (ed25519.PublicKey, error) {
	block, _ := pem.Decode(raw)
	if block == nil || block.Type != "PUBLIC KEY" {
		return nil, errors.New("更新验签公钥格式无效")
	}
	parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("更新验签公钥无效：%w", err)
	}
	key, ok := parsed.(ed25519.PublicKey)
	if !ok || len(key) != ed25519.PublicKeySize {
		return nil, errors.New("更新验签公钥不是 Ed25519")
	}
	return key, nil
}

func Verify(raw []byte, key ed25519.PublicKey, now time.Time) (VerifiedManifest, error) {
	return verifyEnvelope(raw, key, now, false)
}

// VerifyInstalled keeps an already installed signed UI bundle usable after
// its release manifest expires. The signature and every artifact field remain
// verified; expiration applies to discovering new updates, not local startup.
func VerifyInstalled(raw []byte, key ed25519.PublicKey) (VerifiedManifest, error) {
	return verifyEnvelope(raw, key, time.Time{}, true)
}

func verifyEnvelope(raw []byte, key ed25519.PublicKey, now time.Time, installed bool) (VerifiedManifest, error) {
	var out VerifiedManifest
	if len(raw) == 0 || len(raw) > MaxManifest {
		return out, errors.New("更新清单大小无效")
	}
	if len(key) != ed25519.PublicKeySize {
		return out, errors.New("尚未配置更新验签公钥")
	}
	var envelope signedEnvelope
	if err := json.Unmarshal(raw, &envelope); err != nil || len(envelope.Payload) == 0 {
		return out, errors.New("更新清单格式无效")
	}
	sig, err := base64.StdEncoding.DecodeString(envelope.Signature)
	if err != nil || !ed25519.Verify(key, envelope.Payload, sig) {
		return out, errors.New("更新清单签名验证失败")
	}
	if err := json.Unmarshal(envelope.Payload, &out.Manifest); err != nil {
		return out, errors.New("更新清单内容无效")
	}
	validateAt := now
	if installed {
		validateAt = time.Unix(out.Manifest.IssuedAt, 0)
	}
	if err := out.Manifest.Validate(validateAt); err != nil {
		return out, err
	}
	out.Envelope = append([]byte(nil), raw...)
	digest := sha256.Sum256(envelope.Payload)
	out.Digest = hex.EncodeToString(digest[:])
	return out, nil
}

func (m Manifest) Validate(now time.Time) error {
	return m.ValidateFor(now, runtime.GOOS, runtime.GOARCH)
}

func (m Manifest) ValidateFor(now time.Time, goos, goarch string) error {
	if m.Channel != "stable" {
		return errors.New("更新产品或发布通道不匹配")
	}
	if m.Product != ProductID {
		return errors.New("更新产品或发布通道不匹配")
	}
	if !versionPattern.MatchString(m.Version) || m.Sequence == 0 {
		return errors.New("更新版本信息无效")
	}
	if goos == "" || goarch == "" || m.Platform != goos || m.Arch != goarch {
		return errPlatformMismatch
	}
	if !isAllowedAssetForPlatform(m.Asset, m.Platform, m.Arch) || m.Size <= 0 || m.Size > MaxAsset || m.ChunkSize != ChunkSize {
		return errors.New("更新文件规格无效")
	}
	if !validHash(m.SHA256) {
		return errors.New("更新文件哈希无效")
	}
	wantChunks := int((m.Size + m.ChunkSize - 1) / m.ChunkSize)
	if wantChunks == 0 || wantChunks != len(m.Chunks) || wantChunks > int(MaxAsset/ChunkSize)+1 {
		return errors.New("更新分块清单无效")
	}
	for _, hash := range m.Chunks {
		if !validHash(hash) {
			return errors.New("更新分块哈希无效")
		}
	}
	if m.IssuedAt <= 0 || m.ExpiresAt <= m.IssuedAt || m.IssuedAt > now.Add(24*time.Hour).Unix() {
		return errors.New("更新清单时间无效")
	}
	if now.Unix() >= m.ExpiresAt {
		return errors.New("更新清单已过期")
	}
	if len(m.Notes) > 16*1024 {
		return errors.New("更新说明过长")
	}
	return nil
}

func Sign(m Manifest, key ed25519.PrivateKey) ([]byte, error) {
	if len(key) != ed25519.PrivateKeySize {
		return nil, errors.New("更新签名私钥无效")
	}
	if err := m.ValidateFor(time.Unix(m.IssuedAt, 0), m.Platform, m.Arch); err != nil {
		return nil, err
	}
	payload, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	sig := ed25519.Sign(key, payload)
	return json.Marshal(signedEnvelope{Payload: payload, Signature: base64.StdEncoding.EncodeToString(sig)})
}

func BuildManifest(assetPath, version string, sequence uint64, notes string, issuedAt, expiresAt time.Time) (Manifest, error) {
	return BuildManifestFor(ProductID, AssetName, assetPath, version, sequence, notes, issuedAt, expiresAt)
}

func BuildManifestFor(product, assetName, assetPath, version string, sequence uint64, notes string, issuedAt, expiresAt time.Time) (Manifest, error) {
	return BuildManifestForTarget(product, assetName, assetPath, version, sequence, notes, runtime.GOOS, runtime.GOARCH, issuedAt, expiresAt)
}

func BuildManifestForTarget(product, assetName, assetPath, version string, sequence uint64, notes, goos, goarch string, issuedAt, expiresAt time.Time) (Manifest, error) {
	var m Manifest
	if goos == "" {
		goos = runtime.GOOS
	}
	if goarch == "" {
		goarch = runtime.GOARCH
	}
	if product != ProductID || !isAllowedAssetForPlatform(assetName, goos, goarch) {
		return m, errors.New("更新产品或文件名无效")
	}
	if !versionPattern.MatchString(version) || sequence == 0 {
		return m, errors.New("版本号或发布序号无效")
	}
	f, err := os.Open(assetPath)
	if err != nil {
		return m, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return m, err
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > MaxAsset {
		return m, errors.New("更新文件大小无效")
	}
	full := sha256.New()
	chunks := make([]string, 0, (info.Size()+ChunkSize-1)/ChunkSize)
	buf := make([]byte, ChunkSize)
	for {
		n, readErr := io.ReadFull(f, buf)
		if n > 0 {
			part := buf[:n]
			_, _ = full.Write(part)
			sum := sha256.Sum256(part)
			chunks = append(chunks, hex.EncodeToString(sum[:]))
		}
		if readErr == io.EOF || readErr == io.ErrUnexpectedEOF {
			break
		}
		if readErr != nil {
			return m, readErr
		}
	}
	m = Manifest{Product: product, Channel: "stable", Version: strings.TrimPrefix(version, "v"), Sequence: sequence, Platform: goos, Arch: goarch, Asset: assetName, Size: info.Size(), SHA256: hex.EncodeToString(full.Sum(nil)), ChunkSize: ChunkSize, Chunks: chunks, IssuedAt: issuedAt.Unix(), ExpiresAt: expiresAt.Unix(), Notes: notes}
	return m, m.ValidateFor(issuedAt, goos, goarch)
}

func validHash(value string) bool {
	if len(value) != sha256.Size*2 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func chunkLength(m Manifest, index int) (int64, error) {
	if index < 0 || index >= len(m.Chunks) {
		return 0, errors.New("更新分块序号无效")
	}
	start := int64(index) * m.ChunkSize
	return min(m.ChunkSize, m.Size-start), nil
}
