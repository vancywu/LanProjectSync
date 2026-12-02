//go:build darwin

package hostinfo

import (
	"strings"
	"testing"

	"github.com/shirou/gopsutil/v4/disk"
)

func TestDarwinDiskIOCounterKey(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{in: "/dev/disk3s1s1", want: "disk3"},
		{in: "/dev/disk0s2", want: "disk0"},
		{in: "/dev/disk12s1", want: "disk12"},
		{in: "disk4", want: "disk4"},
	}
	for _, tc := range cases {
		if got := diskIOCounterKey(tc.in); got != tc.want {
			t.Fatalf("diskIOCounterKey(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestDarwinIncludeHostInterface(t *testing.T) {
	for _, allow := range []string{"en0", "en1", "utun3"} {
		if !includeHostInterface(allow) {
			t.Fatalf("expected interface %q to be included", allow)
		}
	}
	for _, deny := range []string{"lo0", "awdl0", "llw0", "anpi0", "ap1", "gif0", "stf0", "XHC20", "pktap0", "bridge0"} {
		if includeHostInterface(deny) {
			t.Fatalf("expected virtual/loopback interface %q to be filtered out", deny)
		}
	}
}

func TestDarwinFilterHostDisksMapsDataToRoot(t *testing.T) {
	parts := []disk.PartitionStat{
		{Device: "/dev/disk3s1s1", Mountpoint: "/", Fstype: "apfs"},
		{Device: "/dev/disk3s6", Mountpoint: "/System/Volumes/VM", Fstype: "apfs"},
		{Device: "/dev/disk3s2", Mountpoint: "/System/Volumes/Preboot", Fstype: "apfs"},
		{Device: "/dev/disk3s5", Mountpoint: "/System/Volumes/Data", Fstype: "apfs"},
		{Device: "map auto_home", Mountpoint: "/System/Volumes/Data/home", Fstype: "autofs"},
		{Device: "/dev/disk5s1", Mountpoint: "/Volumes/ExternalSSD", Fstype: "apfs"},
	}
	got := filterHostDisks(parts)
	if len(got) != 2 {
		t.Fatalf("expected 2 filtered disks, got %+v", got)
	}
	if got[0].Mountpoint != "/" || got[0].usagePath != "/System/Volumes/Data" || got[0].Device != "/dev/disk3s5" {
		t.Fatalf("expected Data volume remapped to / with Data usagePath, got %+v", got[0])
	}
	if got[1].Mountpoint != "/Volumes/ExternalSSD" {
		t.Fatalf("expected external drive preserved, got %+v", got[1])
	}
}

func TestDarwinSnapshotExcludesSystemVolumesAndVirtualIfaces(t *testing.T) {
	rep, err := Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	hasRoot := false
	for _, d := range rep.Disks {
		if d.Mount == "/" {
			hasRoot = true
		}
		if strings.HasPrefix(d.Mount, "/System/Volumes/") {
			t.Fatalf("unexpected internal macOS volume exposed in Disks: %+v", d)
		}
	}
	if !hasRoot {
		t.Fatalf("expected root / disk in snapshot Disks: %+v", rep.Disks)
	}
	second, err := Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	for _, iface := range second.Network.Interfaces {
		if !includeHostInterface(iface.Name) {
			t.Fatalf("virtual/loopback interface leaked into snapshot: %+v", iface)
		}
	}
}
