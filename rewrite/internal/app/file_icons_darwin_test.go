//go:build darwin && cgo

package app

import (
	"bytes"
	"encoding/base64"
	"image/png"
	"strings"
	"testing"
)

func TestDarwinShellFileIcon(t *testing.T) {
	a := &App{}
	cases := []struct {
		name     string
		isDir    bool
		reqSize  int
		wantSize int
	}{
		{name: "folder", isDir: true, reqSize: 32, wantSize: 32},
		{name: "main.go", isDir: false, reqSize: 32, wantSize: 32},
		{name: "README", isDir: false, reqSize: 24, wantSize: 24},
		{name: "small.txt", isDir: false, reqSize: 4, wantSize: 16},
		{name: "large.pdf", isDir: false, reqSize: 200, wantSize: 96},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			url := a.ShellFileIcon(tc.name, tc.isDir, tc.reqSize)
			const prefix = "data:image/png;base64,"
			if !strings.HasPrefix(url, prefix) {
				t.Fatalf("expected PNG data URL for %q, got %q", tc.name, url)
			}
			raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(url, prefix))
			if err != nil {
				t.Fatalf("decode base64 failed: %v", err)
			}
			cfg, err := png.DecodeConfig(bytes.NewReader(raw))
			if err != nil {
				t.Fatalf("decode PNG failed: %v", err)
			}
			if cfg.Width != tc.wantSize || cfg.Height != tc.wantSize {
				t.Fatalf("expected %dx%d PNG, got %dx%d", tc.wantSize, tc.wantSize, cfg.Width, cfg.Height)
			}
		})
	}
}
