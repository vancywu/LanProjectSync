package app

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"lanprojectsync/internal/engine"
)

// ExportDiagnostics writes a redacted support bundle. It intentionally does not
// include device keys, pairing codes, grants, terminal credentials, or updater
// private material.
func (a *App) ExportDiagnostics(ctx context.Context) (string, error) {
	dir := filepath.Join(a.data, "diagnostics")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	name := "lps-diagnostics-" + time.Now().Format("20060102-150405") + ".zip"
	path := filepath.Join(dir, name)
	buf := &bytes.Buffer{}
	zw := zip.NewWriter(buf)
	add := func(name string, data []byte) error {
		w, err := zw.Create(name)
		if err != nil {
			return err
		}
		_, err = w.Write(data)
		return err
	}
	system := fmt.Sprintf("version=%s\nsequence=%s\ngoos=%s\narch=%s\nelevated=%v\ndata=%s\ncreated=%s\n",
		a.build.Version, a.build.Sequence, runtime.GOOS, runtime.GOARCH, engine.VSSElevated(), a.data, time.Now().Format(time.RFC3339))
	if err := add("system.txt", []byte(system)); err != nil {
		return "", err
	}
	for _, file := range []string{"settings.json", "pending-snapshots.json", "source-snapshots.json", "transfer-resumes.json", "interrupted-jobs.json", "outgoing.json", "incoming.json"} {
		raw, err := os.ReadFile(filepath.Join(a.data, file))
		if err != nil {
			continue
		}
		if file == "settings.json" || file == "transfer-resumes.json" || file == "interrupted-jobs.json" {
			raw = redactDiagnosticJSON(raw)
		}
		if err := add(file, raw); err != nil {
			return "", err
		}
	}
	if entries, err := os.ReadDir(filepath.Join(a.data, "interrupted")); err == nil {
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
				continue
			}
			raw, readErr := os.ReadFile(filepath.Join(a.data, "interrupted", entry.Name()))
			if readErr != nil {
				continue
			}
			if err := add("interrupted/"+entry.Name(), redactDiagnosticJSON(raw)); err != nil {
				return "", err
			}
		}
	}
	for _, file := range []string{"activity.log", "activity.log.1", "activity.jsonl", "activity.jsonl.1"} {
		raw, err := os.ReadFile(filepath.Join(a.data, file))
		if err != nil {
			continue
		}
		if len(raw) > 1024*1024 {
			raw = raw[len(raw)-1024*1024:]
		}
		if err := add(file, raw); err != nil {
			return "", err
		}
	}
	vssCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	vss, vssErr := engine.VSSDiagnostics(vssCtx)
	cancel()
	if vssErr != nil {
		vss += "\n\nVSS 诊断获取失败：" + vssErr.Error()
	}
	if err := add("vss.txt", []byte(vss)); err != nil {
		return "", err
	}
	if err := zw.Close(); err != nil {
		return "", err
	}
	if err := os.WriteFile(path, buf.Bytes(), 0600); err != nil {
		return "", err
	}
	return path, nil
}

func redactDiagnosticJSON(raw []byte) []byte {
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return raw
	}
	value = redactDiagnosticValue(value)
	out, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return raw
	}
	return out
}

func redactDiagnosticValue(value any) any {
	switch v := value.(type) {
	case map[string]any:
		for key, item := range v {
			lower := strings.ToLower(key)
			if strings.Contains(lower, "grant") || strings.Contains(lower, "code") || strings.Contains(lower, "pin") || strings.Contains(lower, "token") || strings.Contains(lower, "password") || strings.Contains(lower, "secret") || strings.Contains(lower, "private") {
				v[key] = "[redacted]"
				continue
			}
			v[key] = redactDiagnosticValue(item)
		}
		return v
	case []any:
		for i := range v {
			v[i] = redactDiagnosticValue(v[i])
		}
		return v
	default:
		return value
	}
}
