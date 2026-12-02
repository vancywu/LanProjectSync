package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func quickManifest(t *testing.T, root string) Manifest {
	t.Helper()
	m, _, err := Scan(context.Background(), root, nil, true, 16, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, entry := range m {
		if entry.SHA != nil {
			t.Fatalf("metadata scan hashed %s", name)
		}
	}
	return m
}

func TestQuickPlanConvergesAtNTFSTimestampPrecision(t *testing.T) {
	actual := time.Unix(1_800_000_000, 123456789)
	ntfs := time.Unix(1_800_000_000, 123456700)
	source := Entry{Kind: "file", Size: 8, MTime: manifestMTime(actual)}
	target := Entry{Kind: "file", Size: 8, MTime: manifestMTime(ntfs)}
	p, err := BuildPlanMode(Manifest{"file": source}, Manifest{"file": target}, []string{""}, false, true)
	if err != nil || len(p.Actions) != 0 {
		t.Fatalf("same content needs another sync: %+v, %v", p.Actions, err)
	}
	legacy := Entry{Kind: "file", Size: 8, MTime: actual.UnixNano()}
	if !matchesManifestMTime(actual, source.MTime) || !sameCurrentForPlan(&target, &legacy, true) {
		t.Fatal("new timestamp or prior metadata is not recognized")
	}
	if matchesManifestMTime(actual.Add(time.Millisecond), source.MTime) {
		t.Fatal("a later modification matched the approved timestamp")
	}
}

func TestQuickPlanUsesSizeAndTimeAndKeepsActionsAfterHashing(t *testing.T) {
	source := Manifest{"same": {Kind: "file", Size: 3, MTime: 100, SHA: HashPtr(Digest([]byte("new")))}}
	target := Manifest{"same": {Kind: "file", Size: 3, MTime: 100, SHA: HashPtr(Digest([]byte("old")))}}
	quick, err := BuildPlanMode(source, target, []string{""}, false, true)
	if err != nil || len(quick.Actions) != 0 {
		t.Fatalf("quick comparison: %v %v", quick, err)
	}
	strict, err := BuildPlan(source, target, []string{""}, false)
	if err != nil || len(strict.Actions) != 1 {
		t.Fatalf("strict comparison: %v %v", strict, err)
	}
	v := source["same"]
	v.MTime++
	source["same"] = v
	quick, err = BuildPlanMode(source, target, []string{""}, false, true)
	if err != nil || len(quick.Actions) != 1 {
		t.Fatalf("changed timestamp not detected: %v", err)
	}
	quick.Actions[0].After.SHA = quick.Actions[0].Before.SHA
	quick.Source["same"] = *quick.Actions[0].After
	if err := ValidatePlan(quick, false); err != nil {
		t.Fatalf("digest hydration changed plan: %v", err)
	}
}

func TestMetadataScanWideTreeAndCancellation(t *testing.T) {
	root := t.TempDir()
	for i := 0; i < 70; i++ {
		for j := 0; j < 8; j++ {
			put(t, root, fmt.Sprintf("d%d/中文/deep/f%d", i, j), "payload")
		}
	}
	quick := quickManifest(t, root)
	strict := manifest(t, root)
	if len(quick) != len(strict) {
		t.Fatal("parallel walker lost entries")
	}
	for name, entry := range strict {
		value := quick[name]
		if !sameForPlan(&value, &entry, true) {
			t.Fatalf("metadata mismatch: %s", name)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	_, _, err := Scan(ctx, root, nil, true, 16, nil, func(p Progress) {
		if p.Phase == "walk" {
			cancel()
		}
	})
	if err == nil {
		t.Fatal("cancelled scan succeeded")
	}
}

func TestQuickProjectPushPullMirrorAndRestore(t *testing.T) {
	if testing.Short() {
		t.Skip("端到端项目镜像与还原：完整档运行")
	}
	for _, direction := range []string{"push", "pull"} {
		t.Run(direction, func(t *testing.T) {
			local, remote, remoteData, service, client := fixture(t)
			source, target, data := local, remote, remoteData
			if direction == "pull" {
				source, target, data = remote, local, t.TempDir()
			}
			put(t, source, ".git/objects/pack/new.pack", "new contents")
			put(t, source, "empty.txt", "")
			put(t, source, "changed", "new version")
			put(t, target, "changed", "old")
			put(t, target, "removed/old", "old file")
			put(t, source, "unchanged", "same")
			put(t, target, "unchanged", "same")
			stamp := time.Unix(1700000000, 0)
			for _, root := range []string{source, target} {
				if err := os.Chtimes(filepath.Join(root, "unchanged"), stamp, stamp); err != nil {
					t.Fatal(err)
				}
			}
			remoteM, _, err := client.ManifestMode(context.Background(), "project", nil, true)
			if err != nil {
				t.Fatal(err)
			}
			localM := quickManifest(t, local)
			sourceM, targetM := localM, remoteM
			if direction == "pull" {
				sourceM, targetM = remoteM, localM
			}
			plan, err := BuildPlanMode(sourceM, targetM, []string{""}, true, true)
			if err != nil {
				t.Fatal(err)
			}
			for _, action := range plan.Actions {
				if action.Path == "unchanged" {
					t.Fatal("unchanged file scheduled")
				}
			}
			var response struct {
				ID string `json:"id"`
			}
			if err := client.Call(context.Background(), "POST", "/jobs", Request{Project: "project", Kind: "project", Direction: direction, Plan: plan, Requester: "Sender", RequestID: ID()}, &response, ""); err != nil {
				t.Fatal(err)
			}
			if !service.Jobs[response.ID].Req.Plan.Quick {
				t.Fatal("compact request lost quick policy")
			}
			if err := service.Approve(response.ID, ""); err != nil {
				t.Fatal(err)
			}
			status, _ := service.Status(response.ID)
			result, err := Transfer(context.Background(), client, response.ID, local, data, plan, direction, status["grant"].(string), nil, 16, nil, nil)
			if err != nil || result.State != "complete" {
				t.Fatalf("%s transfer: %v %v", direction, result, err)
			}
			if !Equivalent(manifest(t, source), manifest(t, target)) {
				t.Fatal("mirror mismatch")
			}
			if service.Jobs[response.ID].SourceStamps != nil {
				t.Fatal("completed task retains source identity data")
			}
			record := filepath.Join(data, "backups", response.ID, "journal.json")
			if _, err := Restore(context.Background(), record, false, nil); err != nil {
				t.Fatal(err)
			}
			content, _ := os.ReadFile(filepath.Join(target, "changed"))
			if string(content) != "old" {
				t.Fatal("restore lost overwritten file")
			}
			content, _ = os.ReadFile(filepath.Join(target, "removed", "old"))
			if string(content) != "old file" {
				t.Fatal("restore lost removed file")
			}
		})
	}
}

func TestQuickApprovalRejectsChangedTarget(t *testing.T) {
	local, remote, _, service, _ := fixture(t)
	put(t, local, "file", "new version")
	put(t, remote, "file", "old")
	plan, err := BuildPlanMode(quickManifest(t, local), quickManifest(t, remote), []string{""}, false, true)
	if err != nil {
		t.Fatal(err)
	}
	id, err := service.Request(Request{Kind: "project", Project: "project", Direction: "push", Plan: plan})
	if err != nil {
		t.Fatal(err)
	}
	put(t, remote, "file", "changed after preview")
	if err := service.Approve(id, ""); err == nil {
		t.Fatal("changed target approved")
	}
}

func TestQuickPullRejectsSameTimestampChangeAfterFirstRead(t *testing.T) {
	local, remote, _, service, client := fixture(t)
	put(t, remote, "file", "before")
	plan, err := BuildPlanMode(quickManifest(t, remote), quickManifest(t, local), []string{""}, false, true)
	if err != nil {
		t.Fatal(err)
	}
	id, err := service.Request(Request{Kind: "project", Project: "project", Direction: "pull", Plan: plan})
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Approve(id, ""); err != nil {
		t.Fatal(err)
	}
	status, _ := service.Status(id)
	root, err := OpenSafeRoot(remote)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	file, err := root.Open("file")
	if err != nil {
		t.Fatal(err)
	}
	err = service.checkQuickSource(service.Jobs[id], root, file, "file")
	file.Close()
	if err != nil {
		t.Fatal(err)
	}
	stamp := time.Unix(0, plan.Source["file"].MTime)
	put(t, remote, "file", "after!")
	if err := os.Chtimes(filepath.Join(remote, "file"), stamp, stamp); err != nil {
		t.Fatal(err)
	}
	stage := t.TempDir()
	entry := plan.Source["file"]
	if err := client.DownloadEntry(context.Background(), id, "file", stage, &entry, status["grant"].(string), nil); err == nil {
		t.Fatal("modified source downloaded")
	}
}

func TestQuickLargeTransfersParallelAndSerialResume(t *testing.T) {
	if testing.Short() {
		t.Skip("端到端大文件并行与续传：完整档运行")
	}
	for _, direction := range []string{"push", "pull"} {
		for _, parallel := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/%t", direction, parallel), func(t *testing.T) {
				local, remote, _, service, client := fixture(t)
				source, target := local, remote
				if direction == "pull" {
					source, target = remote, local
				}
				writeParallelTestFile(t, source, "large.bin", resumeLargeThreshold+Chunk)
				plan, err := BuildPlanMode(quickManifest(t, source), quickManifest(t, target), []string{""}, false, true)
				if err != nil {
					t.Fatal(err)
				}
				id, err := service.Request(Request{Kind: "project", Project: "project", Direction: direction, Plan: plan})
				if err != nil {
					t.Fatal(err)
				}
				if err := service.Approve(id, ""); err != nil {
					t.Fatal(err)
				}
				status, _ := service.Status(id)
				client.Info.Capabilities["parallel_chunks"] = parallel
				if _, err := Transfer(context.Background(), client, id, local, t.TempDir(), plan, direction, status["grant"].(string), nil, 16, nil, nil); err != nil {
					t.Fatal(err)
				}
				if !Equivalent(manifest(t, local), manifest(t, remote)) {
					t.Fatal("large transfer mismatch")
				}
			})
		}
	}
}

func TestQuickPlanStreamingRoundTrip(t *testing.T) {
	plan, err := BuildPlanMode(Manifest{"file": {Kind: "file", Size: 1, MTime: 10}}, Manifest{}, []string{""}, false, true)
	if err != nil {
		t.Fatal(err)
	}
	plan.Skipped = []string{"linked"}
	var buf bytes.Buffer
	if err := writePlanJSON(context.Background(), &buf, plan); err != nil {
		t.Fatal(err)
	}
	var parsed Plan
	if err := json.Unmarshal(buf.Bytes(), &parsed); err != nil {
		t.Fatal(err)
	}
	if !parsed.Quick {
		t.Fatal("journal lost quick policy")
	}
	if len(parsed.Skipped) != 1 || parsed.Skipped[0] != "linked" {
		t.Fatalf("journal lost skipped paths: %v", parsed.Skipped)
	}
	if err := ValidatePlan(parsed, false); err != nil {
		t.Fatal(err)
	}
}

func TestQuickWholeFileTransfersIncludingEmpty(t *testing.T) {
	if testing.Short() {
		t.Skip("端到端全文件传输：完整档运行")
	}
	for _, direction := range []string{"push", "pull"} {
		for _, contents := range []string{"", "small contents"} {
			t.Run(fmt.Sprintf("%s/%d", direction, len(contents)), func(t *testing.T) {
				local, remote, _, service, client := fixture(t)
				source, target := local, remote
				if direction == "pull" {
					source, target = remote, local
				}
				put(t, source, "file", contents)
				plan, err := BuildPlanMode(quickManifest(t, source), quickManifest(t, target), []string{""}, false, true)
				if err != nil {
					t.Fatal(err)
				}
				id, err := service.Request(Request{Kind: "project", Project: "project", Direction: direction, Plan: plan})
				if err != nil {
					t.Fatal(err)
				}
				if err := service.Approve(id, ""); err != nil {
					t.Fatal(err)
				}
				status, _ := service.Status(id)
				if _, err := Transfer(context.Background(), client, id, local, t.TempDir(), plan, direction, status["grant"].(string), nil, 16, nil, nil); err != nil {
					t.Fatal(err)
				}
				body, err := os.ReadFile(filepath.Join(target, "file"))
				if err != nil || string(body) != contents {
					t.Fatal("whole-file transfer mismatch", err)
				}
			})
		}
	}
}

func BenchmarkScanLargeProject(b *testing.B) {
	root := b.TempDir()
	for i := 0; i < 4; i++ {
		f, err := os.Create(filepath.Join(root, fmt.Sprintf("large%d.bin", i)))
		if err != nil {
			b.Fatal(err)
		}
		err = f.Truncate(64 * 1024 * 1024)
		f.Close()
		if err != nil {
			b.Fatal(err)
		}
	}
	for _, quick := range []bool{false, true} {
		b.Run(fmt.Sprint(quick), func(b *testing.B) {
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if _, _, err := Scan(context.Background(), root, nil, quick, 16, nil, nil); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkScanManySmallFiles(b *testing.B) {
	root := b.TempDir()
	for i := 0; i < 2048; i++ {
		dir := filepath.Join(root, fmt.Sprintf("d%d", i%64))
		if err := os.MkdirAll(dir, 0700); err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("f%d", i)), bytes.Repeat([]byte("x"), 128), 0600); err != nil {
			b.Fatal(err)
		}
	}
	for _, quick := range []bool{false, true} {
		b.Run(fmt.Sprint(quick), func(b *testing.B) {
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if _, _, err := Scan(context.Background(), root, nil, quick, 16, nil, nil); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
