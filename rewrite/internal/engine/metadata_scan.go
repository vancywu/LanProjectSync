package engine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Scan directory metadata in bounded batches without opening or reading every
// regular file. A single coordinator owns the manifest; directory workers never
// recursively enqueue work, so even wide/deep trees cannot deadlock the queue.
func scanMetadata(ctx context.Context, root *os.Root, prefix string, rules []string, workers int, report Reporter) (Manifest, []string, error) {
	if workers < 1 {
		workers = DefaultParallelFiles
	}
	workers = min(MaxParallelFiles, max(1, workers))
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type result struct {
		name          string
		entry         Entry
		skipped, done bool
		err           error
	}
	tasks := make(chan string)
	results := make(chan result, workers*256)
	excludes := newExcludeMatcher(rules)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			send := func(value result) bool {
				select {
				case results <- value:
					return true
				case <-ctx.Done():
					return false
				}
			}
			for dir := range tasks {
				err := rootDirEntries(root, dir, func(child os.DirEntry) error {
					if err := ContextError(ctx); err != nil {
						return err
					}
					name := child.Name()
					if dir != "" {
						name = dir + "/" + name
					}
					if excludes.Excluded(name) || syncSkipPath(name) {
						return nil
					}
					if _, err := Relative(name); err != nil {
						skippedName := name
						if prefix != "" {
							skippedName = prefix + "/" + name
						}
						if !send(result{name: skippedName, skipped: true}) {
							return ErrCancelled
						}
						return nil
					}
					local := filepath.FromSlash(name)
					var info os.FileInfo
					if err := retryScanIO(ctx, func() error {
						var infoErr error
						info, infoErr = child.Info()
						return infoErr
					}); err != nil {
						return err
					}
					if info.Mode()&os.ModeSymlink != 0 || enumeratedLink(filepath.Join(root.Name(), local), info) {
						skippedName := name
						if prefix != "" {
							skippedName = prefix + "/" + name
						}
						if !send(result{name: skippedName, skipped: true}) {
							return ErrCancelled
						}
						return nil
					}
					entry := Entry{Kind: "dir"}
					if !info.IsDir() {
						if !info.Mode().IsRegular() {
							return fmt.Errorf("不支持的文件类型：%s", name)
						}
						entry = Entry{Kind: "file", Size: info.Size(), MTime: manifestMTime(info.ModTime())}
					}
					if !send(result{name: name, entry: entry}) {
						return ErrCancelled
					}
					return nil
				})
				if !send(result{done: true, err: err}) {
					return
				}
			}
		}()
	}
	defer func() { cancel(); close(tasks); wg.Wait() }()
	manifest := Manifest{}
	folded := map[string]struct{}{}
	skipped := []string{}
	pending := []string{""}
	active := 0
	files := int64(0)
	throttled := throttle{}
	Report(report, "walk", 0, 0, "")
	for len(pending) > 0 || active > 0 {
		var dispatch chan string
		next := ""
		if len(pending) > 0 {
			dispatch, next = tasks, pending[0]
		}
		select {
		case <-ctx.Done():
			return nil, nil, ErrCancelled
		case dispatch <- next:
			pending[0] = ""
			pending = pending[1:]
			active++
		case value := <-results:
			if value.done {
				active--
				if value.err != nil {
					return nil, nil, value.err
				}
				continue
			}
			if value.skipped {
				skipped = append(skipped, value.name)
				continue
			}
			fold := strings.ToLower(value.name)
			if _, exists := folded[fold]; exists {
				skippedName := value.name
				if prefix != "" {
					skippedName = prefix + "/" + value.name
				}
				skipped = append(skipped, skippedName)
				continue
			}
			folded[fold] = struct{}{}
			if len(manifest) >= maxManifestEntries {
				return nil, nil, fmt.Errorf("项目内容过多，最多检查 %d 个文件和文件夹", maxManifestEntries)
			}
			name := value.name
			if prefix != "" {
				name = prefix + "/" + name
			}
			manifest[name] = value.entry
			if value.entry.Kind == "dir" {
				pending = append(pending, value.name)
			} else {
				files++
			}
			if throttled.allow(false) {
				Report(report, "walk", int64(len(manifest)), 0, name)
			}
		}
	}
	Report(report, "complete", files, files, "")
	return manifest, skipped, nil
}
