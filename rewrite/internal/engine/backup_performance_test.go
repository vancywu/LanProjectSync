package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func BenchmarkBackupPolicyApply(b *testing.B) {
	for _, enabled := range []bool{true, false} {
		name := "disabled"
		if enabled {
			name = "enabled"
		}
		b.Run(name, func(b *testing.B) {
			b.SetBytes(16 * 1024 * 1024)
			for i := 0; i < b.N; i++ {
				b.StopTimer()
				base := b.TempDir()
				root := filepath.Join(base, "project")
				data := filepath.Join(base, "data")
				os.MkdirAll(root, 0700)
				name := "weights.bin"
				target := filepath.Join(root, name)
				if err := os.WriteFile(target, []byte(strings.Repeat("a", 16*1024*1024)), 0600); err != nil {
					b.Fatal(err)
				}
				oldTime := time.Now().Add(-time.Hour)
				os.Chtimes(target, oldTime, oldTime)
				before, err := Current(context.Background(), root, name)
				if err != nil {
					b.Fatal(err)
				}
				after := Entry{Kind: "file", Size: 16 * 1024 * 1024, MTime: time.Now().UnixNano(), SHA: HashPtr(Digest([]byte(strings.Repeat("b", 16*1024*1024))))}
				p, err := BuildPlanMode(Manifest{name: after}, Manifest{name: *before}, []string{""}, false, true)
				if err != nil {
					b.Fatal(err)
				}
				id := ID()
				if err = createStage(data, root, id, p); err != nil {
					b.Fatal(err)
				}
				stage, _ := StageDir(root, id)
				if err = os.WriteFile(filepath.Join(stage, name), []byte(strings.Repeat("b", 16*1024*1024)), 0600); err != nil {
					b.Fatal(err)
				}
				stageRoot, err := OpenSafeRoot(stage)
				if err != nil {
					b.Fatal(err)
				}
				stamp, err := rootEntryIdentity(stageRoot, name)
				stageRoot.Close()
				if err != nil {
					b.Fatal(err)
				}
				b.StartTimer()
				if err = prepareBackup(context.Background(), root, p, filepath.Join(data, "backups", id), nil, enabled); err != nil {
					b.Fatal(err)
				}
				if _, err = ApplyWithBackup(context.Background(), root, data, id, p, nil, false, map[string]string{name: stamp}, nil, nil, enabled); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
