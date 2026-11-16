package engine

import (
	"context"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type scanItem struct {
	name, local      string
	full             string
	cachePath, stamp string
	info             os.FileInfo
	identity         string
	file             *os.File
}

const maxManifestEntries = 2_000_000

const maxPlanEntries = 3_000_000

const maxConcurrentScans = 1

var scanSlots = make(chan struct{}, maxConcurrentScans)

// retryScanIO absorbs short sharing violations from Git/IDE/indexers that hold
// a project file open for a moment. A permanent denial still fails the scan so
// the user can fix it instead of silently receiving an incomplete project.
func retryScanIO(ctx context.Context, action func() error) error {
	_, err := retryFileAction(ctx, newRetryBudget(), action)
	return err
}

const scanHashRetries = 5

// hashStableScanItem hashes a file and verifies that its identity and metadata
// did not change while it was being read. Git updates .git/index regularly;
// retrying here turns a transient "file changed during scan" into a complete
// sync instead of failing the whole project.
func hashStableScanItem(ctx context.Context, rootFS *os.Root, item *scanItem) ([32]byte, os.FileInfo, error) {
	var lastErr error
	for attempt := 0; attempt <= scanHashRetries; attempt++ {
		if err := ContextError(ctx); err != nil {
			return [32]byte{}, nil, err
		}
		sha, hashErr := hashReaderArray(ctx, item.file)
		if hashErr == nil {
			var after os.FileInfo
			statErr := retryScanIO(ctx, func() error {
				var err error
				after, err = rootFS.Lstat(item.local)
				return err
			})
			if statErr == nil && after.Mode().IsRegular() && after.Mode()&os.ModeSymlink == 0 && !linked(item.full, after) &&
				after.Size() == item.info.Size() && after.ModTime() == item.info.ModTime() {
				identityOK := item.identity == ""
				if !identityOK {
					identityOK = os.SameFile(after, item.info) && identityFile(item.file) == item.identity
				}
				if identityOK {
					if item.cachePath != "" {
						item.stamp = fmt.Sprintf("%d|%d|%s", after.Size(), after.ModTime().UnixNano(), item.identity)
					}
					return sha, after, nil
				}
			}
			if statErr != nil {
				lastErr = statErr
			} else {
				lastErr = fmt.Errorf("扫描期间文件发生变化：%s", item.name)
			}
		} else {
			lastErr = hashErr
			if ctx.Err() != nil {
				return [32]byte{}, nil, hashErr
			}
		}
		_ = item.file.Close()
		item.file = nil
		if attempt == scanHashRetries {
			break
		}
		timer := time.NewTimer(time.Duration(40*(attempt+1)) * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return [32]byte{}, nil, ContextError(ctx)
		case <-timer.C:
		}
		var next *os.File
		if err := retryScanIO(ctx, func() error {
			var openErr error
			next, openErr = rootFS.Open(item.local)
			return openErr
		}); err != nil {
			return [32]byte{}, nil, err
		}
		info, statErr := next.Stat()
		if statErr != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || linked(item.full, info) {
			next.Close()
			if statErr != nil {
				return [32]byte{}, nil, statErr
			}
			return [32]byte{}, nil, fmt.Errorf("扫描期间文件类型发生变化：%s", item.name)
		}
		item.file = next
		item.info = info
		item.identity = identityFile(next)
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("扫描期间文件发生变化：%s", item.name)
	}
	return [32]byte{}, nil, lastErr
}

func Scan(ctx context.Context, root string, rules []string, metadata bool, workers int, cache *Cache, report Reporter) (Manifest, []string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	select {
	case scanSlots <- struct{}{}:
		defer func() { <-scanSlots }()
	case <-ctx.Done():
		return nil, nil, ErrCancelled
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, nil, err
	}
	rootFS, err := OpenSafeRoot(root)
	if err != nil {
		return nil, nil, err
	}
	defer rootFS.Close()
	return scanAt(ctx, rootFS, "", root, rules, metadata, workers, cache, report)
}

func rootDirEntries(root *os.Root, name string, visit func(os.DirEntry) error) error {
	if name == "" {
		name = "."
	}
	linkInfo, err := root.Lstat(name)
	if err != nil {
		return err
	}
	if linkInfo.Mode()&os.ModeSymlink != 0 || linked(filepath.Join(root.Name(), name), linkInfo) {
		return fmt.Errorf("拒绝扫描链接目录")
	}
	before := linkInfo
	if !before.IsDir() {
		return fmt.Errorf("不是目录")
	}
	dir, err := root.OpenRoot(name)
	if err != nil {
		return err
	}
	defer dir.Close()
	f, err := dir.Open(".")
	if err != nil {
		return err
	}
	defer f.Close()
	after, err := f.Stat()
	if err != nil || !os.SameFile(before, after) {
		if err != nil {
			return err
		}
		return fmt.Errorf("目录在扫描期间发生变化")
	}
	// ReadDir(-1) materializes every entry in a large flat directory. Keep a
	// small fixed window so a directory with millions of children stays bounded.
	for {
		entries, readErr := f.ReadDir(256)
		for _, entry := range entries {
			if err := visit(entry); err != nil {
				return err
			}
		}
		if readErr == io.EOF {
			return nil
		}
		if readErr != nil {
			return readErr
		}
	}
}

func scanAt(ctx context.Context, rootFS *os.Root, prefix, rootPath string, rules []string, metadata bool, workers int, cache *Cache, report Reporter) (Manifest, []string, error) {
	if metadata {
		return scanMetadata(ctx, rootFS, prefix, rules, workers, report)
	}
	if workers < 1 {
		workers = 16
	}
	workers = min(workers, 16)
	scanCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	r := newScanRun(scanCtx, cancel, rootFS, prefix, rootPath, rules, metadata, workers, cache, report)
	// The cache read transaction keeps lookups cheap on million-entry scans.
	// It is released before the batched writer starts committing results.
	if r.cacheRead != nil {
		defer r.cacheRead.close()
	}
	r.start()
	Report(report, "walk", 0, 0, "")
	if err := r.walk(""); err != nil {
		cancel()
		r.finish()
		r.mu.Lock()
		hashFailure := r.failure
		r.mu.Unlock()
		if hashFailure != nil {
			return nil, nil, hashFailure
		}
		return nil, nil, err
	}
	r.finish()
	if r.failure != nil {
		return nil, nil, r.failure
	}
	if err := ContextError(scanCtx); err != nil {
		return nil, nil, err
	}
	r.mu.Lock()
	total := r.fileCount
	done := r.completed
	r.mu.Unlock()
	Report(report, "files", done, total, "")
	Report(report, "complete", total, total, "")
	return r.manifest, r.skipped, nil
}

// scanRun 保存一次目录扫描的全部共享状态。拆分前这些变量是 scanAt 里的局部
// 变量，worker goroutine、递归 walk 和收尾逻辑都靠闭包共享；拆出来之后三者
// 变成同一个结构上的方法，状态仍只有一份。
type scanRun struct {
	ctx      context.Context
	cancel   context.CancelFunc
	rootFS   *os.Root
	prefix   string
	rootPath string
	metadata bool
	workers  int
	cache    *Cache
	report   Reporter

	cacheRead *cacheReader
	records   chan cacheRecord
	cacheWG   sync.WaitGroup

	work      chan scanItem
	workersWG sync.WaitGroup

	manifest  Manifest
	mu        sync.Mutex
	fileCount int64
	completed int64
	failure   error

	excludes excludeMatcher
	skipped  []string
	walked   int64
	throttle throttle
}

func newScanRun(ctx context.Context, cancel context.CancelFunc, rootFS *os.Root, prefix, rootPath string, rules []string, metadata bool, workers int, cache *Cache, report Reporter) *scanRun {
	r := &scanRun{ctx: ctx, cancel: cancel, rootFS: rootFS, prefix: prefix, rootPath: rootPath, metadata: metadata, workers: workers, cache: cache, report: report, excludes: newExcludeMatcher(rules), manifest: Manifest{}, skipped: []string{}}
	r.work = make(chan scanItem, workers*4)
	r.records = make(chan cacheRecord, workers*4)
	r.cacheRead = cache.reader()
	return r
}

func (r *scanRun) start() {
	for i := 0; i < r.workers; i++ {
		r.workersWG.Add(1)
		go func() {
			defer r.workersWG.Done()
			for item := range r.work {
				// Revalidate after hashing. A file such as .git/index may be
				// rewritten by Git while the scan is running; retry the open
				// and hash instead of aborting the whole project.
				sha, stableInfo, hashErr := hashStableScanItem(r.ctx, r.rootFS, &item)
				if item.file != nil {
					if closeErr := item.file.Close(); hashErr == nil && closeErr != nil {
						hashErr = closeErr
					}
				}
				r.mu.Lock()
				if hashErr != nil {
					if r.failure == nil {
						r.failure = hashErr
						r.cancel()
					}
				} else {
					v := r.manifest[item.name]
					v.Size = stableInfo.Size()
					v.MTime = stableInfo.ModTime().UnixNano()
					v.SHA = &sha
					r.manifest[item.name] = v
					r.completed++
					if r.throttle.allow(false) {
						Report(r.report, "files", r.completed, r.fileCount, item.name)
					}
				}
				r.mu.Unlock()
				if hashErr == nil && item.identity != "" && r.cache != nil {
					select {
					case r.records <- cacheRecord{pathKey: cachePathKey(item.cachePath), stamp: item.stamp, hash: hex.EncodeToString(sha[:])}:
					case <-r.ctx.Done():
					}
				}
			}
		}()
	}
	if r.cache != nil {
		cacheReadForWriter := r.cacheRead
		r.cacheWG.Add(1)
		go func() {
			defer r.cacheWG.Done()
			batch := make([]cacheRecord, 0, 2048)
			flush := func(records []cacheRecord) {
				if cacheReadForWriter != nil {
					cacheReadForWriter.putBatch(records)
				} else {
					r.cache.putBatch(records)
				}
			}
			for entry := range r.records {
				batch = append(batch, entry)
				if len(batch) == cap(batch) {
					flush(batch)
					batch = make([]cacheRecord, 0, 2048)
				}
			}
			flush(batch)
		}()
	}
}

func (r *scanRun) finish() {
	close(r.work)
	r.workersWG.Wait()
	if r.cache != nil && !r.metadata {
		r.cacheRead.close()
		r.cacheRead = nil
		close(r.records)
		r.cacheWG.Wait()
	}
}

func (r *scanRun) walk(dir string) error {
	// Windows path collisions can only occur between sibling names. Keeping a
	// folded copy of every full relative path used memory proportional to the
	// entire tree, duplicating the manifest's largest keys on million-file
	// projects. Scope this index to the current directory instead.
	foldedNames := make(map[string]struct{})
	return rootDirEntries(r.rootFS, dir, func(entry os.DirEntry) error {
		if err := ContextError(r.ctx); err != nil {
			return err
		}
		name := entry.Name()
		if dir != "" {
			name = dir + "/" + name
		}
		if r.excludes.Excluded(name) || syncSkipPath(name) {
			return nil
		}
		if _, err := Relative(name); err != nil {
			// Windows cannot represent this name (reserved device name,
			// trailing dot/space, illegal character, or excessive length).
			// Skipping the entry keeps the rest of a Linux/macOS-derived
			// work tree usable; Plan.Skipped carries the warning to both
			// peers and to the final completion message.
			skippedName := name
			if r.prefix != "" {
				skippedName = r.prefix + "/" + name
			}
			r.skipped = append(r.skipped, skippedName)
			return nil
		}
		local := filepath.FromSlash(name)
		var fi os.FileInfo
		if err := retryScanIO(r.ctx, func() error {
			var statErr error
			fi, statErr = entry.Info()
			return statErr
		}); err != nil {
			return err
		}
		full := filepath.Join(r.rootFS.Name(), local)
		outputName := name
		if r.prefix != "" {
			outputName = r.prefix + "/" + name
		}
		if enumeratedLink(full, fi) || fi.Mode()&os.ModeSymlink != 0 {
			// Links can escape the project, form cycles, or require
			// privileges on the peer. Skip the link subtree and keep the
			// rest of the scan usable instead of failing the whole sync.
			r.skipped = append(r.skipped, outputName)
			return nil
		}
		if !reserveFoldedName(foldedNames, entry.Name()) {
			// Windows cannot hold both names. Keep the first deterministic
			// entry and report the other instead of failing the whole sync.
			r.skipped = append(r.skipped, outputName)
			return nil
		}
		r.walked++
		if r.walked > maxManifestEntries {
			return fmt.Errorf("项目内容过多，最多检查 %d 个文件和文件夹", maxManifestEntries)
		}
		if fi.IsDir() {
			r.mu.Lock()
			r.manifest[outputName] = Entry{Kind: "dir"}
			r.mu.Unlock()
			if r.throttle.allow(false) {
				Report(r.report, "walk", r.walked, 0, outputName)
			}
			if err := r.walk(name); err != nil {
				return err
			}
			return nil
		}
		if !fi.Mode().IsRegular() {
			return fmt.Errorf("不支持的文件类型：%s", outputName)
		}
		var f *os.File
		if err := retryScanIO(r.ctx, func() error {
			var openErr error
			f, openErr = r.rootFS.Open(local)
			return openErr
		}); err != nil {
			return err
		}
		var openInfo os.FileInfo
		var statErr error
		if err := retryScanIO(r.ctx, func() error {
			openInfo, statErr = f.Stat()
			return statErr
		}); err != nil || !openInfo.Mode().IsRegular() || !os.SameFile(fi, openInfo) {
			f.Close()
			if err != nil {
				return err
			}
			if statErr != nil {
				return statErr
			}
			return fmt.Errorf("扫描期间文件发生变化：%s", outputName)
		}
		fileIdentity := identityFile(f)
		entryValue := Entry{Kind: "file", Size: openInfo.Size(), MTime: openInfo.ModTime().UnixNano()}
		var filePath, stamp string
		if !r.metadata && r.cache != nil {
			filePath = filepath.Join(r.rootPath, local)
			stamp = fmt.Sprintf("%d|%d|%s", entryValue.Size, entryValue.MTime, fileIdentity)
		}
		var pending scanItem
		hasPending := false
		if !r.metadata {
			cacheHit := false
			if r.cache != nil {
				if hash, ok := r.cacheRead.get(filePath, stamp); ok && fileIdentity != "" {
					entryValue.SHA = HashPtr(hash)
					cacheHit = true
				}
			}
			if !cacheHit {
				pending = scanItem{name: outputName, local: local, full: full, cachePath: filePath, stamp: stamp, info: openInfo, identity: fileIdentity, file: f}
				hasPending = true
			}
		}
		if !hasPending {
			if err := f.Close(); err != nil {
				return err
			}
		}
		r.mu.Lock()
		r.manifest[outputName] = entryValue
		if entryValue.Kind == "file" {
			r.fileCount++
			if entryValue.SHA != nil {
				r.completed++
			}
		}
		r.mu.Unlock()
		if hasPending {
			select {
			case r.work <- pending:
			case <-r.ctx.Done():
				_ = pending.file.Close()
				return ContextError(r.ctx)
			}
		}
		if r.throttle.allow(false) {
			Report(r.report, "walk", r.walked, 0, outputName)
		}
		return nil
	})
}

func reserveFoldedName(names map[string]struct{}, name string) bool {
	folded := strings.ToLower(name)
	if _, exists := names[folded]; exists {
		return false
	}
	names[folded] = struct{}{}
	return true
}

func ScanSelected(ctx context.Context, root, name string, rules []string, cache *Cache, report Reporter) (Manifest, error) {
	m, _, e := ScanSelectedModeSkipped(ctx, root, name, rules, cache, report, false)
	return m, e
}

func ScanSelectedMode(ctx context.Context, root, name string, rules []string, cache *Cache, report Reporter, metadata bool) (Manifest, error) {
	m, _, e := ScanSelectedModeSkipped(ctx, root, name, rules, cache, report, metadata)
	return m, e
}

func ScanSelectedModeSkipped(ctx context.Context, root, name string, rules []string, cache *Cache, report Reporter, metadata bool) (Manifest, []string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	select {
	case scanSlots <- struct{}{}:
		defer func() { <-scanSlots }()
	case <-ctx.Done():
		return nil, nil, ErrCancelled
	}
	rootFS, e := OpenSafeRoot(root)
	if e != nil {
		return nil, nil, e
	}
	defer rootFS.Close()
	local, e := RootSafe(rootFS, name)
	if e != nil {
		return nil, nil, e
	}
	fi, e := rootFS.Lstat(local)
	if os.IsNotExist(e) {
		Report(report, "complete", 0, 0, "")
		return Manifest{}, nil, nil
	}
	if e != nil {
		return nil, nil, e
	}
	if linked(filepath.Join(rootFS.Name(), local), fi) || fi.Mode()&os.ModeSymlink != 0 {
		return nil, nil, fmt.Errorf("所选内容是链接，无法同步：%s", name)
	}
	if !fi.IsDir() {
		if !fi.Mode().IsRegular() {
			return nil, nil, fmt.Errorf("不支持的文件类型：%s", name)
		}
		if metadata {
			entry, err := CurrentMetadataAt(rootFS, name)
			if err != nil {
				return nil, nil, err
			}
			if entry == nil {
				return nil, nil, fmt.Errorf("扫描期间文件已消失")
			}
			return Manifest{name: *entry}, nil, nil
		}
		file, e := rootFS.Open(local)
		if e != nil {
			return nil, nil, e
		}
		opened, e := file.Stat()
		if e != nil || !opened.Mode().IsRegular() || !os.SameFile(fi, opened) {
			file.Close()
			if e != nil {
				return nil, nil, e
			}
			return nil, nil, fmt.Errorf("扫描期间文件发生变化：%s", name)
		}
		beforeIdentity := identityFile(file)
		hash, e := hashReader(ctx, file)
		file.Close()
		if e != nil {
			return nil, nil, e
		}
		after, e := rootFS.Lstat(local)
		if e != nil || linked(filepath.Join(rootFS.Name(), local), after) || after.Mode()&os.ModeSymlink != 0 || !after.Mode().IsRegular() || after.Size() != opened.Size() || after.ModTime() != opened.ModTime() {
			return nil, nil, fmt.Errorf("扫描期间文件发生变化：%s", name)
		}
		if beforeIdentity != "" {
			current, openErr := rootFS.Open(local)
			if openErr != nil {
				return nil, nil, openErr
			}
			currentInfo, statErr := current.Stat()
			currentIdentity := identityFile(current)
			current.Close()
			if statErr != nil || !os.SameFile(after, currentInfo) || currentIdentity != beforeIdentity {
				return nil, nil, fmt.Errorf("扫描期间文件发生变化：%s", name)
			}
		}
		return Manifest{name: Entry{Kind: "file", Size: opened.Size(), SHA: HashPtr(hash), MTime: opened.ModTime().UnixNano()}}, nil, nil
	}
	subRoot, e := rootFS.OpenRoot(local)
	if e != nil {
		return nil, nil, e
	}
	defer subRoot.Close()
	opened, e := subRoot.Stat(".")
	if e != nil || !os.SameFile(fi, opened) {
		return nil, nil, fmt.Errorf("扫描期间目录发生变化：%s", name)
	}
	m, skipped, e := scanAt(ctx, subRoot, name, filepath.Join(rootFS.Name(), local), rules, metadata, 16, cache, report)
	if e != nil {
		return nil, nil, e
	}
	m[name] = Entry{Kind: "dir"}
	return m, skipped, nil
}
