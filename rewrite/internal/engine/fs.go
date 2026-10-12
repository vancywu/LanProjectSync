package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	bolt "go.etcd.io/bbolt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

func Relative(name string) (string, error) {
	if name == "" || strings.ContainsAny(name, "\\:\x00") || strings.HasPrefix(name, "/") {
		return "", fmt.Errorf("非法相对路径：%s", name)
	}
	for _, part := range strings.Split(name, "/") {
		if part == "" || part == "." || part == ".." || strings.HasSuffix(part, " ") || strings.HasSuffix(part, ".") || strings.ContainsAny(part, "<>\"|?*") {
			return "", fmt.Errorf("非法文件名：%s", name)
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
	h := sha256.New()
	b := make([]byte, Chunk)
	for {
		if e = ContextError(ctx); e != nil {
			return "", e
		}
		n, e := f.Read(b)
		if n > 0 {
			h.Write(b[:n])
		}
		if e == io.EOF {
			break
		}
		if e != nil {
			return "", e
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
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
func (c *Cache) get(key string) (string, bool) {
	if c == nil {
		return "", false
	}
	var v string
	c.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("hashes"))
		if b != nil {
			v = string(b.Get([]byte(key)))
		}
		return nil
	})
	return v, len(v) == 64
}
func (c *Cache) put(entries map[string]string) {
	if c == nil {
		return
	}
	c.db.Update(func(tx *bolt.Tx) error {
		b, e := tx.CreateBucketIfNotExists([]byte("hashes"))
		if e != nil {
			return e
		}
		for k, v := range entries {
			prefix := strings.SplitN(k, "|", 2)[0] + "|"
			cursor := b.Cursor()
			for old, _ := cursor.Seek([]byte(prefix)); old != nil && strings.HasPrefix(string(old), prefix); old, _ = cursor.Next() {
				if string(old) != k {
					if err := cursor.Delete(); err != nil {
						return err
					}
				}
			}
			if e = b.Put([]byte(k), []byte(v)); e != nil {
				return e
			}
		}
		return nil
	})
}

type scanItem struct {
	name, file, key string
	info            os.FileInfo
}

func Scan(ctx context.Context, root string, rules []string, metadata bool, workers int, cache *Cache, report Reporter) (Manifest, []string, error) {
	root, _ = filepath.Abs(root)
	if e := rootValid(root); e != nil {
		return nil, nil, e
	}
	manifest := Manifest{}
	skipped := []string{}
	items := []scanItem{}
	folded := map[string]string{}
	walked := int64(0)
	t := throttle{}
	Report(report, "walk", 0, 0, "")
	e := filepath.WalkDir(root, func(file string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if e = ContextError(ctx); e != nil {
			return e
		}
		if file == root {
			return nil
		}
		rel, e := filepath.Rel(root, file)
		if e != nil {
			return e
		}
		name := filepath.ToSlash(rel)
		if Excluded(name, rules) || ownedStageName(name) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if _, e = Relative(name); e != nil {
			if strings.Contains(e.Error(), "保留名称") {
				skipped = append(skipped, name)
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			return e
		}
		fi, e := d.Info()
		if e != nil {
			return e
		}
		if linked(file, fi) {
			return fmt.Errorf("项目含链接，请排除后重试：%s", name)
		}
		fold := strings.ToLower(name)
		if old, ok := folded[fold]; ok && old != name {
			return fmt.Errorf("文件名大小写冲突：%s", name)
		}
		folded[fold] = name
		walked++
		if fi.IsDir() {
			manifest[name] = Entry{Kind: "dir"}
		} else if fi.Mode().IsRegular() {
			entry := Entry{Kind: "file", Size: fi.Size(), MTime: fi.ModTime().UnixNano()}
			fileIdentity := identity(file, fi)
			key := strings.ToLower(file) + "|" + strconv.FormatInt(entry.Size, 10) + "|" + strconv.FormatInt(entry.MTime, 10) + "|" + fileIdentity
			if !metadata {
				if hash, ok := cache.get(key); ok && fileIdentity != "" {
					entry.SHA = HashPtr(hash)
				} else {
					items = append(items, scanItem{name, file, key, fi})
				}
			}
			manifest[name] = entry
		} else {
			return fmt.Errorf("不支持的文件类型：%s", name)
		}
		if t.allow(false) {
			Report(report, "walk", walked, 0, name)
		}
		return nil
	})
	if e != nil {
		return nil, nil, e
	}
	total := int64(0)
	for _, v := range manifest {
		if v.Kind == "file" {
			total++
		}
	}
	completed := total - int64(len(items))
	Report(report, "files", completed, total, "")
	if len(items) > 0 {
		if workers < 1 {
			workers = 16
		}
		if workers > 16 {
			workers = 16
		}
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		work := make(chan scanItem)
		var wg sync.WaitGroup
		var mu sync.Mutex
		hashes := map[string]string{}
		var failure error
		for i := 0; i < workers; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for item := range work {
					sha, e := Hash(ctx, item.file)
					after, ae := os.Lstat(item.file)
					if e == nil && (ae != nil || after.Size() != item.info.Size() || after.ModTime() != item.info.ModTime() || linked(item.file, after)) {
						e = fmt.Errorf("扫描期间文件发生变化：%s", item.name)
					}
					mu.Lock()
					if e != nil {
						if failure == nil {
							failure = e
							cancel()
						}
					} else {
						v := manifest[item.name]
						v.SHA = HashPtr(sha)
						manifest[item.name] = v
						if identity(item.file, after) != "" {
							hashes[item.key] = sha
						}
						completed++
						if t.allow(completed == total) {
							Report(report, "files", completed, total, item.name)
						}
					}
					mu.Unlock()
				}
			}()
		}
		for _, item := range items {
			select {
			case work <- item:
			case <-ctx.Done():
				break
			}
		}
		close(work)
		wg.Wait()
		if failure != nil {
			return nil, nil, failure
		}
		cache.put(hashes)
	}
	if e = ContextError(ctx); e != nil {
		return nil, nil, e
	}
	Report(report, "complete", total, total, "")
	return manifest, skipped, nil
}
func ScanSelected(ctx context.Context, root, name string, rules []string, cache *Cache, report Reporter) (Manifest, error) {
	file, e := Safe(root, name)
	if e != nil {
		return nil, e
	}
	fi, e := os.Lstat(file)
	if os.IsNotExist(e) {
		Report(report, "complete", 0, 0, "")
		return Manifest{}, nil
	}
	if e != nil {
		return nil, e
	}
	if linked(file, fi) {
		return nil, fmt.Errorf("拒绝访问链接")
	}
	if !fi.IsDir() {
		hash, e := Hash(ctx, file)
		if e != nil {
			return nil, e
		}
		return Manifest{name: Entry{Kind: "file", Size: fi.Size(), SHA: HashPtr(hash), MTime: fi.ModTime().UnixNano()}}, nil
	}
	m, _, e := Scan(ctx, file, rules, false, 16, cache, report)
	if e != nil {
		return nil, e
	}
	out := Manifest{name: Entry{Kind: "dir"}}
	for p, v := range m {
		out[name+"/"+p] = v
	}
	return out, nil
}
func Scope(m Manifest, selections []string) Manifest {
	out := Manifest{}
	wanted := map[string]bool{}
	for _, selection := range selections {
		wanted[selection] = true
	}
	for name, entry := range m {
		if wanted[""] {
			out[name] = entry
			continue
		}
		for candidate := name; candidate != "."; candidate = path.Dir(candidate) {
			if wanted[candidate] {
				out[name] = entry
				break
			}
		}
	}
	return out
}

func Same(a, b *Entry) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Kind == b.Kind && (a.Kind == "dir" || a.Size == b.Size && a.Hash() == b.Hash())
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
	p := Plan{Source: Scope(source, selections), Target: Scope(target, selections), Selections: selections, Mirror: mirror, Actions: []Action{}}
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
	names := []string{}
	folded := map[string]string{}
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
			folded[fold] = name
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
		if !Same(&v, before) {
			op := "copy"
			if v.Kind == "dir" {
				op = "mkdir"
			}
			p.Actions = append(p.Actions, Action{name, op, before, &v})
		}
	}
	if mirror {
		extra := []string{}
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
	if len(p.Source)+len(p.Target) > 5000000 || len(p.Selections) > 100000 {
		return fmt.Errorf("文件清单过大")
	}
	total := int64(0)
	for _, m := range []Manifest{p.Source, p.Target} {
		for name, v := range m {
			if _, e := Relative(name); e != nil {
				return e
			}
			if v.Kind == "file" {
				if v.Size < 0 || v.Size > 1<<50 || v.SHA == nil && !deferred || v.SHA != nil && len(v.Hash()) != 64 {
					return fmt.Errorf("文件元数据无效")
				}
				if v.SHA != nil {
					if _, err := hex.DecodeString(v.Hash()); err != nil {
						return fmt.Errorf("文件校验值无效")
					}
				}
				total += v.Size
				if total < 0 {
					return fmt.Errorf("文件清单过大")
				}
			}
		}
	}
	rebuilt, e := BuildPlan(p.Source, p.Target, p.Selections, p.Mirror)
	if e != nil {
		return e
	}
	a, _ := json.Marshal(rebuilt)
	b, _ := json.Marshal(p)
	if string(a) != string(b) {
		return fmt.Errorf("差异计划不一致")
	}
	return nil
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
	if !strings.HasPrefix(name, ".lps-transfer-") || len(name) != len(".lps-transfer-")+32 {
		return false
	}
	_, err := hex.DecodeString(strings.TrimPrefix(name, ".lps-transfer-"))
	return err == nil
}

func ValidateRoot(root string) error { return rootValid(root) }

func globMatch(rule, name string) (bool, error) {
	// Python fnmatch compatibility: an asterisk also matches path separators.
	rule = strings.ReplaceAll(strings.ReplaceAll(rule, "/", "\x01"), "[!", "[^")
	return path.Match(rule, strings.ReplaceAll(name, "/", "\x01"))
}
