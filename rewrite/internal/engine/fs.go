package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	bolt "go.etcd.io/bbolt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf16"
)

func Relative(name string) (string, error) {
	if name == "" || strings.ContainsAny(name, "\\:\x00") || strings.HasPrefix(name, "/") {
		return "", fmt.Errorf("非法相对路径：%s", name)
	}
	parts := strings.Split(name, "/")
	if len(utf16.Encode([]rune(name))) > 32760 || len(parts) > 512 {
		return "", fmt.Errorf("路径过长或层级过深")
	}
	for _, part := range parts {
		if part == "" || part == "." || part == ".." || strings.HasSuffix(part, " ") || strings.HasSuffix(part, ".") || strings.ContainsAny(part, "<>\"|?*") {
			return "", fmt.Errorf("非法文件名：%s", name)
		}
		if len(utf16.Encode([]rune(part))) > 255 {
			return "", fmt.Errorf("文件名过长：%s", name)
		}
		for _, ch := range part {
			if ch < 32 {
				return "", fmt.Errorf("非法文件名：%s", name)
			}
		}
		stem := strings.ToUpper(strings.TrimRight(strings.SplitN(part, ".", 2)[0], " "))
		if stem == "CON" || stem == "PRN" || stem == "AUX" || stem == "NUL" || (len([]rune(stem)) == 4 && (strings.HasPrefix(stem, "COM") || strings.HasPrefix(stem, "LPT")) && strings.ContainsRune("123456789¹²³", []rune(stem)[3])) {
			return "", fmt.Errorf("Windows 保留名称：%s", name)
		}
	}
	return name, nil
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
	for _, part := range strings.Split(name, "/") {
		cur = filepath.Join(cur, part)
		info, e := os.Lstat(cur)
		if e == nil && linked(cur, info) {
			return "", fmt.Errorf("拒绝访问链接：%s", name)
		}
		if e != nil && !os.IsNotExist(e) {
			return "", e
		}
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

// RootSafe checks existing components while os.Root ensures that a component
// swapped after this check still cannot escape the pinned directory.
func RootSafe(root *os.Root, name string) (string, error) {
	local, err := RootName(name)
	if err != nil {
		return "", err
	}
	cur := ""
	for _, part := range strings.Split(name, "/") {
		if cur == "" {
			cur = part
		} else {
			cur = filepath.Join(cur, part)
		}
		info, statErr := root.Lstat(cur)
		if statErr == nil {
			if info.Mode()&os.ModeSymlink != 0 || linked(filepath.Join(root.Name(), cur), info) {
				return "", fmt.Errorf("拒绝访问链接：%s", name)
			}
			if cur != local && !info.IsDir() {
				return "", fmt.Errorf("路径中的父项不是目录：%s", name)
			}
		} else if !os.IsNotExist(statErr) {
			return "", statErr
		}
	}
	return local, nil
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
	if dir != "." {
		if err = root.MkdirAll(dir, 0700); err != nil {
			return err
		}
	}
	tmp := rootTempName(local)
	out, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, source)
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
	if err = root.Rename(tmp, local); err != nil {
		_ = root.Remove(tmp)
		return err
	}
	return nil
}

func RootCopy(ctx context.Context, sourceRoot *os.Root, sourceName string, targetRoot *os.Root, targetName string) error {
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
	return RootWrite(ctx, targetRoot, targetName, &contextReader{ctx: ctx, r: f}, 0600)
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
	copy(result[:], h.Sum(nil))
	return result, nil
}
func Excluded(name string, rules []string) bool {
	for _, rule := range rules {
		if hit, _ := globMatch(rule, name); hit {
			return true
		}
		for _, part := range strings.Split(name, "/") {
			if hit, _ := globMatch(rule, part); hit {
				return true
			}
		}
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

type Cache struct{ db *bolt.DB }

type cacheRecord struct {
	pathKey [32]byte
	stamp   string
	hash    string
}

func OpenCache(data string) (*Cache, error) {
	db, e := bolt.Open(filepath.Join(data, "scan-cache.bolt"), 0600, &bolt.Options{Timeout: time.Second})
	if e != nil {
		return nil, e
	}
	return &Cache{db}, nil
}
func (c *Cache) Close() {
	if c != nil {
		c.db.Close()
	}
}
func cachePathKey(path string) [32]byte {
	return sha256.Sum256([]byte(strings.ToLower(path)))
}

type cacheReader struct {
	mu    sync.RWMutex
	cache *Cache
	tx    *bolt.Tx
}

func (c *Cache) reader() *cacheReader {
	if c == nil {
		return nil
	}
	tx, err := c.db.Begin(false)
	if err != nil {
		return nil
	}
	return &cacheReader{cache: c, tx: tx}
}

func (r *cacheReader) close() {
	if r == nil {
		return
	}
	r.mu.Lock()
	if r.tx != nil {
		_ = r.tx.Rollback()
		r.tx = nil
	}
	r.mu.Unlock()
}

func (r *cacheReader) get(path string, stamp string) (string, bool) {
	if r == nil {
		return "", false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.tx == nil {
		return "", false
	}
	b := r.tx.Bucket([]byte("hashes-v2"))
	if b == nil {
		return "", false
	}
	key := cachePathKey(path)
	value := b.Get(key[:])
	if len(value) < len(stamp)+1+64 || value[len(stamp)] != '\n' || string(value[:len(stamp)]) != stamp {
		return "", false
	}
	hash := string(value[len(stamp)+1:])
	return hash, len(hash) == 64
}

// putBatch releases the long-lived read transaction before a bbolt commit.
// bbolt can need to remap its database file while committing; holding the scan
// snapshot across a whole directory walk can block this writer once its 2048
// record batch fills, eventually stalling the scan and hash queues.
func (r *cacheReader) putBatch(entries []cacheRecord) {
	if r == nil || r.cache == nil || len(entries) == 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.tx != nil {
		_ = r.tx.Rollback()
		r.tx = nil
	}
	r.cache.putBatch(entries)
	r.tx, _ = r.cache.db.Begin(false)
}

func (c *Cache) putBatch(entries []cacheRecord) {
	if c == nil || len(entries) == 0 {
		return
	}
	_ = c.db.Update(func(tx *bolt.Tx) error {
		b, err := tx.CreateBucketIfNotExists([]byte("hashes-v2"))
		if err != nil {
			return err
		}
		for _, entry := range entries {
			value := make([]byte, 0, len(entry.stamp)+1+len(entry.hash))
			value = append(value, entry.stamp...)
			value = append(value, '\n')
			value = append(value, entry.hash...)
			if err := b.Put(entry.pathKey[:], value); err != nil {
				return err
			}
		}
		return nil
	})
}

type scanItem struct {
	name, local      string
	cachePath, stamp string
	info             os.FileInfo
	identity         string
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
	before, err := root.Stat(name)
	if err != nil {
		return err
	}
	if !before.IsDir() {
		return fmt.Errorf("不是目录")
	}
	dir, err := root.OpenRoot(name)
	if err != nil {
		return err
	}
	defer dir.Close()
	after, err := dir.Stat(".")
	if err != nil || !os.SameFile(before, after) {
		if err != nil {
			return err
		}
		return fmt.Errorf("目录在扫描期间发生变化")
	}
	f, err := dir.Open(".")
	if err != nil {
		return err
	}
	defer f.Close()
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
					sha, hashErr := RootHashArray(scanCtx, rootFS, item.local)
					after, statErr := rootFS.Lstat(filepath.FromSlash(item.local))
					if hashErr == nil && (statErr != nil || after.Size() != item.info.Size() || after.ModTime() != item.info.ModTime() || linked(filepath.Join(rootFS.Name(), filepath.FromSlash(item.local)), after) || after.Mode()&os.ModeSymlink != 0) {
						hashErr = fmt.Errorf("扫描期间文件发生变化：%s", item.name)
					}
					if hashErr == nil && item.identity != "" {
						file, openErr := rootFS.Open(filepath.FromSlash(item.local))
						if openErr != nil {
							hashErr = openErr
						} else {
							currentInfo, currentErr := file.Stat()
							currentIdentity := identityFile(file)
							_ = file.Close()
							if currentErr != nil || !os.SameFile(after, currentInfo) || currentIdentity != item.identity {
								hashErr = fmt.Errorf("扫描期间文件发生变化：%s", item.name)
							}
						}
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
			if Excluded(name, rules) || ownedStageName(name) {
				return nil
			}
			if _, err := Relative(name); err != nil {
				if strings.Contains(err.Error(), "保留名称") {
					skipped = append(skipped, name)
					return nil
				}
				return err
			}
			local := filepath.FromSlash(name)
			fi, err := rootFS.Lstat(local)
			if err != nil {
				return err
			}
			full := filepath.Join(rootFS.Name(), local)
			if linked(full, fi) || fi.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("项目含链接，请排除后重试：%s", name)
			}
			fold := strings.ToLower(name)
			if _, ok := folded[fold]; ok {
				return fmt.Errorf("文件名大小写冲突：%s", name)
			}
			folded[fold] = struct{}{}
			walked++
			if walked > maxManifestEntries {
				return fmt.Errorf("项目内容过多，最多检查 %d 个文件和文件夹", maxManifestEntries)
			}
			outputName := name
			if prefix != "" {
				outputName = prefix + "/" + name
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
			if err := f.Close(); err != nil {
				return err
			}
			entryValue := Entry{Kind: "file", Size: openInfo.Size(), MTime: openInfo.ModTime().UnixNano()}
			filePath := filepath.Join(rootPath, local)
			stamp := fmt.Sprintf("%d|%d|%s", entryValue.Size, entryValue.MTime, fileIdentity)
			var pending *scanItem
			if !metadata {
				if hash, ok := cacheRead.get(filePath, stamp); ok && fileIdentity != "" {
					entryValue.SHA = HashPtr(hash)
				} else {
					item := scanItem{name: outputName, local: name, cachePath: filePath, stamp: stamp, info: openInfo, identity: fileIdentity}
					pending = &item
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
			if pending != nil {
				select {
				case work <- *pending:
				case <-scanCtx.Done():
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
	return ScanSelectedMode(ctx, root, name, rules, cache, report, false)
}
func ScanSelectedMode(ctx context.Context, root, name string, rules []string, cache *Cache, report Reporter, metadata bool) (Manifest, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	select {
	case scanSlots <- struct{}{}:
		defer func() { <-scanSlots }()
	case <-ctx.Done():
		return nil, ErrCancelled
	}
	rootFS, e := OpenSafeRoot(root)
	if e != nil {
		return nil, e
	}
	defer rootFS.Close()
	local, e := RootSafe(rootFS, name)
	if e != nil {
		return nil, e
	}
	fi, e := rootFS.Lstat(local)
	if os.IsNotExist(e) {
		Report(report, "complete", 0, 0, "")
		return Manifest{}, nil
	}
	if e != nil {
		return nil, e
	}
	if linked(filepath.Join(rootFS.Name(), local), fi) || fi.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("拒绝访问链接")
	}
	if !fi.IsDir() {
		if !fi.Mode().IsRegular() {
			return nil, fmt.Errorf("不支持的文件类型：%s", name)
		}
		if metadata {
			entry, err := CurrentMetadataAt(rootFS, name)
			if err != nil {
				return nil, err
			}
			if entry == nil {
				return nil, fmt.Errorf("扫描期间文件已消失")
			}
			return Manifest{name: *entry}, nil
		}
		file, e := rootFS.Open(local)
		if e != nil {
			return nil, e
		}
		opened, e := file.Stat()
		if e != nil || !opened.Mode().IsRegular() || !os.SameFile(fi, opened) {
			file.Close()
			if e != nil {
				return nil, e
			}
			return nil, fmt.Errorf("扫描期间文件发生变化：%s", name)
		}
		beforeIdentity := identityFile(file)
		hash, e := hashReader(ctx, file)
		file.Close()
		if e != nil {
			return nil, e
		}
		after, e := rootFS.Lstat(local)
		if e != nil || linked(filepath.Join(rootFS.Name(), local), after) || after.Mode()&os.ModeSymlink != 0 || !after.Mode().IsRegular() || after.Size() != opened.Size() || after.ModTime() != opened.ModTime() {
			return nil, fmt.Errorf("扫描期间文件发生变化：%s", name)
		}
		if beforeIdentity != "" {
			current, openErr := rootFS.Open(local)
			if openErr != nil {
				return nil, openErr
			}
			currentInfo, statErr := current.Stat()
			currentIdentity := identityFile(current)
			current.Close()
			if statErr != nil || !os.SameFile(after, currentInfo) || currentIdentity != beforeIdentity {
				return nil, fmt.Errorf("扫描期间文件发生变化：%s", name)
			}
		}
		return Manifest{name: Entry{Kind: "file", Size: opened.Size(), SHA: HashPtr(hash), MTime: opened.ModTime().UnixNano()}}, nil
	}
	subRoot, e := rootFS.OpenRoot(local)
	if e != nil {
		return nil, e
	}
	defer subRoot.Close()
	opened, e := subRoot.Stat(".")
	if e != nil || !os.SameFile(fi, opened) {
		return nil, fmt.Errorf("扫描期间目录发生变化：%s", name)
	}
	m, _, e := scanAt(ctx, subRoot, name, filepath.Join(rootFS.Name(), local), rules, metadata, 16, cache, report)
	if e != nil {
		return nil, e
	}
	m[name] = Entry{Kind: "dir"}
	return m, nil
}
func Scope(m Manifest, selections []string) Manifest {
	wanted := map[string]bool{}
	for _, selection := range selections {
		wanted[selection] = true
	}
	// Complete-project manifests are immutable after scanning. Reuse the map
	// instead of copying millions of entries just to represent the same scope.
	if wanted[""] {
		return m
	}
	if len(wanted) == 1 {
		for selection := range wanted {
			alreadyScoped := true
			for name := range m {
				if name != selection && !strings.HasPrefix(name, selection+"/") {
					alreadyScoped = false
					break
				}
			}
			if alreadyScoped {
				return m
			}
		}
	}
	selected := func(name string) bool {
		for candidate := name; candidate != "."; candidate = path.Dir(candidate) {
			if wanted[candidate] {
				return true
			}
		}
		return false
	}
	capacity := 0
	if len(m) > 100_000 {
		for name := range m {
			if selected(name) {
				capacity++
			}
		}
	}
	out := make(Manifest, capacity)
	for name, entry := range m {
		if selected(name) {
			out[name] = entry
		}
	}
	return out
}

func Same(a, b *Entry) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a.Kind != b.Kind {
		return false
	}
	if a.Kind == "dir" {
		return true
	}
	if a.Size != b.Size {
		return false
	}
	if a.SHA == nil || b.SHA == nil {
		return a.SHA == nil && b.SHA == nil
	}
	return *a.SHA == *b.SHA
}
func Equivalent(a, b Manifest) bool {
	if len(a) != len(b) {
		return false
	}
	for p, v := range a {
		w, ok := b[p]
		if !ok || !Same(&v, &w) {
			return false
		}
	}
	return true
}
func BuildPlan(source, target Manifest, selections []string, mirror bool) (Plan, error) {
	return BuildPlanMode(source, target, selections, mirror, false)
}

// Quick plans always use metadata for deciding which paths change. The decision
// must stay stable when transfer/backup later supplies their actual digests.
func sameForPlan(a, b *Entry, quick bool) bool {
	if !quick {
		return Same(a, b)
	}
	if a == nil || b == nil {
		return a == b
	}
	return a.Kind == b.Kind && (a.Kind == "dir" || a.Size == b.Size && a.MTime == b.MTime)
}

func BuildPlanMode(source, target Manifest, selections []string, mirror, quick bool) (Plan, error) {
	if len(source) > maxManifestEntries || len(target) > maxManifestEntries || len(source)+len(target) > maxPlanEntries || len(selections) > 100_000 {
		return Plan{}, fmt.Errorf("文件清单过大")
	}
	p := Plan{Quick: quick, Source: Scope(source, selections), Target: Scope(target, selections), Selections: append([]string(nil), selections...), Mirror: mirror, Actions: []Action{}}
	if len(selections) == 0 {
		return p, fmt.Errorf("请选择同步范围")
	}
	for _, v := range selections {
		if v != "" {
			if _, e := Relative(v); e != nil {
				return p, e
			}
		}
	}
	names := make([]string, 0, len(p.Source))
	folded := make(map[string]string, len(p.Source))
	for name := range p.Source {
		names = append(names, name)
	}
	for _, m := range []Manifest{p.Source, p.Target} {
		for name, entry := range m {
			if _, e := Relative(name); e != nil {
				return p, e
			}
			fold := strings.ToLower(name)
			if old, ok := folded[fold]; ok && old != name {
				return p, fmt.Errorf("两端文件名大小写冲突")
			}
			if _, ok := folded[fold]; !ok {
				folded[fold] = name
			}
			if entry.Kind != "file" && entry.Kind != "dir" || entry.Size < 0 {
				return p, fmt.Errorf("文件清单无效")
			}
			for parent := path.Dir(name); parent != "."; parent = path.Dir(parent) {
				if e, ok := m[parent]; ok && e.Kind != "dir" {
					return p, fmt.Errorf("文件清单含父路径类型冲突")
				}
			}
		}
	}
	actionCapacity := 0
	deleteCount := 0
	for name, value := range p.Source {
		var before *Entry
		if target, ok := p.Target[name]; ok {
			before = &target
		}
		if !sameForPlan(&value, before, quick) {
			actionCapacity++
		}
	}
	if mirror {
		for name := range p.Target {
			if _, ok := p.Source[name]; !ok {
				actionCapacity++
				deleteCount++
			}
		}
	}
	p.Actions = make([]Action, 0, actionCapacity)
	sort.Strings(names)
	for _, name := range names {
		v := p.Source[name]
		var before *Entry
		if w, ok := p.Target[name]; ok {
			before = &w
			if w.Kind != v.Kind {
				return p, fmt.Errorf("文件与文件夹类型冲突：%s", name)
			}
		}
		if !sameForPlan(&v, before, quick) {
			op := "copy"
			if v.Kind == "dir" {
				op = "mkdir"
			}
			p.Actions = append(p.Actions, Action{name, op, before, &v})
		}
	}
	if mirror {
		extra := make([]string, 0, deleteCount)
		for name := range p.Target {
			if _, ok := p.Source[name]; !ok {
				extra = append(extra, name)
			}
		}
		sort.Slice(extra, func(i, j int) bool {
			a, b := strings.Count(extra[i], "/"), strings.Count(extra[j], "/")
			if a == b {
				return extra[i] < extra[j]
			}
			return a > b
		})
		for _, name := range extra {
			v := p.Target[name]
			p.Actions = append(p.Actions, Action{name, "delete", &v, nil})
		}
	}
	return p, nil
}
func ValidatePlan(p Plan, deferred bool) error {
	deferred = deferred || p.Quick
	if len(p.Source) > maxManifestEntries || len(p.Target) > maxManifestEntries || len(p.Source)+len(p.Target) > maxPlanEntries || len(p.Actions) > maxPlanEntries || len(p.Selections) > 100_000 {
		return fmt.Errorf("文件清单过大")
	}
	if p.Actions == nil {
		return fmt.Errorf("差异计划无效")
	}
	const maxInt64 = int64(1<<63 - 1)
	total := int64(0)
	folded := make(map[string]string, len(p.Source))
	for _, m := range []Manifest{p.Source, p.Target} {
		for name, v := range m {
			if _, e := Relative(name); e != nil {
				return e
			}
			fold := strings.ToLower(name)
			if old, ok := folded[fold]; ok && old != name {
				return fmt.Errorf("两端文件名大小写冲突")
			}
			if _, ok := folded[fold]; !ok {
				folded[fold] = name
			}
			if v.Kind == "dir" && (v.Size != 0 || v.SHA != nil || v.MTime != 0) {
				return fmt.Errorf("目录元数据无效")
			}
			if v.Kind == "file" {
				if v.Size < 0 || v.Size > 1<<50 || v.SHA == nil && !deferred {
					return fmt.Errorf("文件元数据无效")
				}
				if v.Size > maxInt64-total {
					return fmt.Errorf("文件总大小超出支持范围")
				}
				total += v.Size
			}
			for parent := path.Dir(name); parent != "."; parent = path.Dir(parent) {
				if entry, ok := m[parent]; ok && entry.Kind != "dir" {
					return fmt.Errorf("文件清单含父路径类型冲突")
				}
			}
		}
	}
	if len(p.Selections) == 0 {
		return fmt.Errorf("请选择同步范围")
	}
	for _, selection := range p.Selections {
		if selection != "" {
			if _, err := Relative(selection); err != nil {
				return err
			}
		}
	}
	// Verify actions in the deterministic BuildPlan order without constructing
	// another full action slice, which previously doubled peak memory for huge
	// approvals.
	equalEntry := func(actual *Entry, expected *Entry) bool {
		if actual == nil || expected == nil {
			return actual == expected
		}
		if actual.Kind != expected.Kind || actual.Size != expected.Size || actual.MTime != expected.MTime {
			return false
		}
		if actual.SHA == nil || expected.SHA == nil {
			return actual.SHA == nil && expected.SHA == nil
		}
		return *actual.SHA == *expected.SHA
	}
	index := 0
	previous := ""
	for _, name := range sortedManifestNames(p.Source) {
		value := p.Source[name]
		var before *Entry
		if target, ok := p.Target[name]; ok {
			if target.Kind != value.Kind {
				return fmt.Errorf("文件与文件夹类型冲突：%s", name)
			}
			before = &target
		}
		if sameForPlan(&value, before, p.Quick) {
			continue
		}
		if index >= len(p.Actions) {
			return fmt.Errorf("差异计划不一致")
		}
		action := p.Actions[index]
		wantOp := "copy"
		if value.Kind == "dir" {
			wantOp = "mkdir"
		}
		if action.Path != name || action.Op != wantOp || !equalEntry(action.Before, before) || !equalEntry(action.After, &value) || (previous != "" && name <= previous) {
			return fmt.Errorf("差异计划不一致")
		}
		previous = name
		index++
	}
	if p.Mirror {
		extra := make([]string, 0)
		for name := range p.Target {
			if _, ok := p.Source[name]; !ok {
				extra = append(extra, name)
			}
		}
		sort.Slice(extra, func(i, j int) bool {
			a, b := strings.Count(extra[i], "/"), strings.Count(extra[j], "/")
			if a == b {
				return extra[i] < extra[j]
			}
			return a > b
		})
		for _, name := range extra {
			if index >= len(p.Actions) {
				return fmt.Errorf("差异计划不一致")
			}
			before := p.Target[name]
			action := p.Actions[index]
			if action.Path != name || action.Op != "delete" || !equalEntry(action.Before, &before) || action.After != nil {
				return fmt.Errorf("差异计划不一致")
			}
			index++
		}
	}
	if index != len(p.Actions) {
		return fmt.Errorf("差异计划不一致")
	}
	return nil
}

func sortedManifestNames(manifest Manifest) []string {
	names := make([]string, 0, len(manifest))
	for name := range manifest {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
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
	buf := make([]byte, Chunk)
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
	return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}

func ownedStageName(name string) bool {
	for _, prefix := range []string{".lps-transfer-", ".lps-rollback-"} {
		if strings.HasPrefix(name, prefix) && len(name) == len(prefix)+32 {
			_, err := hex.DecodeString(strings.TrimPrefix(name, prefix))
			return err == nil
		}
	}
	return false
}

func ValidateRoot(root string) error { return rootValid(root) }

func globMatch(rule, name string) (bool, error) {
	// Python fnmatch compatibility: an asterisk also matches path separators.
	rule = strings.ReplaceAll(strings.ReplaceAll(rule, "/", "\x01"), "[!", "[^")
	return path.Match(rule, strings.ReplaceAll(name, "/", "\x01"))
}
