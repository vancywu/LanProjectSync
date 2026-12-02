package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

func Relative(name string) (string, error) {
	return relative(name, false)
}

// relative validates a slash-separated project-relative path. allowReserved is
// used only for Plan.Skipped entries: those paths are deliberately excluded
// from transfer because they are links or Windows reserved names, so the
// reserved-name rule must not reject the record that explains the exclusion.
// All traversal/absolute-path/illegal-character checks remain enforced.
func relative(name string, allowReserved bool) (string, error) {
	if name == "" || strings.ContainsAny(name, "\\:\x00") || strings.HasPrefix(name, "/") {
		return "", fmt.Errorf("非法相对路径：%s", name)
	}
	if utf16Length(name) > 32760 || strings.Count(name, "/")+1 > 512 {
		return "", fmt.Errorf("路径过长或层级过深")
	}
	for start := 0; start <= len(name); {
		end := strings.IndexByte(name[start:], '/')
		if end < 0 {
			end = len(name)
		} else {
			end += start
		}
		part := name[start:end]
		if part == "" || part == "." || part == ".." || strings.HasSuffix(part, " ") || strings.HasSuffix(part, ".") || strings.ContainsAny(part, "<>\"|?*:") {
			return "", fmt.Errorf("非法文件名：%s", name)
		}
		ascii := true
		control := false
		for i := 0; i < len(part); i++ {
			if part[i] >= 0x80 {
				ascii = false
				break
			}
			if part[i] < 32 {
				control = true
			}
		}
		if ascii {
			if len(part) > 255 {
				return "", fmt.Errorf("文件名过长：%s", name)
			}
			if control {
				return "", fmt.Errorf("非法文件名：%s", name)
			}
			if !allowReserved && reservedASCII(part) {
				return "", fmt.Errorf("Windows 保留名称：%s", name)
			}
		} else {
			if utf16Length(part) > 255 {
				return "", fmt.Errorf("文件名过长：%s", name)
			}
			for _, ch := range part {
				if ch < 32 {
					return "", fmt.Errorf("非法文件名：%s", name)
				}
			}
			// Keep the original Unicode case-folding behavior for non-ASCII
			// names; ASCII names use the allocation-free fast path above.
			stem := strings.ToUpper(strings.TrimRight(strings.SplitN(part, ".", 2)[0], " "))
			if !allowReserved && (stem == "CON" || stem == "PRN" || stem == "AUX" || stem == "NUL" || (len([]rune(stem)) == 4 && (strings.HasPrefix(stem, "COM") || strings.HasPrefix(stem, "LPT")) && strings.ContainsRune("123456789¹²³", []rune(stem)[3]))) {
				return "", fmt.Errorf("Windows 保留名称：%s", name)
			}
		}
		if end == len(name) {
			break
		}
		start = end + 1
	}
	return name, nil
}

// validateSkippedPath accepts names Windows cannot represent (reserved device
// names, trailing dots/spaces, illegal characters) because skipped entries are
// never written to the target. It still rejects traversal, absolute paths,
// backslash ambiguity, NUL and empty components. Plan actions remain subject
// to the strict Relative validation.
func validateSkippedPath(name string) error {
	if name == "" || len(name) > 1<<20 || strings.ContainsRune(name, '\x00') || strings.Contains(name, "\\") {
		return fmt.Errorf("跳过路径无效")
	}
	if strings.HasPrefix(name, "/") || filepath.IsAbs(name) || filepath.VolumeName(name) != "" {
		return fmt.Errorf("跳过路径无效")
	}
	for _, part := range strings.Split(name, "/") {
		if part == "" || part == "." || part == ".." {
			return fmt.Errorf("跳过路径无效")
		}
	}
	return nil
}

// SkippedNeedsV2 reports whether any skipped path is something the older
// skip_links capability cannot validate (for example trailing-dot names or
// illegal Windows characters). Reserved device names are already covered by
// the original skip_links contract.
func SkippedNeedsV2(paths []string) bool {
	for _, name := range paths {
		if _, err := Relative(name); err != nil && !strings.Contains(err.Error(), "保留名称") {
			return true
		}
	}
	return false
}

// utf16Length returns the number of UTF-16 code units without allocating the
// temporary []rune/[]uint16 slices that utf16.Encode would create. Windows
// path limits are expressed in UTF-16 units.
func utf16Length(s string) int {
	n := 0
	for _, r := range s {
		if r > 0xFFFF {
			n += 2
		} else {
			n++
		}
	}
	return n
}

func asciiEqualFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		ca, cb := a[i], b[i]
		if ca >= 'A' && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if cb >= 'A' && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			return false
		}
	}
	return true
}

// reservedASCII mirrors the Windows reserved-name check for ASCII names.
// Non-ASCII names fall back to the Unicode-aware path in Relative.
func reservedASCII(part string) bool {
	stemEnd := len(part)
	if dot := strings.IndexByte(part, '.'); dot >= 0 {
		stemEnd = dot
	}
	for stemEnd > 0 && part[stemEnd-1] == ' ' {
		stemEnd--
	}
	stem := part[:stemEnd]
	switch len(stem) {
	case 3:
		return asciiEqualFold(stem, "CON") || asciiEqualFold(stem, "PRN") || asciiEqualFold(stem, "AUX") || asciiEqualFold(stem, "NUL")
	case 4:
		return (asciiEqualFold(stem[:3], "COM") || asciiEqualFold(stem[:3], "LPT")) && stem[3] >= '1' && stem[3] <= '9'
	default:
		return false
	}
}
func Safe(root, name string) (string, error) {
	if _, e := Relative(name); e != nil {
		return "", e
	}
	root, e := filepath.Abs(root)
	if e != nil {
		return "", e
	}
	if info, e := os.Lstat(root); e == nil && linked(root, info) {
		return "", fmt.Errorf("项目根目录不能是链接")
	}
	cur := root
	for start := 0; start <= len(name); {
		end := strings.IndexByte(name[start:], '/')
		if end < 0 {
			end = len(name)
		} else {
			end += start
		}
		cur = filepath.Join(cur, name[start:end])
		info, e := os.Lstat(cur)
		if e == nil && linked(cur, info) {
			return "", fmt.Errorf("拒绝访问链接：%s", name)
		}
		if e != nil && !os.IsNotExist(e) {
			return "", e
		}
		if end == len(name) {
			break
		}
		start = end + 1
	}
	rel, e := filepath.Rel(root, cur)
	if e != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return "", fmt.Errorf("路径超出项目目录")
	}
	return cur, nil
}

// OpenSafeRoot pins a project directory to an open handle. SameFile verifies
// that the path was not swapped for a link between the initial check and open.
func OpenSafeRoot(name string) (*os.Root, error) {
	abs, err := filepath.Abs(name)
	if err != nil {
		return nil, err
	}
	before, err := os.Lstat(abs)
	if err != nil {
		return nil, err
	}
	if !before.IsDir() || linked(abs, before) {
		return nil, fmt.Errorf("目录不存在或是链接")
	}
	root, err := os.OpenRoot(abs)
	if err != nil {
		return nil, err
	}
	after, err := root.Stat(".")
	if err != nil || !os.SameFile(before, after) {
		root.Close()
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("目录在打开期间发生变化")
	}
	return root, nil
}

// RootName validates a transfer path and converts it to the local platform's
// separator form for use with os.Root methods.
func RootName(name string) (string, error) {
	if _, err := Relative(name); err != nil {
		return "", err
	}
	return filepath.FromSlash(name), nil
}

var errParentNotDir = errors.New("路径中的父项不是目录")

// RootSafe checks existing components while os.Root ensures that a component
// swapped after this check still cannot escape the pinned directory.
func RootSafe(root *os.Root, name string) (string, error) {
	return rootSafe(root, name, false)
}

func rootSafe(root *os.Root, name string, requireDirectory bool) (string, error) {
	local, err := RootName(name)
	if err != nil {
		return "", err
	}
	cur := ""
	for start := 0; start <= len(name); {
		end := strings.IndexByte(name[start:], '/')
		if end < 0 {
			end = len(name)
		} else {
			end += start
		}
		if cur == "" {
			cur = name[start:end]
		} else {
			cur = filepath.Join(cur, name[start:end])
		}
		info, statErr := root.Lstat(cur)
		if statErr == nil {
			if info.Mode()&os.ModeSymlink != 0 || linked(filepath.Join(root.Name(), cur), info) {
				return "", fmt.Errorf("拒绝访问链接：%s", name)
			}
			if (requireDirectory || cur != local) && !info.IsDir() {
				return "", fmt.Errorf("%w：%s", errParentNotDir, name)
			}
		} else if !os.IsNotExist(statErr) {
			return "", statErr
		}
		if end == len(name) {
			break
		}
		start = end + 1
	}
	return local, nil
}

// transferFolder keeps sibling file operations relative to one checked directory.
// This avoids walking all ancestors again for every file in a batch.
type transferFolder struct {
	root *os.Root
	dir  *os.Root
	name string
}

func (f *transferFolder) close() {
	if f.dir != nil {
		_ = f.dir.Close()
		f.dir = nil
	}
}

func (f *transferFolder) file(name string, create bool) (*os.Root, string, error) {
	local, err := RootName(name)
	if err != nil {
		return nil, "", err
	}
	parent, leaf := filepath.Dir(local), filepath.Base(local)
	if parent == "." {
		return f.root, leaf, nil
	}
	if f.dir == nil || f.name != parent {
		if _, err := rootSafe(f.root, filepath.ToSlash(parent), true); err != nil {
			return nil, "", err
		}
		if create {
			if err := f.root.MkdirAll(parent, 0700); err != nil {
				return nil, "", err
			}
		}
		dir, err := f.root.OpenRoot(parent)
		if err != nil {
			return nil, "", err
		}
		f.close()
		f.dir, f.name = dir, parent
	}
	return f.dir, leaf, nil
}

func RootHash(ctx context.Context, root *os.Root, name string) (string, error) {
	hash, err := RootHashArray(ctx, root, name)
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(hash[:]), nil
}

func RootHashArray(ctx context.Context, root *os.Root, name string) ([32]byte, error) {
	local, err := RootSafe(root, name)
	if err != nil {
		return [32]byte{}, err
	}
	f, err := root.Open(local)
	if err != nil {
		return [32]byte{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		if err != nil {
			return [32]byte{}, err
		}
		return [32]byte{}, fmt.Errorf("不是普通文件：%s", name)
	}
	return hashReaderArray(ctx, f)
}

func rootTempName(name string) string {
	dir := filepath.Dir(name)
	if dir == "." {
		return ".lps-partial-" + ID()
	}
	return filepath.Join(dir, ".lps-partial-"+ID())
}

func RootWrite(ctx context.Context, root *os.Root, name string, source io.Reader, mode os.FileMode) error {
	local, err := RootSafe(root, name)
	if err != nil {
		return err
	}
	dir := filepath.Dir(local)
	tmp := rootTempName(local)
	var out *os.File
	if err = asUser(func() error {
		if dir != "." {
			if mkdirErr := root.MkdirAll(dir, 0700); mkdirErr != nil {
				return mkdirErr
			}
		}
		opened, openErr := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
		if openErr != nil {
			return openErr
		}
		if mode&0111 != 0 {
			_ = opened.Chmod(mode)
		}
		out = opened
		return nil
	}); err != nil {
		return err
	}
	buffer := copyBuffers.Get().(*[]byte)
	defer copyBuffers.Put(buffer)
	_, copyErr := io.CopyBuffer(out, source, *buffer)
	syncErr := out.Sync()
	closeErr := out.Close()
	if copyErr != nil || syncErr != nil || closeErr != nil {
		_ = root.Remove(tmp)
		if copyErr != nil {
			return copyErr
		}
		if syncErr != nil {
			return syncErr
		}
		return closeErr
	}
	if err = asUser(func() error { return renameRoot(root, tmp, local) }); err != nil {
		_ = root.Remove(tmp)
		return err
	}
	return nil
}

// RootWriteStage writes directly to an application-owned staging path. Unlike
// RootWrite it does not create a temporary file and rename it: a bulk transfer
// of thousands of tiny files spends most of its time in the temp-file create +
// rename path. Staging files are not user-visible and are only recorded as
// verified after this call returns, so direct replacement is safe there.
//
// Staging is not disposable once the journal records it as checked: the apply
// path renames it into place without another flush, so a staged file must be
// durable before it is recorded as verified. The per-file Sync is the price of
// making the journal's "applied" state true after a power loss.
func RootWriteStage(ctx context.Context, root *os.Root, name string, source io.Reader, mode os.FileMode) error {
	return rootWriteStage(ctx, root, name, source, mode, nil)
}

func ensureStageDir(root *os.Root, dir string, verifiedDirs map[string]struct{}) error {
	if dir == "." {
		return nil
	}
	if verifiedDirs != nil {
		if _, ok := verifiedDirs[dir]; ok {
			return nil
		}
	}
	if err := root.MkdirAll(dir, 0700); err != nil {
		return err
	}
	if verifiedDirs != nil {
		verifiedDirs[dir] = struct{}{}
	}
	return nil
}

func openStageFileExclusive(root *os.Root, local string, mode os.FileMode, verifiedDirs map[string]struct{}) (*os.File, error) {
	if err := ensureStageDir(root, filepath.Dir(local), verifiedDirs); err != nil {
		return nil, err
	}
	opened, openErr := root.OpenFile(local, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if openErr == nil || !os.IsExist(openErr) {
		return opened, openErr
	}
	// Remove a stale partial/symlink only when an entry actually exists.
	if _, statErr := root.Lstat(local); statErr != nil {
		if !os.IsNotExist(statErr) {
			return nil, statErr
		}
	} else if removeErr := root.Remove(local); removeErr != nil {
		return nil, removeErr
	}
	return root.OpenFile(local, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
}

func rootWriteStage(ctx context.Context, root *os.Root, name string, source io.Reader, mode os.FileMode, verifiedDirs map[string]struct{}) error {
	local, err := RootSafe(root, name)
	if err != nil {
		return err
	}
	var out *os.File
	if err = asUser(func() error {
		opened, openErr := openStageFileExclusive(root, local, mode, verifiedDirs)
		if openErr != nil {
			return openErr
		}
		out = opened
		return nil
	}); err != nil {
		return err
	}
	buffer := copyBuffers.Get().(*[]byte)
	defer copyBuffers.Put(buffer)
	_, copyErr := io.CopyBuffer(out, source, *buffer)
	var syncErr error
	if copyErr == nil {
		syncErr = out.Sync()
	}
	closeErr := out.Close()
	if copyErr != nil || syncErr != nil || closeErr != nil {
		_ = root.Remove(local)
		if copyErr != nil {
			return copyErr
		}
		if syncErr != nil {
			return syncErr
		}
		return closeErr
	}
	return nil
}

const (
	stageBatchSyncWorkers     = 4
	stageBatchGlobalSyncLimit = 16
)

var stageBatchGlobalSyncSlots = make(chan struct{}, stageBatchGlobalSyncLimit)

type stageBatchWriter struct {
	ctx     context.Context
	cancel  context.CancelFunc
	folder  transferFolder
	retries *retryBudget
	slots   chan struct{}
	wg      sync.WaitGroup
	mu      sync.Mutex
	err     error
	written []string
}

func newStageBatchWriter(ctx context.Context, root *os.Root) *stageBatchWriter {
	writeCtx, cancel := context.WithCancel(ctx)
	return &stageBatchWriter{
		ctx:     writeCtx,
		cancel:  cancel,
		folder:  transferFolder{root: root},
		retries: newRetryBudgetWith(15 * time.Second),
		slots:   make(chan struct{}, stageBatchSyncWorkers),
	}
}

func (w *stageBatchWriter) fail(err error) {
	if err == nil {
		return
	}
	w.mu.Lock()
	if w.err == nil {
		w.err = err
		w.cancel()
	}
	w.mu.Unlock()
}

func (w *stageBatchWriter) currentError() error {
	w.mu.Lock()
	err := w.err
	w.mu.Unlock()
	if err != nil {
		return err
	}
	return ContextError(w.ctx)
}

func (w *stageBatchWriter) write(name string, source io.Reader, mode os.FileMode) error {
	if err := w.currentError(); err != nil {
		return err
	}
	var out *os.File
	_, err := retryFileAction(w.ctx, w.retries, func() error {
		return asUser(func() error {
			folder, leaf, err := w.folder.file(name, true)
			if err != nil {
				return err
			}
			out, err = openStageFileExclusive(folder, leaf, mode, nil)
			return err
		})
	})
	if err != nil {
		err = fmt.Errorf("写入暂存文件 %s：%w", name, err)
		w.fail(err)
		return err
	}
	local := filepath.FromSlash(name)
	w.written = append(w.written, local)
	buffer := copyBuffers.Get().(*[]byte)
	_, err = io.CopyBuffer(out, &contextReader{ctx: w.ctx, r: source}, *buffer)
	copyBuffers.Put(buffer)
	if err != nil {
		_ = out.Close()
		w.fail(err)
		return err
	}
	select {
	case w.slots <- struct{}{}:
	case <-w.ctx.Done():
		_ = out.Close()
		return w.currentError()
	}
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		defer func() { <-w.slots }()
		select {
		case stageBatchGlobalSyncSlots <- struct{}{}:
		case <-w.ctx.Done():
			_ = out.Close()
			w.fail(w.currentError())
			return
		}
		defer func() { <-stageBatchGlobalSyncSlots }()
		_, syncErr := retryFileAction(w.ctx, w.retries, out.Sync)
		closeErr := out.Close()
		if syncErr == nil {
			syncErr = closeErr
		}
		if syncErr != nil {
			w.fail(fmt.Errorf("保存暂存文件 %s：%w", name, syncErr))
		}
	}()
	return nil
}

func (w *stageBatchWriter) finish(err error) error {
	w.fail(err)
	w.wg.Wait()
	writeErr := w.currentError()
	w.folder.close()
	if writeErr != nil {
		for _, local := range w.written {
			_ = w.folder.root.Remove(local)
		}
	}
	w.cancel()
	return writeErr
}

func RootCopy(ctx context.Context, sourceRoot *os.Root, sourceName string, targetRoot *os.Root, targetName string) error {
	if err := ContextError(ctx); err != nil {
		return err
	}
	local, err := RootSafe(sourceRoot, sourceName)
	if err != nil {
		return err
	}
	f, err := sourceRoot.Open(local)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		if err != nil {
			return err
		}
		return fmt.Errorf("不是普通文件：%s", sourceName)
	}
	mode := 0600 | (info.Mode().Perm() & 0111)
	if tryCloneRootFile(ctx, sourceRoot, local, targetRoot, targetName, mode, true) {
		return nil
	}
	return RootWrite(ctx, targetRoot, targetName, &contextReader{ctx: ctx, r: f}, mode)
}

func tryCloneRootFile(ctx context.Context, sourceRoot *os.Root, srcLocal string, targetRoot *os.Root, targetName string, mode os.FileMode, allowOverwrite bool) bool {
	if ContextError(ctx) != nil || sourceRoot == nil || targetRoot == nil {
		return false
	}
	dstLocal, err := RootSafe(targetRoot, targetName)
	if err != nil {
		return false
	}
	if !allowOverwrite {
		if _, statErr := targetRoot.Lstat(dstLocal); !os.IsNotExist(statErr) {
			return false
		}
	}
	if dir := filepath.Dir(dstLocal); dir != "." {
		if err := asUser(func() error { return targetRoot.MkdirAll(dir, 0700) }); err != nil {
			return false
		}
	}
	tmp := rootTempName(dstLocal)
	if !cloneFileNoFollow(filepath.Join(sourceRoot.Name(), srcLocal), filepath.Join(targetRoot.Name(), tmp), mode) {
		return false
	}
	if err := asUser(func() error { return renameRoot(targetRoot, tmp, dstLocal) }); err != nil {
		_ = targetRoot.Remove(tmp)
		return false
	}
	return true
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r *contextReader) Read(p []byte) (int, error) {
	if err := ContextError(r.ctx); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

func rootValid(root string) error {
	fi, e := os.Lstat(root)
	if e != nil {
		return e
	}
	if !fi.IsDir() || linked(root, fi) {
		return fmt.Errorf("目录不存在或是链接")
	}
	return nil
}
func Hash(ctx context.Context, file string) (string, error) {
	f, e := os.Open(file)
	if e != nil {
		return "", e
	}
	defer f.Close()
	return hashReader(ctx, f)
}

func hashReader(ctx context.Context, f io.Reader) (string, error) {
	hash, err := hashReaderArray(ctx, f)
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(hash[:]), nil
}

// Reuse one bounded buffer per active reader instead of allocating a megabyte
// for each tiny file. The pool may be reclaimed by Go when memory is needed.
var hashBuffers = sync.Pool{New: func() any {
	buffer := make([]byte, Chunk)
	return &buffer
}}

var copyBuffers = sync.Pool{New: func() any {
	buffer := make([]byte, 64<<10)
	return &buffer
}}

func copyWithBuffer(dst io.Writer, src io.Reader) (int64, error) {
	buffer := copyBuffers.Get().(*[]byte)
	defer copyBuffers.Put(buffer)
	return io.CopyBuffer(dst, src, *buffer)
}

func hashReaderArray(ctx context.Context, f io.Reader) ([32]byte, error) {
	h := sha256.New()
	buffer := hashBuffers.Get().(*[]byte)
	defer hashBuffers.Put(buffer)
	b := *buffer
	for {
		if err := ContextError(ctx); err != nil {
			return [32]byte{}, err
		}
		n, err := f.Read(b)
		if n > 0 {
			h.Write(b[:n])
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return [32]byte{}, err
		}
	}
	var result [32]byte
	h.Sum(result[:0])
	return result, nil
}
func Excluded(name string, rules []string) bool {
	return newExcludeMatcher(rules).Excluded(name)
}

// excludeMatcher normalizes and validates the rules once per scan. The old
// implementation rebuilt every glob pattern and split the path for every rule
// on every directory entry, which is costly on million-file scans.
type excludeMatcher struct {
	literals []string
	globs    []string
}

func newExcludeMatcher(rules []string) excludeMatcher {
	if len(rules) == 0 {
		return excludeMatcher{}
	}
	m := excludeMatcher{}
	for _, rule := range rules {
		pattern := strings.ReplaceAll(rule, "[!", "[^")
		pattern = strings.ReplaceAll(pattern, "/", "\x01")
		if !strings.ContainsAny(pattern, "*?[\\") {
			m.literals = append(m.literals, pattern)
			continue
		}
		// Invalid patterns are ignored by Excluded historically. Validate once
		// instead of returning an error for every entry.
		if _, err := path.Match(pattern, ""); err != nil {
			continue
		}
		m.globs = append(m.globs, pattern)
	}
	return m
}

func (m excludeMatcher) Excluded(name string) bool {
	if len(m.literals) == 0 && len(m.globs) == 0 {
		return false
	}
	normalized := strings.ReplaceAll(name, "/", "\x01")
	for _, literal := range m.literals {
		if normalized == literal {
			return true
		}
	}
	for _, pattern := range m.globs {
		if ok, _ := path.Match(pattern, normalized); ok {
			return true
		}
	}
	if strings.IndexByte(name, '/') < 0 {
		return false
	}
	// A rule also matches any individual path component. The name has already
	// been validated as slash-separated by the caller, so walk it without
	// allocating a []string slice.
	for start := 0; start <= len(name); {
		end := strings.IndexByte(name[start:], '/')
		if end < 0 {
			end = len(name)
		} else {
			end += start
		}
		part := name[start:end]
		for _, literal := range m.literals {
			if part == literal {
				return true
			}
		}
		for _, pattern := range m.globs {
			if ok, _ := path.Match(pattern, part); ok {
				return true
			}
		}
		if end == len(name) {
			break
		}
		start = end + 1
	}
	return false
}
func MergeRules(groups ...[]string) ([]string, error) {
	out := []string{}
	seen := map[string]bool{}
	for _, group := range groups {
		for _, rule := range group {
			if len(rule) > 512 {
				return nil, fmt.Errorf("排除规则过长")
			}
			if !seen[rule] {
				out = append(out, rule)
				seen[rule] = true
			}
		}
	}
	if len(out) > 256 {
		return nil, fmt.Errorf("排除规则最多 256 条")
	}
	return out, nil
}

func CopyFile(ctx context.Context, from, to string) error {
	source, e := os.Open(from)
	if e != nil {
		return e
	}
	defer source.Close()
	if e = os.MkdirAll(filepath.Dir(to), 0700); e != nil {
		return e
	}
	out, e := os.OpenFile(to, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	buffer := copyBuffers.Get().(*[]byte)
	defer copyBuffers.Put(buffer)
	buf := *buffer
	for {
		if e = ContextError(ctx); e != nil {
			out.Close()
			return e
		}
		n, read := source.Read(buf)
		if n > 0 {
			if _, e = out.Write(buf[:n]); e != nil {
				out.Close()
				return e
			}
		}
		if read == io.EOF {
			break
		}
		if read != nil {
			out.Close()
			return read
		}
	}
	e = out.Sync()
	ce := out.Close()
	if e != nil {
		return e
	}
	return ce
}

func SameRoot(a, b string) bool {
	ai, ae := os.Stat(a)
	bi, be := os.Stat(b)
	if ae == nil && be == nil {
		av, bv := objectIdentity(a, ai), objectIdentity(b, bi)
		if av != "" && bv != "" {
			return av == bv
		}
	}
	return sameNativePath(a, b)
}

func ownedStageName(name string) bool {
	if name == ".lps-conflicts" || strings.HasPrefix(name, ".lps-conflicts/") {
		return true
	}
	// Atomic writes put their stage/old files next to the target, which may be
	// a nested project directory. Never expose or synchronize one.
	for _, part := range strings.Split(name, "/") {
		for _, prefix := range []string{".lps-transfer-", ".lps-rollback-"} {
			if strings.HasPrefix(part, prefix) && len(part) == len(prefix)+32 {
				if _, err := hex.DecodeString(strings.TrimPrefix(part, prefix)); err == nil {
					return true
				}
			}
		}
		if strings.HasPrefix(part, ".lps-discard-") && len(part) > len(".lps-discard-") {
			return true
		}
		if part == ".lps-old" || strings.HasSuffix(part, ".lps-old") {
			return true
		}
		for _, prefix := range []string{".lps-stage-", ".lps-old-", ".lps-edit-", ".lps-upload-", ".lps-download-", ".lps-partial-"} {
			if strings.HasPrefix(part, prefix) && len(part) > len(prefix) {
				return true
			}
		}
	}
	return false
}

func InternalPath(name string) bool { return ownedStageName(name) }

// syncSkipPath is the narrower rule used while building a project manifest.
// Per-file atomic-write temp names are deliberately not excluded here: a user
// can legitimately keep such names in a project, and a stale temp file must not
// silently make a "complete" sync incomplete. Only the app's project-level
// transaction/rollback trees and conflict store are always excluded because
// including them would make the plan self-referential or unsafe.
func syncSkipPath(name string) bool {
	if name == ".lps-conflicts" || strings.HasPrefix(name, ".lps-conflicts/") {
		return true
	}
	for _, part := range strings.Split(name, "/") {
		for _, prefix := range []string{".lps-transfer-", ".lps-rollback-"} {
			if strings.HasPrefix(part, prefix) && len(part) == len(prefix)+32 {
				if _, err := hex.DecodeString(strings.TrimPrefix(part, prefix)); err == nil {
					return true
				}
			}
		}
		if strings.HasPrefix(part, ".lps-discard-") && len(part) > len(".lps-discard-") {
			return true
		}
	}
	return false
}

func ValidateRoot(root string) error { return rootValid(root) }
