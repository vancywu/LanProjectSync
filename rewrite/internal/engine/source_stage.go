package engine

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// StageSourceCopy freezes a project by copying its entire tree into a private
// directory under stagingRoot. The returned snapshot's Root points at that copy;
// files written to the live project afterwards are invisible through it. This
// costs one full copy up front. Files that change while being copied cause the
// staging operation to fail rather than producing a torn file.
func StageSourceCopy(ctx context.Context, projectPath, stagingRoot string) (*VSSSnapshot, error) {
	abs, err := filepath.Abs(projectPath)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("项目路径不是目录：%s", abs)
	}
	sourceRoot, err := OpenSafeRoot(abs)
	if err != nil {
		return nil, err
	}
	defer sourceRoot.Close()
	id := ID()
	if !validSnapshotID(id) {
		return nil, fmt.Errorf("无法生成有效的快照编号")
	}
	if err := os.MkdirAll(stagingRoot, 0o700); err != nil {
		return nil, err
	}
	if info, statErr := os.Lstat(stagingRoot); statErr != nil || !info.IsDir() || linked(stagingRoot, info) {
		if statErr != nil {
			return nil, statErr
		}
		return nil, fmt.Errorf("快照暂存目录无效")
	}
	dest := filepath.Join(stagingRoot, id)
	if err := os.Mkdir(dest, 0o700); err != nil {
		return nil, err
	}
	snapshot := &VSSSnapshot{
		SchemaVersion: SnapshotSchemaVersion,
		ID:            id,
		Kind:          SnapshotKindStaged,
		Project:       abs,
		Root:          dest,
		Created:       float64(time.Now().UnixNano()) / 1e9,
	}
	if err := stageCopyTree(ctx, sourceRoot, dest); err != nil {
		_ = os.RemoveAll(dest)
		return nil, err
	}
	return snapshot, nil
}

// CreateConsistentSource returns a frozen view of projectPath by cloning it
// into a staging directory. The clone is a full recursive copy that works on any
// path type (local, UNC, mapped drive) without elevation. The resulting snapshot's
// Root can be scanned and served like any other root; DeleteSnapshot removes it.
func CreateConsistentSource(ctx context.Context, projectPath, stagingRoot string) (*VSSSnapshot, error) {
	abs, err := filepath.Abs(projectPath)
	if err != nil {
		return nil, err
	}
	return StageSourceCopy(ctx, abs, stagingRoot)
}

// DeleteSnapshot removes a staged consistency source from disk. Legacy "vss"
// records carried over from previous versions are silently dropped: their shadow
// copies can no longer be managed without elevation and will self-expire via the
// Windows shadow-copy retention policy.
func DeleteSnapshot(ctx context.Context, snapshot *VSSSnapshot, stagingRoot string) error {
	if snapshot == nil {
		return nil
	}
	if snapshot.Kind == SnapshotKindStaged {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := ValidateStagedSnapshot(snapshot, stagingRoot); err != nil {
			return err
		}
		return os.RemoveAll(snapshot.Root)
	}
	// Legacy VSS record: nothing to clean up locally.
	return nil
}

// copyTree mirrors regular files and directories into dst. Symbolic links,
// junctions, and other reparse points are skipped exactly like the normal
// project scanner, so a snapshot cannot escape the selected project root.
func stageCopyTree(ctx context.Context, src *os.Root, dst string) error {
	return copyNode(ctx, src, ".", dst, map[string]bool{})
}

func copyNode(ctx context.Context, root *os.Root, src, dst string, visited map[string]bool) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
	}
	info, err := root.Lstat(src)
	if err != nil {
		return err
	}
	mode := info.Mode()
	if src != "." && (mode&os.ModeSymlink != 0 || linked(filepath.Join(root.Name(), src), info)) {
		return nil
	}
	switch {
	case mode.IsDir():
		if visited[src] {
			return nil
		}
		visited[src] = true
		defer delete(visited, src)
		if err := os.MkdirAll(dst, 0o700); err != nil {
			return err
		}
		dir, readErr := root.Open(src)
		if readErr != nil {
			return readErr
		}
		dirInfo, statErr := dir.Stat()
		currentInfo, currentErr := root.Lstat(src)
		if statErr != nil || currentErr != nil || !dirInfo.IsDir() || !currentInfo.IsDir() ||
			currentInfo.Mode()&os.ModeSymlink != 0 || linked(filepath.Join(root.Name(), src), currentInfo) || !os.SameFile(dirInfo, currentInfo) {
			_ = dir.Close()
			if statErr != nil {
				return statErr
			}
			if currentErr != nil {
				return currentErr
			}
			return fmt.Errorf("目录在创建暂存副本时发生变化：%s", filepath.Base(src))
		}
		for {
			entries, readErr := dir.ReadDir(256)
			for _, entry := range entries {
				childSrc := entry.Name()
				if src != "." {
					childSrc = filepath.Join(src, entry.Name())
				}
				if _, pathErr := Relative(filepath.ToSlash(childSrc)); pathErr != nil {
					continue
				}
				childDst := filepath.Join(dst, entry.Name())
				if err := copyNode(ctx, root, childSrc, childDst, visited); err != nil {
					_ = dir.Close()
					return err
				}
			}
			if readErr == io.EOF {
				break
			}
			if readErr != nil {
				_ = dir.Close()
				return readErr
			}
		}
		return dir.Close()
	case mode.IsRegular():
		return copyFileContents(ctx, root, src, dst)
	default:
		// Sockets, devices and other special files are not transferable; skip.
		return nil
	}
}

func copyFileContents(ctx context.Context, root *os.Root, src, dst string) error {
	in, err := root.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	before, err := in.Stat()
	if err != nil {
		return err
	}
	if !before.Mode().IsRegular() {
		return nil
	}
	linkInfo, err := root.Lstat(src)
	if err != nil || !linkInfo.Mode().IsRegular() || linkInfo.Mode()&os.ModeSymlink != 0 || linked(filepath.Join(root.Name(), src), linkInfo) || !os.SameFile(before, linkInfo) {
		if err != nil {
			return err
		}
		return fmt.Errorf("文件在创建快照时发生变化：%s", filepath.Base(src))
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	removePartial := true
	defer func() {
		_ = out.Close()
		if removePartial {
			_ = os.Remove(dst)
		}
	}()
	reader := &contextReader{ctx: ctx, r: in}
	if _, err := io.Copy(out, reader); err != nil {
		return err
	}
	if err := out.Sync(); err != nil {
		return err
	}
	after, err := in.Stat()
	if err != nil {
		return err
	}
	finalInfo, finalErr := root.Lstat(src)
	if finalErr != nil {
		return finalErr
	}
	if !finalInfo.Mode().IsRegular() || finalInfo.Mode()&os.ModeSymlink != 0 || linked(filepath.Join(root.Name(), src), finalInfo) ||
		before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) || before.Mode() != after.Mode() || !os.SameFile(after, finalInfo) {
		return fmt.Errorf("文件在创建快照时发生变化：%s", filepath.Base(src))
	}
	if err := out.Close(); err != nil {
		return err
	}
	if err := os.Chtimes(dst, before.ModTime(), before.ModTime()); err != nil {
		return err
	}
	removePartial = false
	return nil
}

func validSnapshotID(id string) bool {
	if len(id) != 32 || strings.Trim(id, "0123456789abcdef") != "" {
		return false
	}
	return true
}

// ValidateStagedSnapshot confines persisted snapshot paths to one direct child
// of the application's trusted staging directory. The record itself is stored
// locally and must never be trusted as a deletion or file-serving path.
func ValidateStagedSnapshot(snapshot *VSSSnapshot, stagingRoot string) error {
	if snapshot == nil || snapshot.Kind != SnapshotKindStaged || !validSnapshotID(snapshot.ID) {
		return fmt.Errorf("暂存快照记录无效")
	}
	base, err := filepath.Abs(stagingRoot)
	if err != nil {
		return err
	}
	root, err := filepath.Abs(snapshot.Root)
	if err != nil {
		return err
	}
	expected := filepath.Join(base, snapshot.ID)
	if !strings.EqualFold(filepath.Clean(root), filepath.Clean(expected)) {
		return fmt.Errorf("暂存快照路径超出应用目录")
	}
	baseInfo, err := os.Lstat(base)
	if err != nil {
		return err
	}
	if !baseInfo.IsDir() || linked(base, baseInfo) {
		return fmt.Errorf("暂存快照目录无效")
	}
	info, err := os.Lstat(root)
	if err != nil {
		return err
	}
	if !info.IsDir() || linked(root, info) {
		return fmt.Errorf("暂存快照根目录无效")
	}
	return nil
}
