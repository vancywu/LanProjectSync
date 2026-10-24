package main

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"lanprojectsync/internal/engine"
	"lanprojectsync/internal/updater"
)

const maxFrontendFiles = 30000
const maxFrontendBytes = int64(256 << 20)
const maxFrontendFileBytes = int64(64 << 20)

var frontendDigestPattern = regexp.MustCompile(`^[a-fA-F0-9]{64}$`)
var reservedFrontendNames = func() map[string]bool {
	names := map[string]bool{"CON": true, "PRN": true, "AUX": true, "NUL": true, "CONIN$": true, "CONOUT$": true}
	for i := 1; i <= 9; i++ {
		names[fmt.Sprintf("COM%d", i)] = true
		names[fmt.Sprintf("LPT%d", i)] = true
	}
	return names
}()

type frontendAssetFS struct {
	mu   sync.RWMutex
	base fs.FS
	root string
}

type frontendActivation struct {
	Digest   string `json:"digest"`
	Version  string `json:"version"`
	Sequence uint64 `json:"sequence"`
	Manifest string `json:"manifest"`
}

func newFrontendAssetFS(base fs.FS) *frontendAssetFS { return &frontendAssetFS{base: base} }

func (a *frontendAssetFS) SetRoot(root string) error {
	if root != "" {
		info, err := os.Lstat(filepath.Join(root, "index.html"))
		if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
			return errors.New("界面资源目录无效")
		}
		root, err = filepath.Abs(root)
		if err != nil {
			return err
		}
	}
	a.mu.Lock()
	a.root = root
	a.mu.Unlock()
	return nil
}

func (a *frontendAssetFS) Open(name string) (fs.File, error) {
	if !fs.ValidPath(name) || strings.ContainsAny(name, `:\`) {
		return nil, fs.ErrInvalid
	}
	a.mu.RLock()
	root := a.root
	a.mu.RUnlock()
	if root != "" {
		local := root
		safe := true
		for _, part := range strings.Split(name, "/") {
			local = filepath.Join(local, part)
			info, err := os.Lstat(local)
			if err != nil || info.Mode()&os.ModeSymlink != 0 {
				safe = false
				break
			}
		}
		if safe {
			if info, err := os.Stat(local); err == nil && info.Mode().IsRegular() {
				return os.Open(local)
			}
		}
	}
	return a.base.Open(name)
}

func unpackFrontendArchive(archivePath, dataRoot, digest string) (string, error) {
	if !frontendDigestPattern.MatchString(digest) {
		return "", errors.New("界面包校验标识无效")
	}
	frontendRoot := filepath.Join(dataRoot, "frontend")
	releaseRoot := filepath.Join(frontendRoot, "releases", strings.ToLower(digest))
	if ok, _ := validFrontendRoot(releaseRoot); ok && frontendDirectoryMatches(releaseRoot, archivePath) {
		return releaseRoot, nil
	}
	if err := os.MkdirAll(filepath.Join(frontendRoot, "releases"), 0700); err != nil {
		return "", err
	}
	staging := filepath.Join(frontendRoot, ".staging-"+strings.ToLower(digest))
	if err := os.RemoveAll(staging); err != nil {
		return "", err
	}
	if err := os.MkdirAll(staging, 0700); err != nil {
		return "", err
	}
	success := false
	defer func() {
		if !success {
			_ = os.RemoveAll(staging)
		}
	}()
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return "", err
	}
	defer zr.Close()
	if len(zr.File) == 0 || len(zr.File) > maxFrontendFiles {
		return "", errors.New("界面包文件数量超出限制")
	}
	seen := make(map[string]struct{}, len(zr.File))
	var total int64
	for _, entry := range zr.File {
		name := entry.Name
		isDir := entry.FileInfo().IsDir()
		trimmed := name
		if isDir {
			trimmed = strings.TrimSuffix(trimmed, "/")
		}
		if trimmed == "" || strings.ContainsAny(name, `:\`) || strings.HasPrefix(name, "/") || path.Clean(trimmed) != trimmed || !validFrontendArchivePath(trimmed) {
			return "", errors.New("界面包包含非法路径")
		}
		clean := path.Clean(trimmed)
		if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || !fs.ValidPath(clean) {
			return "", errors.New("界面包包含非法路径")
		}
		key := strings.ToLower(clean)
		if _, duplicate := seen[key]; duplicate {
			return "", errors.New("界面包包含重复路径")
		}
		seen[key] = struct{}{}
		if entry.Mode()&os.ModeSymlink != 0 || !(entry.FileInfo().IsDir() || entry.Mode().IsRegular()) {
			return "", errors.New("界面包包含不支持的文件类型")
		}
		if isDir {
			if err := os.MkdirAll(filepath.Join(staging, filepath.FromSlash(clean)), 0700); err != nil {
				return "", err
			}
			continue
		}
		size := int64(entry.UncompressedSize64)
		if size < 0 || size > maxFrontendFileBytes || total+size > maxFrontendBytes {
			return "", errors.New("界面包解压大小超出限制")
		}
		total += size
		target := filepath.Join(staging, filepath.FromSlash(clean))
		if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			return "", err
		}
		source, err := entry.Open()
		if err != nil {
			return "", err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			source.Close()
			return "", err
		}
		written, copyErr := io.Copy(out, io.LimitReader(source, size+1))
		closeSourceErr := source.Close()
		closeOutErr := out.Close()
		if copyErr != nil {
			return "", copyErr
		}
		if closeSourceErr != nil {
			return "", closeSourceErr
		}
		if closeOutErr != nil {
			return "", closeOutErr
		}
		if written != size {
			return "", fmt.Errorf("界面文件长度不匹配：%s", clean)
		}
	}
	if ok, _ := validFrontendRoot(staging); !ok {
		return "", errors.New("界面包缺少入口文件")
	}
	if err := os.RemoveAll(releaseRoot); err != nil {
		return "", err
	}
	if err := os.Rename(staging, releaseRoot); err != nil {
		return "", err
	}
	success = true
	return releaseRoot, nil
}

func frontendDirectoryMatches(root, archivePath string) bool {
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return false
	}
	defer zr.Close()
	if len(zr.File) == 0 || len(zr.File) > maxFrontendFiles {
		return false
	}
	expected := make(map[string]string, len(zr.File))
	var total int64
	for _, entry := range zr.File {
		if entry.FileInfo().IsDir() {
			continue
		}
		name := entry.Name
		if strings.ContainsAny(name, `:\`) || strings.HasPrefix(name, "/") || path.Clean(name) != name || !validFrontendArchivePath(name) || entry.Mode()&os.ModeSymlink != 0 || !entry.Mode().IsRegular() {
			return false
		}
		size := int64(entry.UncompressedSize64)
		if size < 0 || size > maxFrontendFileBytes || total+size > maxFrontendBytes {
			return false
		}
		total += size
		key := strings.ToLower(name)
		if _, exists := expected[key]; exists {
			return false
		}
		reader, err := entry.Open()
		if err != nil {
			return false
		}
		h := sha256.New()
		written, copyErr := io.Copy(h, io.LimitReader(reader, size+1))
		closeErr := reader.Close()
		if copyErr != nil || closeErr != nil || written != size {
			return false
		}
		expected[key] = hex.EncodeToString(h.Sum(nil))
	}
	if _, ok := expected["index.html"]; !ok {
		return false
	}
	count := 0
	err = filepath.WalkDir(root, func(file string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if file == root {
			return nil
		}
		info, err := os.Lstat(file)
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			return errors.New("界面目录含有不安全的文件")
		}
		if info.IsDir() {
			return nil
		}
		if !info.Mode().IsRegular() {
			return errors.New("界面目录含有不支持的文件")
		}
		relative, err := filepath.Rel(root, file)
		if err != nil {
			return err
		}
		key := strings.ToLower(filepath.ToSlash(relative))
		wanted, ok := expected[key]
		if !ok || info.Size() < 0 || info.Size() > maxFrontendFileBytes {
			return errors.New("界面目录内容与签名包不一致")
		}
		f, err := os.Open(file)
		if err != nil {
			return err
		}
		h := sha256.New()
		_, copyErr := io.Copy(h, io.LimitReader(f, maxFrontendFileBytes+1))
		closeErr := f.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
		if !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), wanted) {
			return errors.New("界面目录内容与签名包不一致")
		}
		delete(expected, key)
		count++
		return nil
	})
	return err == nil && count > 0 && len(expected) == 0
}

func validFrontendArchivePath(name string) bool {
	for _, segment := range strings.Split(name, "/") {
		if segment == "" || strings.ContainsAny(segment, "<>\"|?*") || strings.HasSuffix(segment, ".") || strings.HasSuffix(segment, " ") {
			return false
		}
		stem := strings.ToUpper(strings.SplitN(segment, ".", 2)[0])
		if reservedFrontendNames[stem] {
			return false
		}
	}
	return true
}

func validFrontendRoot(root string) (bool, error) {
	info, err := os.Lstat(filepath.Join(root, "index.html"))
	if err != nil {
		return false, err
	}
	return info.Mode().IsRegular() && info.Mode()&os.ModeSymlink == 0, nil
}

func loadFrontendActivation(dataRoot, publicKey string, embeddedVersion, embeddedSequence string, assets *frontendAssetFS) (string, string, bool) {
	version, sequence := embeddedVersion, embeddedSequence
	rawKey, err := base64.StdEncoding.DecodeString(publicKey)
	if err != nil {
		return version, sequence, false
	}
	key, err := updater.ParsePublicKey(rawKey)
	if err != nil {
		return version, sequence, false
	}
	activationPath := filepath.Join(dataRoot, "frontend", "current.json")
	raw, err := os.ReadFile(activationPath)
	if err != nil {
		return version, sequence, false
	}
	var active frontendActivation
	if json.Unmarshal(raw, &active) != nil || !frontendDigestPattern.MatchString(active.Digest) || active.Version == "" || active.Sequence == 0 {
		return version, sequence, false
	}
	envelope, err := base64.StdEncoding.DecodeString(active.Manifest)
	if err != nil {
		return version, sequence, false
	}
	verified, err := updater.VerifyInstalled(envelope, key)
	if err != nil || verified.Manifest.Product != updater.FrontendProductID || verified.Digest != strings.ToLower(active.Digest) || verified.Manifest.Version != active.Version || verified.Manifest.Sequence != active.Sequence {
		return version, sequence, false
	}
	root := filepath.Join(dataRoot, "frontend", "releases", strings.ToLower(active.Digest))
	archivePaths := []string{
		filepath.Join(dataRoot, "frontend", "bundles", verified.Digest+"-"+updater.FrontendAssetName),
		filepath.Join(dataRoot, updater.FrontendProductID+"-updates", verified.Digest+"-"+updater.FrontendAssetName),
	}
	if exe, err := os.Executable(); err == nil {
		archivePaths = append(archivePaths, filepath.Join(filepath.Dir(exe), updater.FrontendAssetName))
	}
	archivePath := ""
	for _, candidate := range archivePaths {
		if frontendArchiveMatches(candidate, verified.Manifest.SHA256) {
			archivePath = candidate
			break
		}
	}
	if archivePath == "" {
		return version, sequence, false
	}
	root, err = unpackFrontendArchive(archivePath, dataRoot, verified.Digest)
	if err != nil || assets.SetRoot(root) != nil {
		return version, sequence, false
	}
	return active.Version, strconv.FormatUint(active.Sequence, 10), true
}

func frontendArchiveMatches(file, expected string) bool {
	f, err := os.Open(file)
	if err != nil {
		return false
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return false
	}
	return strings.EqualFold(hex.EncodeToString(h.Sum(nil)), expected)
}

func persistFrontendArchive(source, dataRoot, digest, expectedHash string) (string, error) {
	if !frontendDigestPattern.MatchString(digest) {
		return "", errors.New("界面包校验标识无效")
	}
	dir := filepath.Join(dataRoot, "frontend", "bundles")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	destination := filepath.Join(dir, strings.ToLower(digest)+"-"+updater.FrontendAssetName)
	if frontendArchiveMatches(destination, expectedHash) {
		return destination, nil
	}
	temporary := destination + ".partial"
	_ = os.Remove(temporary)
	in, err := os.Open(source)
	if err != nil {
		return "", err
	}
	defer in.Close()
	out, err := os.OpenFile(temporary, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", err
	}
	written, copyErr := io.Copy(out, io.LimitReader(in, updater.MaxAsset+1))
	syncErr := out.Sync()
	closeErr := out.Close()
	if copyErr != nil {
		_ = os.Remove(temporary)
		return "", copyErr
	}
	if syncErr != nil {
		_ = os.Remove(temporary)
		return "", syncErr
	}
	if closeErr != nil {
		_ = os.Remove(temporary)
		return "", closeErr
	}
	if written <= 0 || written > updater.MaxAsset || !frontendArchiveMatches(temporary, expectedHash) {
		_ = os.Remove(temporary)
		return "", errors.New("界面包完整性校验失败")
	}
	_ = os.Remove(destination)
	if err := os.Rename(temporary, destination); err != nil {
		_ = os.Remove(temporary)
		return "", err
	}
	return destination, nil
}

func saveFrontendActivation(dataRoot string, manifest updater.VerifiedManifest) error {
	if manifest.Manifest.Product != updater.FrontendProductID || manifest.Digest == "" || manifest.Manifest.Version == "" || manifest.Manifest.Sequence == 0 {
		return errors.New("界面更新清单无效")
	}
	active := frontendActivation{
		Digest: strings.ToLower(manifest.Digest), Version: manifest.Manifest.Version,
		Sequence: manifest.Manifest.Sequence, Manifest: base64.StdEncoding.EncodeToString(manifest.Envelope),
	}
	return engine.AtomicJSON(filepath.Join(dataRoot, "frontend", "current.json"), active)
}
