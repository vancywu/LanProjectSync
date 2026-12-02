package engine

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
)

// newTreeActions groups approved actions under their outermost new directory.
func newTreeActions(actions []Action) map[string][]int {
	newDirs := make(map[string]bool)
	for _, action := range actions {
		if action.Op == "mkdir" && action.Before == nil {
			newDirs[action.Path] = true
		}
	}
	groups := make(map[string][]int)
	if len(newDirs) == 0 {
		return groups
	}
	for i, action := range actions {
		outermost := ""
		for parent := action.Path; parent != "."; parent = path.Dir(parent) {
			if newDirs[parent] {
				outermost = parent
			}
		}
		if outermost != "" {
			groups[outermost] = append(groups[outermost], i)
		}
	}
	return groups
}

var errUnexpectedStageEntry = errors.New("暂存目录含未获批内容")

func exactNewTree(ctx context.Context, root *os.Root, name string, entries map[string]bool) (bool, error) {
	matched := 1 // the root directory itself
	var walk func(string) error
	walk = func(dir string) error {
		return rootDirEntries(root, filepath.FromSlash(dir), func(entry os.DirEntry) error {
			if err := ContextError(ctx); err != nil {
				return err
			}
			rel := path.Join(dir, entry.Name())
			wantDir, ok := entries[rel]
			if !ok || wantDir && !entry.IsDir() || !wantDir && !entry.Type().IsRegular() {
				return errUnexpectedStageEntry
			}
			matched++
			if wantDir {
				return walk(rel)
			}
			return nil
		})
	}
	err := walk(name)
	if errors.Is(err, errUnexpectedStageEntry) || os.IsNotExist(err) {
		return false, nil
	}
	return matched == len(entries), err
}

// promoteNewTrees uses ordinary recovery intents for a directory rename. Each
// file retains its normal history entry, and existing or mixed trees still use
// the individual operations below.
func (r *applyRun) promoteNewTrees(writer *bufio.Writer, dirtyDirs map[string]struct{}) ([]bool, error) {
	if r.plan.NoBulk {
		return nil, nil
	}
	groups := newTreeActions(r.plan.Actions)
	names := make([]string, 0, len(groups))
	for name, indexes := range groups {
		if len(indexes) >= 8 {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	var promoted []bool
	for _, name := range names {
		if err := ContextError(r.ctx); err != nil {
			return nil, err
		}
		target, err := RootSafe(r.projectFS, name)
		if err != nil {
			continue
		}
		if _, err = r.projectFS.Lstat(target); !os.IsNotExist(err) {
			continue
		}
		if parent := filepath.Dir(target); parent != "." {
			if info, err := r.projectFS.Lstat(parent); err != nil || !info.IsDir() {
				continue
			}
		}
		indexes := groups[name]
		entries := make(map[string]bool, len(indexes))
		for _, index := range indexes {
			action := r.plan.Actions[index]
			if action.Before != nil || action.Op == "delete" {
				break
			}
			entries[action.Path] = action.Op == "mkdir"
		}
		if len(entries) != len(indexes) {
			continue
		}
		created := true
		for rel, isDir := range entries {
			if isDir {
				if err = asUser(func() error { return r.stageFS.MkdirAll(filepath.FromSlash(rel), 0700) }); err != nil {
					created = false
					break
				}
			}
		}
		if !created {
			continue
		}
		if exact, err := exactNewTree(r.ctx, r.stageFS, name, entries); err != nil || !exact {
			if r.ctx.Err() != nil {
				return nil, ContextError(r.ctx)
			}
			continue
		}
		sort.Slice(indexes, func(i, j int) bool { return r.plan.Actions[indexes[i]].Path < r.plan.Actions[indexes[j]].Path })
		start, err := r.stream.Seek(0, io.SeekCurrent)
		if err != nil {
			return nil, err
		}
		encoder := json.NewEncoder(writer)
		for _, index := range indexes {
			if err := encoder.Encode(Intent{Action: index}); err != nil {
				return nil, err
			}
		}
		if err = writer.Flush(); err != nil {
			return nil, err
		}
		if err = r.stream.Sync(); err != nil {
			return nil, err
		}
		from := filepath.Join(r.stageRoot, target)
		if _, err = retryFileAction(r.ctx, r.retries, func() error {
			return asUser(func() error { return renameRoot(r.projectFS, from, target) })
		}); err != nil {
			// A failed rename left the tree staged. Remove its intents before
			// falling back to the normal per-file transaction.
			if err := r.stream.Truncate(start); err != nil {
				return nil, err
			}
			if _, err := r.stream.Seek(start, io.SeekStart); err != nil {
				return nil, err
			}
			if err := r.stream.Sync(); err != nil {
				return nil, err
			}
			continue
		}
		if promoted == nil {
			promoted = make([]bool, len(r.plan.Actions))
		}
		for _, index := range indexes {
			promoted[index] = true
		}
		dirtyDirs[filepath.Join(r.projectFS.Name(), filepath.Dir(target))] = struct{}{}
		r.applied += len(indexes)
		Report(r.report, "apply", int64(r.applied), int64(len(r.plan.Actions)), name)
	}
	return promoted, nil
}
