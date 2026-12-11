package engine

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCacheReplacesStaleMetadataWithoutGrowingPerVersion(t *testing.T) {
	cache, err := OpenCache(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cache.Close)
	path := "root/project/file"
	unrelatedPath := "root/project/files"
	cache.putBatch([]cacheRecord{
		{pathKey: cachePathKey(path), stamp: "10|1|old-id", hash: strings.Repeat("a", 64)},
		{pathKey: cachePathKey(unrelatedPath), stamp: "10|1|same-id", hash: strings.Repeat("b", 64)},
	})
	cache.putBatch([]cacheRecord{{pathKey: cachePathKey(path), stamp: "12|2|new-id", hash: strings.Repeat("c", 64)}})
	reader := cache.reader()
	defer reader.close()
	if _, ok := reader.get(path, "10|1|old-id"); ok {
		t.Fatal("stale content hash remains after metadata changed")
	}
	if _, ok := reader.get(path, "12|2|new-id"); !ok {
		t.Fatal("new content hash was not saved")
	}
	if _, ok := reader.get(unrelatedPath, "10|1|same-id"); !ok {
		t.Fatal("updating a similarly prefixed path removed an unrelated entry")
	}
}

func TestScopeAndPlanAvoidFullManifestCopies(t *testing.T) {
	manifest := Manifest{"file.txt": {Kind: "file", Size: 1, SHA: HashPtr(strings.Repeat("a", 64))}}
	scoped := Scope(manifest, []string{""})
	scoped["folder/child.txt"] = Entry{Kind: "file", Size: 1, SHA: HashPtr(strings.Repeat("b", 64))}
	if _, ok := manifest["folder/child.txt"]; !ok {
		t.Fatal("whole-project scope unexpectedly copied the manifest")
	}
	selections := []string{""}
	plan, err := BuildPlan(manifest, Manifest{}, selections, false)
	if err != nil {
		t.Fatal(err)
	}
	selections[0] = "changed-after-plan"
	if plan.Selections[0] != "" {
		t.Fatal("plan retained a mutable selection slice")
	}
}

func TestPlanAppliesFolderExclusionsAndNestedReinclusion(t *testing.T) {
	hash := HashPtr(Digest([]byte("x")))
	dir := Entry{Kind: "dir"}
	file := Entry{Kind: "file", Size: 1, SHA: hash}
	source := Manifest{
		"project":                  dir,
		"project/keep.txt":         file,
		"project/private":          dir,
		"project/private/skip.txt": file,
		"project/private/keep.txt": file,
		"project/private/deeper":   dir,
		"project/private/deeper/x": file,
		"project/other":            dir,
		"project/other/keep.txt":   file,
	}
	target := Manifest{
		"project/private/extra.txt": file,
		"project/other/extra.txt":   file,
	}
	plan, err := BuildPlanModeSkippedExcluded(source, target,
		[]string{"project", "project/private/keep.txt"}, []string{"project/private"}, true, false, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := plan.Source["project/private/skip.txt"]; ok {
		t.Fatal("excluded subtree was copied into the scoped source")
	}
	if _, ok := plan.Source["project/private/keep.txt"]; !ok {
		t.Fatal("more-specific selection failed to re-include a child")
	}
	for _, action := range plan.Actions {
		if action.Path == "project/private/extra.txt" {
			t.Fatal("mirror plan included a delete under an excluded subtree")
		}
	}
	if len(plan.Exclusions) != 1 {
		t.Fatalf("plan exclusions = %v", plan.Exclusions)
	}
	if err := ValidatePlan(plan, false); err != nil {
		t.Fatalf("excluded plan is invalid: %v", err)
	}
}

func TestPlanSupportsMillionEntries(t *testing.T) {
	if testing.Short() {
		t.Skip("百万条目计划构建：完整档运行")
	}
	const count = 1_000_001
	source := make(Manifest, count)
	for i := 0; i < count; i++ {
		source[fmt.Sprintf("f%06d", i)] = Entry{Kind: "dir"}
	}
	plan, err := BuildPlan(source, Manifest{}, []string{""}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Actions) != count {
		t.Fatalf("got %d actions, want %d", len(plan.Actions), count)
	}
	if err := ValidatePlan(plan, false); err != nil {
		t.Fatalf("large plan validation failed: %v", err)
	}
}

func TestCompactJobBodyStreamingRoundTrip(t *testing.T) {
	request := Request{
		Direction: "push", Project: "demo", Kind: "project", Requester: "device",
		RequesterID: "device-id", RequestID: ID(), Excludes: []string{},
		Plan: Plan{
			Source: Manifest{
				"folder":     {Kind: "dir"},
				"folder/a":   {Kind: "file", Size: 3, SHA: HashPtr(Digest([]byte("abc"))), MTime: 42},
				"folder/big": {Kind: "file", Size: 99, MTime: 43},
			},
			Target: Manifest{}, Selections: []string{""},
			Skipped: []string{"folder/node_modules"},
		},
	}
	path, length, digest, encoding, cleanup, err := prepareCompactJob(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := decodeJobRequest(context.Background(), file, encoding, digest)
	file.Close()
	if err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(path); err != nil || info.Size() != length {
		t.Fatalf("prepared body size mismatch: %v", err)
	}
	if decoded.PlanFormat != "compact-v1" || len(decoded.Plan.Source) != len(request.Plan.Source) || decoded.Plan.Source["folder/a"].Hash() != Digest([]byte("abc")) || decoded.Plan.Source["folder/big"].SHA != nil {
		t.Fatal("streamed job body did not preserve its compact manifest")
	}
	if len(decoded.Plan.Skipped) != 1 || decoded.Plan.Skipped[0] != "folder/node_modules" {
		t.Fatalf("streamed job body did not preserve skipped paths: %v", decoded.Plan.Skipped)
	}
}

func TestScanReadsLargeFlatDirectoryInBoundedPages(t *testing.T) {
	root := t.TempDir()
	const count = 600
	for i := 0; i < count; i++ {
		name := filepath.Join(root, fmt.Sprintf("f%04d", i))
		if err := os.WriteFile(name, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	manifest, _, err := Scan(context.Background(), root, nil, true, 1, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(manifest) != count {
		t.Fatalf("got %d entries, want %d", len(manifest), count)
	}
}

func TestFoldedNameCollisionScopeIsPerDirectory(t *testing.T) {
	firstDirectory := map[string]struct{}{}
	secondDirectory := map[string]struct{}{}
	if !reserveFoldedName(firstDirectory, "Readme.txt") {
		t.Fatal("first name was rejected")
	}
	if reserveFoldedName(firstDirectory, "README.TXT") {
		t.Fatal("case-insensitive sibling collision was not rejected")
	}
	if !reserveFoldedName(secondDirectory, "README.TXT") {
		t.Fatal("same name in a different directory was rejected")
	}
}

func TestValidatePlanRejectsTotalSizeOverflow(t *testing.T) {
	manifest := make(Manifest, 8192)
	hash := strings.Repeat("a", 64)
	for i := 0; i < 8192; i++ {
		manifest[fmt.Sprintf("file-%04d", i)] = Entry{Kind: "file", Size: 1 << 50, SHA: HashPtr(hash)}
	}
	err := ValidatePlan(Plan{Source: manifest, Target: Manifest{}, Selections: []string{""}, Actions: []Action{}}, false)
	if err == nil || !strings.Contains(err.Error(), "总大小") {
		t.Fatalf("expected an overflow error, got %v", err)
	}
}

func TestValidatePlanAllowsOnlyMissingCopyActionsInNoBulkPlans(t *testing.T) {
	file := Entry{Kind: "file", Size: 3, SHA: HashPtr(strings.Repeat("a", 64))}
	oldFile := Entry{Kind: "file", Size: 3, SHA: HashPtr(strings.Repeat("b", 64))}
	source := Manifest{
		"newdir":       {Kind: "dir"},
		"newdir/a.txt": file,
		"replace.txt":  file,
	}
	target := Manifest{
		"replace.txt": oldFile,
		"stale.txt":   oldFile,
	}
	plan, err := BuildPlan(source, target, []string{""}, true)
	if err != nil {
		t.Fatal(err)
	}
	partial := filterTransferPlan(plan, map[string]bool{"newdir/a.txt": true})
	if err := ValidatePlan(partial, false); err != nil {
		t.Fatalf("partial copy plan rejected: %v", err)
	}
	var encoded bytes.Buffer
	if err := writePlanJSON(context.Background(), &encoded, partial); err != nil {
		t.Fatal(err)
	}
	var persisted Plan
	if err := json.Unmarshal(encoded.Bytes(), &persisted); err != nil {
		t.Fatal(err)
	}
	if !persisted.NoBulk {
		t.Fatal("partial-plan bulk restriction was not persisted")
	}
	if err := ValidatePlan(persisted, false); err != nil {
		t.Fatalf("persisted partial copy plan rejected: %v", err)
	}

	bad := partial
	bad.Actions = append([]Action(nil), partial.Actions[1:]...)
	if err := ValidatePlan(bad, false); err == nil {
		t.Fatal("plan with a required directory action missing was accepted")
	}
}

func TestSummarySaturatesOversizedPlans(t *testing.T) {
	metrics := Summary(Plan{Actions: []Action{
		{Op: "copy", After: &Entry{Kind: "file", Size: int64(1<<63 - 1)}},
		{Op: "copy", After: &Entry{Kind: "file", Size: 1}},
	}})
	if metrics.Bytes != int64(1<<63-1) {
		t.Fatalf("summary byte count overflowed: %d", metrics.Bytes)
	}
}

func TestLoadConfigRegeneratesMissingPairingCode(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "settings.json"), []byte(`{"id":"device","name":"test","code":""}`), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(root, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Code) < 16 || cfg.Code == "" {
		t.Fatal("missing pairing code was not replaced")
	}
	if _, err := NewService(root, &Config{Code: "short"}, nil, 0, false, nil); err == nil {
		t.Fatal("service accepted a weak pairing code")
	}
}

func TestCacheChangedFileAndPlanTamper(t *testing.T) {
	root := t.TempDir()
	cache, e := OpenCache(root)
	if e != nil {
		t.Fatal(e)
	}
	defer cache.Close()
	project := filepath.Join(root, "project")
	os.Mkdir(project, 0700)
	put(t, project, "x", "one")
	a, _, e := Scan(context.Background(), project, nil, false, 16, cache, nil)
	if e != nil {
		t.Fatal(e)
	}
	before, _ := os.Stat(filepath.Join(project, "x"))
	put(t, project, "x", "two")
	os.Chtimes(filepath.Join(project, "x"), before.ModTime(), before.ModTime())
	b, _, e := Scan(context.Background(), project, nil, false, 16, cache, nil)
	if e != nil {
		t.Fatal(e)
	}
	if a["x"].Hash() == b["x"].Hash() {
		t.Fatal("cache trusted rewritten file with restored timestamps")
	}
	p, _ := BuildPlan(a, Manifest{}, []string{""}, false)
	p.Actions[0].Path = "evil"
	if ValidatePlan(p, false) == nil {
		t.Fatal("tampered plan accepted")
	}
}

func TestScanWithCacheFlushesLargeDirectory(t *testing.T) {
	if testing.Short() {
		t.Skip("十万条目缓存刷新：完整档运行")
	}
	base := t.TempDir()
	project := filepath.Join(base, "project")
	if err := os.MkdirAll(project, 0700); err != nil {
		t.Fatal(err)
	}
	cacheDir := filepath.Join(base, "cache")
	if err := os.MkdirAll(cacheDir, 0700); err != nil {
		t.Fatal(err)
	}
	cache, err := OpenCache(cacheDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cache.Close)

	const count = 2300 // Crosses the cache writer's 2048-record flush boundary.
	for i := 0; i < count; i++ {
		name := filepath.Join(project, fmt.Sprintf("file-%05d.bin", i))
		if err := os.WriteFile(name, []byte("cache flush regression"), 0600); err != nil {
			t.Fatal(err)
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	first, _, err := Scan(ctx, project, nil, false, 16, cache, nil)
	if err != nil {
		t.Fatalf("initial scan did not finish across cache flush: %v", err)
	}
	if len(first) != count {
		t.Fatalf("initial scan found %d entries, want %d", len(first), count)
	}
	second, _, err := Scan(ctx, project, nil, false, 16, cache, nil)
	if err != nil {
		t.Fatalf("cached scan did not finish: %v", err)
	}
	if len(second) != count || !Equivalent(first, second) {
		t.Fatal("cached scan differs from the initial manifest")
	}
}

func TestCachedScopeAndLegacyPatterns(t *testing.T) {
	m := Manifest{"deep/a/b.txt": {Kind: "file"}, "deep/a/c.txt": {Kind: "file"}, "other.txt": {Kind: "file"}}
	if len(Scope(m, []string{"deep/a"})) != 2 || len(Scope(m, []string{""})) != 3 {
		t.Fatal("scope selection changed")
	}
	if !Excluded("deep/a/b.txt", []string{"deep/*.txt"}) || !Excluded("deep/a/b.txt", []string{"[!x]*.txt"}) {
		t.Fatal("legacy wildcard mismatch")
	}
	if Excluded("deep/a/b.txt", []string{"*.log"}) {
		t.Fatal("wrong exclusion")
	}
}

func TestWriteJSONValueMatchesMarshal(t *testing.T) {
	values := []any{
		"a/b\n\"c\"<&>",
		true,
		nil,
		[]string{"a", "b"},
		Entry{Kind: "file", Size: 7, MTime: 9, SHA: HashPtr("abc")},
		Action{Path: "a/b", Op: "copy", Before: nil, After: &Entry{Kind: "file"}},
	}
	for _, value := range values {
		want, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		var got bytes.Buffer
		if err := writeJSONValue(&got, value); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got.Bytes(), want) {
			t.Fatalf("writeJSONValue(%v) = %s, want %s", value, got.Bytes(), want)
		}
	}
}

func TestSkippedNeedsV2CapabilityGate(t *testing.T) {
	if SkippedNeedsV2([]string{"out/aux", "out/CON.txt"}) {
		t.Fatal("reserved device names should stay in the original skip capability")
	}
	if !SkippedNeedsV2([]string{"out/name."}) || !SkippedNeedsV2([]string{"out/a<b"}) {
		t.Fatal("invalid Windows names require the v2 skip capability")
	}
}

func TestSkippedWindowsInvalidNamesDoNotFailSync(t *testing.T) {
	for _, skipped := range []string{"out/file.", "out/file ", "out/a<b", "out/aux", "out/CON.txt"} {
		plan, err := BuildPlanModeSkipped(Manifest{}, Manifest{}, []string{""}, false, false, []string{skipped}, nil)
		if err != nil {
			t.Fatalf("build skipped=%q: %v", skipped, err)
		}
		if err := ValidatePlan(plan, false); err != nil {
			t.Fatalf("skipped invalid name rejected: %q: %v", skipped, err)
		}
		wire := plan
		if err := normalizeWirePlan(&wire); err != nil {
			t.Fatalf("wire normalization rejected %q: %v", skipped, err)
		}
		if _, err := Relative(skipped); err == nil {
			t.Fatalf("normal path unexpectedly accepted %q", skipped)
		}
	}
}

func TestPlanSkipsCaseConflictsInProjectAndSelectedSubtrees(t *testing.T) {
	source := Manifest{
		"Reports":         {Kind: "dir"},
		"Reports/new.txt": {Kind: "file", Size: 3},
		"keep.txt":        {Kind: "file", Size: 4},
	}
	target := Manifest{
		"reports":         {Kind: "dir"},
		"reports/old.txt": {Kind: "file", Size: 2},
		"remove.txt":      {Kind: "file", Size: 1},
	}
	for _, tc := range []struct {
		name       string
		selections []string
		want       []string
	}{
		{name: "mirror", selections: []string{""}, want: []string{"keep.txt", "remove.txt"}},
		{name: "selected", selections: []string{"Reports/new.txt", "keep.txt"}, want: []string{"keep.txt"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := BuildPlanMode(source, target, tc.selections, true, true)
			if err != nil {
				t.Fatal(err)
			}
			if err := ValidatePlan(p, false); err != nil {
				t.Fatal(err)
			}
			if len(p.Skipped) != 2 || p.Skipped[0] != "Reports" || p.Skipped[1] != "reports" || len(p.Actions) != len(tc.want) {
				t.Fatalf("skipped = %v, actions = %+v", p.Skipped, p.Actions)
			}
			for i, action := range p.Actions {
				if action.Path != tc.want[i] {
					t.Fatalf("action %d = %+v, want path %s", i, action, tc.want[i])
				}
			}
			if _, err := BuildPlanModeSkipped(p.Source, p.Target, p.Selections, p.Mirror, p.Quick, p.Skipped, p.Skipped); err != nil {
				t.Fatalf("compact plan reconstruction: %v", err)
			}
		})
	}
	if len(source) != 3 || len(target) != 3 {
		t.Fatal("planning mutated cached scan results")
	}
}

func TestSkippedReservedNameDoesNotInvalidatePlan(t *testing.T) {
	skipped := "outputs/memory_fast_20261019/pilot/B0_seed42/validation/inference/aux"
	plan, err := BuildPlanModeSkipped(Manifest{}, Manifest{}, []string{""}, false, false, []string{skipped}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidatePlan(plan, false); err != nil {
		t.Fatalf("reserved skipped path rejected: %v", err)
	}
	wire := plan
	if err := normalizeWirePlan(&wire); err != nil {
		t.Fatalf("reserved skipped path rejected during wire normalization: %v", err)
	}
	if len(wire.Skipped) != 1 || wire.Skipped[0] != skipped {
		t.Fatalf("skipped path changed: %v", wire.Skipped)
	}
	if _, err := Relative(skipped); err == nil {
		t.Fatal("normal paths must still reject reserved names")
	}
	for _, unsafe := range []string{"../aux", "/aux", "dir/../aux", "dir\\aux"} {
		bad := Plan{Source: Manifest{}, Target: Manifest{}, Selections: []string{""}, Actions: []Action{}, Skipped: []string{unsafe}}
		if err := ValidatePlan(bad, false); err == nil {
			t.Fatalf("unsafe skipped path %q accepted", unsafe)
		}
	}
}

func TestEntryMarshalJSONCompatibility(t *testing.T) {
	digest := [32]byte{1, 2, 3, 4}
	entry := Entry{Kind: "file", Size: 12345, MTime: 67890, SHA: &digest}
	sha := hex.EncodeToString(digest[:])
	want, err := json.Marshal(struct {
		Kind  string  `json:"kind"`
		Size  int64   `json:"size"`
		SHA   *string `json:"sha256"`
		MTime int64   `json:"mtime_ns"`
	}{entry.Kind, entry.Size, &sha, entry.MTime})
	if err != nil {
		t.Fatal(err)
	}
	got, err := json.Marshal(entry)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("file entry = %s, want %s (%v)", got, want, err)
	}
	for _, value := range []Entry{
		{Kind: "dir"},
		{Kind: "file", Size: 1, MTime: 2},
	} {
		direct, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		if value.Kind == "dir" && string(direct) != `{"kind":"dir"}` {
			t.Fatalf("dir entry = %s", direct)
		}
	}
}

func TestActionMarshalJSONCompatibility(t *testing.T) {
	before := &Entry{Kind: "file", Size: 1, MTime: 2, SHA: HashPtr("abc")}
	after := &Entry{Kind: "file", Size: 3, MTime: 4, SHA: HashPtr("def")}
	action := Action{Path: "a&b/目录.txt", Op: "copy", Before: before, After: after}
	want, err := json.Marshal(struct {
		Path   string `json:"path"`
		Op     string `json:"op"`
		Before *Entry `json:"before"`
		After  *Entry `json:"after"`
	}{action.Path, action.Op, action.Before, action.After})
	if err != nil {
		t.Fatal(err)
	}
	got, err := json.Marshal(action)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("action = %s, want %s (%v)", got, want, err)
	}
	nilAction := Action{Path: "a", Op: "delete", Before: before}
	got, err = json.Marshal(nilAction)
	if err != nil || !bytes.Contains(got, []byte(`"after":null`)) {
		t.Fatalf("nil action = %s (%v)", got, err)
	}
}

func BenchmarkWritePlanJSON(b *testing.B) {
	const entries = 20_000
	plan := Plan{
		Source:     make(Manifest, entries),
		Target:     make(Manifest, entries),
		Selections: []string{""},
		Actions:    make([]Action, entries),
	}
	for i := 0; i < entries; i++ {
		name := fmt.Sprintf("dir/%06d.bin", i)
		value := Entry{Kind: "file", Size: int64(i), MTime: int64(i), SHA: HashPtr(fmt.Sprintf("%064x", i))}
		plan.Source[name] = value
		plan.Target[name] = Entry{Kind: "file", Size: int64(i + 1), MTime: int64(i + 1), SHA: value.SHA}
		plan.Actions[i] = Action{Path: name, Op: "copy", Before: &value, After: &value}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var buf bytes.Buffer
		if err := writePlanJSON(context.Background(), &buf, plan); err != nil {
			b.Fatal(err)
		}
	}
}
