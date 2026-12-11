package engine

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// FileStore is the single write path for direct file content (the editor and
// the file workspace). The project synchronizer uses commitStaged, the same
// low-level swap, after its own journal/backup bookkeeping.
//
// It stages content next to the target, verifies the digest and the caller's
// optimistic-concurrency check, preserves the target ACL, and only then swaps
// the staged file into place. That is the same sequence the sync apply path
// uses for received files.
//
// Callers must keep the target inside the store root. The store rejects
// symlinks through RootSafe; the swap itself uses absolute paths because the
// staging file may live under a different os.Root (for example the sync
// transfer stage), but every path is validated before it is used.
type FileStore struct {
	root *os.Root
}

func OpenFileStore(root string) (*FileStore, error) {
	r, err := OpenSafeRoot(root)
	if err != nil {
		return nil, err
	}
	return &FileStore{root: r}, nil
}

func (s *FileStore) Close() {
	if s != nil && s.root != nil {
		_ = s.root.Close()
	}
}

// AtomicOptions controls a staged replacement. PreserveACL is deliberately
// explicit: a caller that appends to a special file should opt out.
type AtomicOptions struct {
	Mode         os.FileMode
	Overwrite    bool
	PreserveACL  bool
	ExpectedHash string
	ReplaceHash  string
	MaxBytes     int64
	Verify       func(sha string) error
}

type WriteResult struct {
	Size     int64    `json:"size"`
	SHA      string   `json:"sha256"`
	Modified *float64 `json:"modified,omitempty"`
}

var (
	ErrFileExists     = errors.New("目标文件已存在")
	ErrFileChanged    = errors.New("文件已被修改，请重新打开后再保存")
	ErrDigestMismatch = errors.New("内容校验失败")
	ErrFileTooLarge   = errors.New("文件超过大小上限")
)

// AtomicFile stages one target file. Content is hashed as it is written, so
// uploads and downloads never need a second full read to verify the body.
type AtomicFile struct {
	root      *os.Root
	name      string
	temp      string
	file      *os.File
	hash      hash.Hash
	size      int64
	opts      AtomicOptions
	closed    bool
	committed bool
}

func (s *FileStore) Create(name string, opts AtomicOptions) (*AtomicFile, error) {
	name = filepath.ToSlash(name)
	if name == "" {
		return nil, fmt.Errorf("文件名为空")
	}
	if InternalPath(name) {
		return nil, fmt.Errorf("内部文件不可写入")
	}
	local, err := RootSafe(s.root, name)
	if err != nil {
		return nil, err
	}
	mode := opts.Mode
	if mode == 0 {
		mode = 0600
	}
	if info, statErr := s.root.Lstat(local); statErr == nil {
		if info.IsDir() {
			return nil, fmt.Errorf("目标是目录")
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("拒绝访问链接")
		}
		if !opts.Overwrite {
			return nil, ErrFileExists
		}
	} else if !os.IsNotExist(statErr) {
		return nil, statErr
	}
	dir := filepath.Dir(local)
	temp := filepath.Join(dir, ".lps-stage-"+ID())
	var file *os.File
	if err := asUser(func() error {
		if dir != "." {
			if mkdirErr := s.root.MkdirAll(dir, 0700); mkdirErr != nil {
				return mkdirErr
			}
		}
		opened, openErr := s.root.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
		if openErr != nil {
			return openErr
		}
		if mode&0111 != 0 {
			_ = opened.Chmod(mode)
		}
		file = opened
		return nil
	}); err != nil {
		return nil, err
	}
	return &AtomicFile{
		root: s.root, name: name, temp: temp,
		file: file, hash: sha256.New(), opts: opts,
	}, nil
}

func (a *AtomicFile) Write(p []byte) (int, error) {
	if a.closed || a.file == nil {
		return 0, fmt.Errorf("暂存文件已关闭")
	}
	if a.opts.MaxBytes > 0 && a.size+int64(len(p)) > a.opts.MaxBytes {
		return 0, ErrFileTooLarge
	}
	n, err := a.file.Write(p)
	if n > 0 {
		_, _ = a.hash.Write(p[:n])
		a.size += int64(n)
	}
	return n, err
}

// CopyFrom streams a reader into the stage and enforces MaxBytes without
// buffering the whole file in memory.
func (a *AtomicFile) CopyFrom(ctx context.Context, r io.Reader) (int64, error) {
	if a.closed || a.file == nil {
		return 0, fmt.Errorf("暂存文件已关闭")
	}
	buffer := copyBuffers.Get().(*[]byte)
	defer copyBuffers.Put(buffer)
	buf := *buffer
	start := a.size
	for {
		if err := ContextError(ctx); err != nil {
			return a.size - start, err
		}
		n, readErr := r.Read(buf)
		if n > 0 {
			if a.opts.MaxBytes > 0 && a.size+int64(n) > a.opts.MaxBytes {
				return a.size - start, ErrFileTooLarge
			}
			written, writeErr := a.file.Write(buf[:n])
			if written > 0 {
				_, _ = a.hash.Write(buf[:written])
				a.size += int64(written)
			}
			if writeErr != nil {
				return a.size - start, writeErr
			}
			if written != n {
				return a.size - start, io.ErrShortWrite
			}
		}
		if readErr == io.EOF {
			return a.size - start, nil
		}
		if readErr != nil {
			return a.size - start, readErr
		}
	}
}

// Commit verifies and publishes the staged file. On any error the old target
// is restored by commitStaged and the stage is removed.
func (a *AtomicFile) Commit() (WriteResult, error) {
	if a.committed {
		return WriteResult{}, fmt.Errorf("文件已经提交")
	}
	if a.closed || a.file == nil {
		return WriteResult{}, fmt.Errorf("暂存文件已关闭")
	}
	if err := a.file.Sync(); err != nil {
		a.Abort()
		return WriteResult{}, err
	}
	if err := a.file.Close(); err != nil {
		a.file = nil
		a.closed = true
		a.Abort()
		return WriteResult{}, err
	}
	a.file = nil
	a.closed = true
	sum := hex.EncodeToString(a.hash.Sum(nil))
	result := WriteResult{Size: a.size, SHA: sum}
	if a.opts.ExpectedHash != "" && !strings.EqualFold(sum, a.opts.ExpectedHash) {
		a.Abort()
		return WriteResult{}, ErrDigestMismatch
	}
	if a.opts.ReplaceHash != "" {
		current, err := RootHash(context.Background(), a.root, a.name)
		if err != nil || !strings.EqualFold(current, a.opts.ReplaceHash) {
			a.Abort()
			return WriteResult{}, ErrFileChanged
		}
	}
	if a.opts.Verify != nil {
		if err := a.opts.Verify(sum); err != nil {
			a.Abort()
			return WriteResult{}, err
		}
	}
	local, err := RootSafe(a.root, a.name)
	if err != nil {
		a.Abort()
		return WriteResult{}, err
	}
	if info, statErr := a.root.Lstat(local); statErr == nil {
		if info.IsDir() {
			a.Abort()
			return WriteResult{}, fmt.Errorf("目标是目录")
		}
		if info.Mode()&os.ModeSymlink != 0 {
			a.Abort()
			return WriteResult{}, fmt.Errorf("拒绝访问链接")
		}
		if !a.opts.Overwrite {
			a.Abort()
			return WriteResult{}, ErrFileExists
		}
	} else if !os.IsNotExist(statErr) {
		a.Abort()
		return WriteResult{}, statErr
	}
	old := filepath.Join(filepath.Dir(a.temp), ".lps-old-"+ID())
	var modified float64
	if _, err := commitStaged(context.Background(), newRetryBudget(), stagedCommit{
		Root:          a.root,
		Target:        a.name,
		StageRoot:     a.root,
		Stage:         filepath.ToSlash(a.temp),
		OldRoot:       a.root,
		Old:           filepath.ToSlash(old),
		KeepOld:       false,
		PreserveACL:   a.opts.PreserveACL,
		StageModified: &modified,
	}); err != nil {
		a.Abort()
		return WriteResult{}, err
	}
	a.committed = true
	result.Modified = &modified
	return result, nil
}

func (a *AtomicFile) Abort() {
	if a == nil {
		return
	}
	if a.file != nil {
		_ = a.file.Close()
		a.file = nil
	}
	a.closed = true
	if a.committed {
		return
	}
	if a.root != nil && a.temp != "" {
		_ = a.root.Remove(a.temp)
	}
}

// WriteFile stages one file through this store and commits it. It is used when
// a caller writes many files under the same root (for example a tree copy) and
// wants to reuse the open root handle.
func (s *FileStore) WriteFile(ctx context.Context, name string, r io.Reader, opts AtomicOptions) (WriteResult, error) {
	file, err := s.Create(name, opts)
	if err != nil {
		return WriteResult{}, err
	}
	if _, err := file.CopyFrom(ctx, r); err != nil {
		file.Abort()
		return WriteResult{}, err
	}
	return file.Commit()
}

func WriteFileAtomic(ctx context.Context, root, name string, r io.Reader, opts AtomicOptions) (WriteResult, error) {
	store, err := OpenFileStore(root)
	if err != nil {
		return WriteResult{}, err
	}
	defer store.Close()
	return store.WriteFile(ctx, name, r, opts)
}

func WriteBytesAtomic(ctx context.Context, root, name string, content []byte, opts AtomicOptions) (WriteResult, error) {
	return WriteFileAtomic(ctx, root, name, bytes.NewReader(content), opts)
}

// stagedCommit is the low-level swap shared by FileStore and the sync apply
// loop. Root/Target and StageRoot/Stage may be different os.Root handles as
// long as they refer to the same volume. Old may point into a rollback tree;
// KeepOld leaves that old file for the caller's journal restore.
type stagedCommit struct {
	Root        *os.Root
	Target      string
	StageRoot   *os.Root
	Stage       string
	OldRoot     *os.Root
	Old         string
	KeepOld     bool
	PreserveACL bool
	// Apply has already checked the paths and staged content in its plan.
	EnsuredDirs    map[string]bool
	EnsuredOldDirs map[string]bool
	StageModified  *float64
}

func commitStaged(ctx context.Context, budget *retryBudget, c stagedCommit) (int, error) {
	attempts := 0
	target, stage := c.Target, filepath.FromSlash(c.Stage)
	if c.EnsuredDirs == nil {
		var err error
		target, err = RootSafe(c.Root, filepath.ToSlash(c.Target))
		if err != nil {
			return attempts, err
		}
		stage, err = RootSafe(c.StageRoot, filepath.ToSlash(c.Stage))
		if err != nil {
			return attempts, err
		}
		stageInfo, err := c.StageRoot.Lstat(stage)
		if err != nil {
			return attempts, err
		}
		if !stageInfo.Mode().IsRegular() {
			return attempts, fmt.Errorf("暂存内容不是普通文件")
		}
		if c.StageModified != nil {
			*c.StageModified = float64(stageInfo.ModTime().UnixNano()) / 1e9
		}
	}
	stageAbs := filepath.Join(c.StageRoot.Name(), stage)
	targetAbs := filepath.Join(c.Root.Name(), target)
	oldAbs := ""
	oldMoved := false
	targetInfo, targetErr := c.Root.Lstat(target)
	if targetErr == nil {
		if targetInfo.IsDir() {
			return attempts, fmt.Errorf("目标是目录")
		}
		if targetInfo.Mode()&os.ModeSymlink != 0 {
			return attempts, fmt.Errorf("拒绝访问链接")
		}
	} else if !os.IsNotExist(targetErr) {
		return attempts, targetErr
	}
	if c.PreserveACL && targetErr == nil {
		// Preserve an existing target's explicit ACL. For a new file, leave the
		// stage's inherited ACL in place: copying a directory DACL onto a file
		// would be broader than normal inheritance.
		_ = copyWindowsACL(targetAbs, stageAbs)
	}
	if c.Old != "" {
		if c.OldRoot == nil {
			return attempts, fmt.Errorf("回滚目录未打开")
		}
		oldLocal := c.Old
		if c.EnsuredDirs == nil {
			var oldErr error
			oldLocal, oldErr = RootSafe(c.OldRoot, filepath.ToSlash(c.Old))
			if oldErr != nil {
				return attempts, oldErr
			}
		}
		oldAbs = filepath.Join(c.OldRoot.Name(), oldLocal)
		if targetErr == nil {
			if dir := filepath.Dir(oldLocal); dir != "." && !c.EnsuredOldDirs[dir] {
				n, mkdirErr := retryFileAction(ctx, budget, func() error { return asUser(func() error { return c.OldRoot.MkdirAll(dir, 0700) }) })
				attempts += n
				if mkdirErr != nil {
					return attempts, mkdirErr
				}
				if c.EnsuredOldDirs != nil {
					c.EnsuredOldDirs[dir] = true
				}
			}
			n, renameErr := retryFileAction(ctx, budget, func() error { return asUser(func() error { return os.Rename(longPath(targetAbs), longPath(oldAbs)) }) })
			attempts += n
			if renameErr != nil {
				return attempts, renameErr
			}
			oldMoved = true
		}
	}
	if dir := filepath.Dir(target); dir != "." && !c.EnsuredDirs[dir] {
		n, mkdirErr := retryFileAction(ctx, budget, func() error { return asUser(func() error { return c.Root.MkdirAll(dir, 0700) }) })
		attempts += n
		if mkdirErr != nil {
			if oldMoved {
				_, _ = retryFileAction(context.Background(), newRetryBudget(), func() error { return os.Rename(longPath(oldAbs), longPath(targetAbs)) })
			}
			return attempts, mkdirErr
		}
		if c.EnsuredDirs != nil {
			c.EnsuredDirs[dir] = true
		}
	}
	n, renameErr := retryFileAction(ctx, budget, func() error {
		return asUser(func() error { return os.Rename(longPath(stageAbs), longPath(targetAbs)) })
	})
	attempts += n
	if renameErr != nil {
		if oldMoved {
			_, restoreErr := retryFileAction(context.Background(), newRetryBudget(), func() error { return os.Rename(longPath(oldAbs), longPath(targetAbs)) })
			if restoreErr != nil {
				return attempts, fmt.Errorf("文件被占用且旧版本恢复失败：%s：%v", c.Target, restoreErr)
			}
		}
		return attempts, renameErr
	}
	if oldMoved && !c.KeepOld {
		_ = asUser(func() error { return os.Remove(longPath(oldAbs)) })
	}
	if c.EnsuredDirs == nil {
		syncDir(filepath.Dir(targetAbs))
	}
	return attempts, nil
}

// syncDir is best-effort: Windows may not support flushing a directory handle,
// but rename ordering is still protected by the file-system journal.
func syncDir(dir string) {
	if dir == "" || dir == "." {
		return
	}
	handle, err := os.Open(longPath(dir))
	if err != nil {
		return
	}
	_ = handle.Sync()
	_ = handle.Close()
}
