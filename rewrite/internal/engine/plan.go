package engine

import (
	"fmt"
	"path"
	"sort"
	"strings"
	"time"
)

func Scope(m Manifest, selections []string) Manifest {
	return ScopeWithExclusions(m, selections, nil)
}

// ScopeWithExclusions applies the most-specific include/exclude rule for each
// path. A more-specific selection can re-include a path below an excluded
// directory, which keeps tree selection compact even for very large projects.
func ScopeWithExclusions(m Manifest, selections, exclusions []string) Manifest {
	wanted := map[string]bool{}
	for _, selection := range selections {
		wanted[selection] = true
	}
	excluded := map[string]bool{}
	for _, selection := range exclusions {
		excluded[selection] = true
	}
	// Complete-project manifests are immutable after scanning. Reuse the map
	// instead of copying millions of entries just to represent the same scope.
	if wanted[""] && len(excluded) == 0 {
		return m
	}
	if len(wanted) == 1 && len(excluded) == 0 {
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
		include, depth := wanted[""], -1
		for candidate, currentDepth := name, 0; candidate != "."; candidate, currentDepth = path.Dir(candidate), currentDepth+1 {
			if wanted[candidate] && (depth < 0 || currentDepth < depth) {
				include, depth = true, currentDepth
			}
			if excluded[candidate] && (depth < 0 || currentDepth <= depth) {
				include, depth = false, currentDepth
			}
		}
		return include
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

func BuildPlanMode(source, target Manifest, selections []string, mirror, quick bool) (Plan, error) {
	return BuildPlanModeSkipped(source, target, selections, mirror, quick, nil, nil)
}

func mergeSkipped(groups ...[]string) []string {
	total := 0
	for _, group := range groups {
		for _, name := range group {
			if name != "" {
				total++
			}
		}
	}
	if total == 0 {
		return []string{}
	}
	seen := make(map[string]struct{}, total)
	out := make([]string, 0, total)
	for _, group := range groups {
		for _, name := range group {
			if name == "" {
				continue
			}
			if _, ok := seen[name]; ok {
				continue
			}
			seen[name] = struct{}{}
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

func skippedSet(skipped []string) map[string]struct{} {
	if len(skipped) == 0 {
		return nil
	}
	set := make(map[string]struct{}, len(skipped))
	for _, name := range skipped {
		if name != "" {
			set[name] = struct{}{}
		}
	}
	return set
}

func underSkipped(set map[string]struct{}, name string) bool {
	if len(set) == 0 {
		return false
	}
	for {
		if _, ok := set[name]; ok {
			return true
		}
		i := strings.LastIndexByte(name, '/')
		if i < 0 {
			return false
		}
		name = name[:i]
	}
}

func filterSkippedActions(actions []Action, skipped []string) []Action {
	set := skippedSet(skipped)
	if len(set) == 0 {
		return actions
	}
	out := actions[:0]
	for _, action := range actions {
		if underSkipped(set, action.Path) {
			continue
		}
		out = append(out, action)
	}
	return out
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

func sameCurrentForPlan(current, expected *Entry, quick bool) bool {
	if !quick || current == nil || expected == nil || current.Kind == "dir" {
		return sameForPlan(current, expected, quick)
	}
	// Locally read entries use portable precision. Old journals can still
	// contain the original APFS time, which is valid for the same file.
	return current.Kind == expected.Kind && current.Size == expected.Size &&
		current.MTime == manifestMTime(time.Unix(0, expected.MTime))
}

// BuildPlanModeSkipped is BuildPlanMode with link/reserved-name paths that
// were excluded from both manifests. Actions under those paths are removed so
// mirror mode cannot delete content behind a skipped link and a copy action
// cannot overwrite a skipped target link.
func BuildPlanModeSkipped(source, target Manifest, selections []string, mirror, quick bool, sourceSkipped, targetSkipped []string) (Plan, error) {
	return BuildPlanModeSkippedExcluded(source, target, selections, nil, mirror, quick, sourceSkipped, targetSkipped)
}

func withoutSkippedSubtrees(m Manifest, skipped map[string]struct{}) Manifest {
	if len(skipped) == 0 {
		return m
	}
	filtered := make(Manifest, len(m))
	for name, entry := range m {
		if !underSkipped(skipped, name) {
			filtered[name] = entry
		}
	}
	return filtered
}

func BuildPlanModeSkippedExcluded(source, target Manifest, selections, exclusions []string, mirror, quick bool, sourceSkipped, targetSkipped []string) (Plan, error) {
	if len(source) > maxManifestEntries || len(target) > maxManifestEntries || len(source)+len(target) > maxPlanEntries || len(selections) > 100_000 || len(exclusions) > 100_000 {
		return Plan{}, fmt.Errorf("文件清单过大")
	}
	p := Plan{Quick: quick, Source: ScopeWithExclusions(source, selections, exclusions), Target: ScopeWithExclusions(target, selections, exclusions), Selections: append([]string(nil), selections...), Exclusions: append([]string(nil), exclusions...), Mirror: mirror, Actions: []Action{}}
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
	for _, v := range exclusions {
		if v == "" {
			return p, fmt.Errorf("排除范围无效")
		}
		if _, e := Relative(v); e != nil {
			return p, e
		}
	}
	folded := make(map[string]string, len(p.Source))
	scoped := len(p.Source) < len(source) || len(p.Target) < len(target)
	caseConflicts := map[string]struct{}{}
	rememberConflict := func(previous, name string) {
		if previous != name {
			caseConflicts[previous] = struct{}{}
			caseConflicts[name] = struct{}{}
		}
	}
	for _, m := range []Manifest{p.Source, p.Target} {
		for name, entry := range m {
			if _, e := Relative(name); e != nil {
				return p, e
			}
			for candidate := name; candidate != "."; candidate = path.Dir(candidate) {
				fold := strings.ToLower(candidate)
				if previous, ok := folded[fold]; ok {
					rememberConflict(previous, candidate)
					break
				}
				folded[fold] = candidate
				if !scoped {
					break
				}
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
	if scoped {
		// A path selected on one device can still alias a path outside the
		// exact-case selection on the other device.
		for _, m := range []Manifest{source, target} {
			for name := range m {
				if previous, ok := folded[strings.ToLower(name)]; ok {
					rememberConflict(previous, name)
				}
			}
		}
	}
	var caseSkipped []string
	for name := range caseConflicts {
		caseSkipped = append(caseSkipped, name)
	}
	p.Source = withoutSkippedSubtrees(p.Source, caseConflicts)
	p.Target = withoutSkippedSubtrees(p.Target, caseConflicts)
	p.Skipped = mergeSkipped(sourceSkipped, targetSkipped, caseSkipped)
	names := make([]string, 0, len(p.Source))
	actionCapacity := 0
	deleteCount := 0
	for name, value := range p.Source {
		names = append(names, name)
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
		type extraEntry struct {
			name  string
			depth int
		}
		extra := make([]extraEntry, 0, deleteCount)
		for name := range p.Target {
			if _, ok := p.Source[name]; !ok {
				extra = append(extra, extraEntry{name: name, depth: strings.Count(name, "/")})
			}
		}
		sort.Slice(extra, func(i, j int) bool {
			if extra[i].depth == extra[j].depth {
				return extra[i].name < extra[j].name
			}
			return extra[i].depth > extra[j].depth
		})
		for _, entry := range extra {
			v := p.Target[entry.name]
			p.Actions = append(p.Actions, Action{entry.name, "delete", &v, nil})
		}
	}
	if len(p.Skipped) > 0 {
		p.Actions = filterSkippedActions(p.Actions, p.Skipped)
	}
	return p, nil
}

func ValidatePlan(p Plan, deferred bool) error {
	deferred = deferred || p.Quick
	if len(p.Source) > maxManifestEntries || len(p.Target) > maxManifestEntries || len(p.Source)+len(p.Target) > maxPlanEntries || len(p.Actions) > maxPlanEntries || len(p.Selections) > 100_000 || len(p.Exclusions) > 100_000 || len(p.Skipped) > maxPlanEntries {
		return fmt.Errorf("文件清单过大")
	}
	if p.Actions == nil {
		return fmt.Errorf("差异计划无效")
	}
	skipSet := skippedSet(p.Skipped)
	for _, name := range p.Skipped {
		if e := validateSkippedPath(name); e != nil {
			return e
		}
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
	for _, exclusion := range p.Exclusions {
		if exclusion == "" {
			return fmt.Errorf("排除范围无效")
		}
		if _, err := Relative(exclusion); err != nil {
			return err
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
		if underSkipped(skipSet, name) {
			continue
		}
		if index >= len(p.Actions) {
			if p.NoBulk && value.Kind == "file" {
				continue
			}
			return fmt.Errorf("差异计划不一致")
		}
		action := p.Actions[index]
		wantOp := "copy"
		if value.Kind == "dir" {
			wantOp = "mkdir"
		}
		if action.Path != name {
			missingCopy := p.NoBulk && wantOp == "copy" && (action.Op == "delete" || action.Path > name)
			if missingCopy {
				continue
			}
		}
		if action.Path != name || action.Op != wantOp || !equalEntry(action.Before, before) || !equalEntry(action.After, &value) || (previous != "" && name <= previous) {
			return fmt.Errorf("差异计划不一致")
		}
		previous = name
		index++
	}
	if p.Mirror {
		type extraEntry struct {
			name  string
			depth int
		}
		extra := make([]extraEntry, 0, len(p.Target))
		for name := range p.Target {
			if _, ok := p.Source[name]; !ok {
				extra = append(extra, extraEntry{name: name, depth: strings.Count(name, "/")})
			}
		}
		sort.Slice(extra, func(i, j int) bool {
			if extra[i].depth == extra[j].depth {
				return extra[i].name < extra[j].name
			}
			return extra[i].depth > extra[j].depth
		})
		for _, entry := range extra {
			name := entry.name
			if underSkipped(skipSet, name) {
				continue
			}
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
