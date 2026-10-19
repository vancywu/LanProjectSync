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
	manifest := Manifest{}
	skipped := []string{}
	folded := map[string]struct{}{}
	excludes := newExcludeMatcher(rules)
	walked := int64(0)
	t := throttle{}
	if workers < 1 {
		workers = 16
	}
	workers = min(workers, 16)
	scanCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var manifestMu sync.Mutex
	var fileCount, completed int64
	var failure error
	work := make(chan scanItem, workers*4)
	var workersWG sync.WaitGroup
	cacheRecords := make(chan cacheRecord, workers*4)
	var cacheWG sync.WaitGroup
	var cacheRead *cacheReader
	if !metadata {
		cacheRead = cache.reader()
	}
	// The cache read transaction keeps lookups cheap on million-entry scans.
	// It is released before the batched writer starts committing results.
	if cacheRead != nil {
		defer cacheRead.close()
	}
	if !metadata {
		for i := 0; i < workers; i++ {
			workersWG.Add(1)
			go func() {
				defer workersWG.Done()
				for item := range work {
					// The file was opened through the pinned root during the
					// walk. Hash that handle instead of reopening the path and
					// revalidating every parent component. The post-hash Lstat
					// still detects replacement; os.Root keeps the open pinned
					// to the original directory tree.
					sha, hashErr := hashReaderArray(scanCtx, item.file)
					after, statErr := rootFS.Lstat(item.local)
					if hashErr == nil && (statErr != nil || after.Size() != item.info.Size() || after.ModTime() != item.info.ModTime() || linked(item.full, after) || after.Mode()&os.ModeSymlink != 0) {
						hashErr = fmt.Errorf("扫描期间文件发生变化：%s", item.name)
					}
					if hashErr == nil && item.identity != "" && (!os.SameFile(after, item.info) || identityFile(item.file) != item.identity) {
						hashErr = fmt.Errorf("扫描期间文件发生变化：%s", item.name)
					}
					if closeErr := item.file.Close(); hashErr == nil && closeErr != nil {
						hashErr = closeErr
					}
					manifestMu.Lock()
					if hashErr != nil {
						if failure == nil {
							failure = hashErr
							cancel()
						}
					} else {
						v := manifest[item.name]
						v.SHA = &sha
						manifest[item.name] = v
						completed++
						if t.allow(false) {
							Report(report, "files", completed, fileCount, item.name)
						}
					}
					manifestMu.Unlock()
					if hashErr == nil && item.identity != "" && cache != nil {
						select {
						case cacheRecords <- cacheRecord{pathKey: cachePathKey(item.cachePath), stamp: item.stamp, hash: hex.EncodeToString(sha[:])}:
						case <-scanCtx.Done():
						}
					}
				}
			}()
		}
		if cache != nil {
			cacheReadForWriter := cacheRead
			cacheWG.Add(1)
			go func() {
				defer cacheWG.Done()
				batch := make([]cacheRecord, 0, 2048)
				flush := func(records []cacheRecord) {
					if cacheReadForWriter != nil {
						cacheReadForWriter.putBatch(records)
					} else {
						cache.putBatch(records)
					}
				}
				for entry := range cacheRecords {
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
	finishWorkers := func() {
		close(work)
		workersWG.Wait()
		if cache != nil && !metadata {
			cacheRead.close()
			cacheRead = nil
			close(cacheRecords)
			cacheWG.Wait()
		}
	}
	Report(report, "walk", 0, 0, "")
	var walk func(string) error
	walk = func(dir string) error {
		return rootDirEntries(rootFS, dir, func(entry os.DirEntry) error {
			if err := ContextError(scanCtx); err != nil {
				return err
			}
			name := entry.Name()
			if dir != "" {
				name = dir + "/" + name
			}
			if excludes.Excluded(name) || ownedStageName(name) {
				return nil
			}
			if _, err := Relative(name); err != nil {
				// Windows cannot represent this name (reserved device name,
				// trailing dot/space, illegal character, or excessive length).
				// Skipping the entry keeps the rest of a Linux/macOS-derived
				// work tree usable; Plan.Skipped carries the warning to both
				// peers and to the final completion message.
				skippedName := name
				if prefix != "" {
					skippedName = prefix + "/" + name
				}
				skipped = append(skipped, skippedName)
				return nil
			}
			local := filepath.FromSlash(name)
			fi, err := entry.Info()
			if err != nil {
				return err
			}
			full := filepath.Join(rootFS.Name(), local)
			outputName := name
			if prefix != "" {
				outputName = prefix + "/" + name
			}
			if enumeratedLink(full, fi) || fi.Mode()&os.ModeSymlink != 0 {
				// Links can escape the project, form cycles, or require
				// privileges on the peer. Skip the link subtree and keep the
				// rest of the scan usable instead of failing the whole sync.
				skipped = append(skipped, outputName)
				return nil
			}
			fold := strings.ToLower(name)
			if _, ok := folded[fold]; ok {
				// Windows cannot hold both names. Keep the first deterministic
				// entry and report the other instead of failing the whole sync.
				skipped = append(skipped, outputName)
				return nil
			}
			folded[fold] = struct{}{}
			walked++
			if walked > maxManifestEntries {
				return fmt.Errorf("项目内容过多，最多检查 %d 个文件和文件夹", maxManifestEntries)
			}
			if fi.IsDir() {
				manifestMu.Lock()
				manifest[outputName] = Entry{Kind: "dir"}
				manifestMu.Unlock()
				if t.allow(false) {
					Report(report, "walk", walked, 0, outputName)
				}
				if err := walk(name); err != nil {
					return err
				}
				return nil
			}
			if !fi.Mode().IsRegular() {
				return fmt.Errorf("不支持的文件类型：%s", outputName)
			}
			f, err := rootFS.Open(local)
			if err != nil {
				return err
			}
			openInfo, statErr := f.Stat()
			if statErr != nil || !openInfo.Mode().IsRegular() || !os.SameFile(fi, openInfo) {
				f.Close()
				if statErr != nil {
					return statErr
				}
				return fmt.Errorf("扫描期间文件发生变化：%s", outputName)
			}
			fileIdentity := identityFile(f)
			entryValue := Entry{Kind: "file", Size: openInfo.Size(), MTime: openInfo.ModTime().UnixNano()}
			var filePath, stamp string
			if !metadata && cache != nil {
				filePath = filepath.Join(rootPath, local)
				stamp = fmt.Sprintf("%d|%d|%s", entryValue.Size, entryValue.MTime, fileIdentity)
			}
			var pending scanItem
			hasPending := false
			if !metadata {
				cacheHit := false
				if cache != nil {
					if hash, ok := cacheRead.get(filePath, stamp); ok && fileIdentity != "" {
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
			manifestMu.Lock()
			manifest[outputName] = entryValue
			if entryValue.Kind == "file" {
				fileCount++
				if entryValue.SHA != nil {
					completed++
				}
			}
			manifestMu.Unlock()
			if hasPending {
				select {
				case work <- pending:
				case <-scanCtx.Done():
					_ = pending.file.Close()
					return ContextError(scanCtx)
				}
			}
			if t.allow(false) {
				Report(report, "walk", walked, 0, outputName)
			}
			return nil
		})
	}
	e := walk("")
	if e != nil {
		cancel()
		finishWorkers()
		manifestMu.Lock()
		hashFailure := failure
		manifestMu.Unlock()
		if hashFailure != nil {
			return nil, nil, hashFailure
		}
		return nil, nil, e
	}
	close(work)
	workersWG.Wait()
	if cache != nil && !metadata {
		cacheRead.close()
		cacheRead = nil
		close(cacheRecords)
		cacheWG.Wait()
	}
	if failure != nil {
		return nil, nil, failure
	}
	if e = ContextError(scanCtx); e != nil {
		return nil, nil, e
	}
	manifestMu.Lock()
	total := fileCount
	done := completed
	manifestMu.Unlock()
	Report(report, "files", done, total, "")
	Report(report, "complete", total, total, "")
	return manifest, skipped, nil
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
