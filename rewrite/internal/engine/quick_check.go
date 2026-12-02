package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

func CurrentMetadataAt(root *os.Root, name string) (*Entry, error) {
	local, err := RootSafe(root, name)
	if err != nil {
		return nil, err
	}
	info, err := root.Lstat(local)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 || linked(filepath.Join(root.Name(), local), info) {
		return nil, fmt.Errorf("拒绝访问链接：%s", name)
	}
	if info.IsDir() {
		return &Entry{Kind: "dir"}, nil
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("不支持的文件类型：%s", name)
	}
	return &Entry{Kind: "file", Size: info.Size(), MTime: manifestMTime(info.ModTime())}, nil
}

// CurrentMetadataFastAt is for paths that have already been validated by the
// approved plan and are accessed through a pinned os.Root. It skips the
// per-component parent Lstat walk performed by RootSafe; os.Root still keeps
// the lookup inside the project tree.
func CurrentMetadataFastAt(root *os.Root, name string) (*Entry, error) {
	local, err := RootName(name)
	if err != nil {
		return nil, err
	}
	info, err := root.Lstat(local)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 || linked(filepath.Join(root.Name(), local), info) {
		return nil, fmt.Errorf("拒绝访问链接：%s", name)
	}
	if info.IsDir() {
		return &Entry{Kind: "dir"}, nil
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("不支持的文件类型：%s", name)
	}
	return &Entry{Kind: "file", Size: info.Size(), MTime: manifestMTime(info.ModTime())}, nil
}

// Hash the exact bytes being backed up instead of rereading a large backup.
func copyBackupDigest(ctx context.Context, source, target *os.Root, name string, expected *Entry) (string, error) {
	local, err := RootSafe(source, name)
	if err != nil {
		return "", err
	}
	f, err := source.Open(local)
	if err != nil {
		return "", err
	}
	defer f.Close()
	initial, err := f.Stat()
	if err != nil || !initial.Mode().IsRegular() || initial.Size() != expected.Size || !matchesManifestMTime(initial.ModTime(), expected.MTime) {
		return "", fmt.Errorf("备份文件无效：%s", name)
	}
	identity := identityFile(f)
	hash := sha256.New()
	if err := RootWrite(ctx, target, name, io.TeeReader(&contextReader{ctx: ctx, r: f}, hash), 0600|(initial.Mode().Perm()&0111)); err != nil {
		return "", err
	}
	if err := checkTransferSource(source, f, local, initial, identity, name); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// Bind every downloaded range to the same file identity/change time captured on its first read.
// Authenticated chunks alone would not detect mixed versions of a live file.
func (s *Service) checkQuickSource(job *Job, root *os.Root, file *os.File, name string) error {
	info, err := file.Stat()
	if err != nil {
		return err
	}
	current, err := root.Lstat(filepath.FromSlash(name))
	if err != nil || !os.SameFile(info, current) || !info.Mode().IsRegular() || linked(filepath.Join(root.Name(), filepath.FromSlash(name)), current) {
		return fmt.Errorf("发送文件已变化：%s", name)
	}
	return s.rememberQuickSource(job, name, info, identityFile(file))
}

func (s *Service) rememberQuickSource(job *Job, name string, info os.FileInfo, identity string) error {
	stamp := fmt.Sprintf("%d|%d|%s", info.Size(), info.ModTime().UnixNano(), identity)
	s.Mu.Lock()
	defer s.Mu.Unlock()
	expected := job.Copy[name]
	if expected == nil || info.Size() != expected.Size || !matchesManifestMTime(info.ModTime(), expected.MTime) {
		return fmt.Errorf("发送文件已变化：%s", name)
	}
	if job.SourceStamps == nil {
		job.SourceStamps = map[string]string{}
	}
	previous, exists := job.SourceStamps[name]
	if exists && stamp != previous {
		return fmt.Errorf("发送文件已变化：%s", name)
	}
	if !exists {
		job.SourceStamps[name] = stamp
	}
	return nil
}
