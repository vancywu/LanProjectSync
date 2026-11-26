package main

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func TestBuildCOFFEmbedsManifestAndVersion(t *testing.T) {
	manifest := []byte(`<?xml version="1.0"?><assembly><dpiAwareness>PerMonitorV2</dpiAwareness></assembly>`)
	entries := []resourceEntry{
		{typeID: rtVersion, resID: 1, data: buildVersionInfo("0.13.4")},
		{typeID: rtManifest, resID: 1, data: manifest},
	}
	coff, err := buildCOFF(entries)
	if err != nil {
		t.Fatalf("buildCOFF failed: %v", err)
	}
	if len(coff) < 60 {
		t.Fatalf("coff too short: %d", len(coff))
	}
	if got := binary.LittleEndian.Uint16(coff[0:2]); got != imageFileMachineAMD64 {
		t.Fatalf("machine = 0x%x, want 0x%x", got, imageFileMachineAMD64)
	}
	if got := binary.LittleEndian.Uint16(coff[2:4]); got != 1 {
		t.Fatalf("sections = %d, want 1", got)
	}
	if got := binary.LittleEndian.Uint16(coff[52:54]); got != 2 {
		t.Fatalf("relocations = %d, want 2", got)
	}
	if !bytes.Contains(coff, []byte("PerMonitorV2")) {
		t.Fatal("manifest payload missing from COFF .rsrc section")
	}
	if !bytes.Contains(coff, utf16Z("GeneralStore.exe")) {
		t.Fatal("version info payload missing from COFF .rsrc section")
	}
	vi := buildVersionInfo("0.13.4")
	// 6-byte header + utf16Z("VS_VERSION_INFO") = 6 + 32 = 38 -> padded by 2 bytes to 40,
	// so VS_FIXEDFILEINFO signature 0xFEEF04BD must appear at offset 40 (4-byte aligned).
	if got := binary.LittleEndian.Uint32(vi[40:44]); got != vsFixedFileInfoSig {
		t.Fatalf("VS_FIXEDFILEINFO signature at aligned offset 40 = 0x%x, want 0x%x", got, vsFixedFileInfoSig)
	}
}

func TestReadVersionFromFileWithBOM(t *testing.T) {
	p := filepath.Join(t.TempDir(), "VERSION")
	if err := os.WriteFile(p, []byte("\ufeff# comment\nversion = 0.13.4\nsequence = 54\n"), 0600); err != nil {
		t.Fatal(err)
	}
	v, err := readVersionFromFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if v != "0.13.4" {
		t.Fatalf("version = %q, want 0.13.4", v)
	}
}
