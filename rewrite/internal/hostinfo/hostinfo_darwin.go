//go:build darwin

package hostinfo

import (
	"strings"

	"github.com/shirou/gopsutil/v4/disk"
)

type diskTarget struct {
	disk.PartitionStat
	usagePath string
}

func filterHostDisks(parts []disk.PartitionStat) []diskTarget {
	hasDataVolume := false
	for _, part := range parts {
		if part.Mountpoint == "/System/Volumes/Data" {
			hasDataVolume = true
			break
		}
	}
	filtered := make([]diskTarget, 0, len(parts))
	for _, part := range parts {
		if shouldSkipDarwinMount(part.Mountpoint, part.Fstype) {
			continue
		}
		target := diskTarget{PartitionStat: part, usagePath: part.Mountpoint}
		if part.Mountpoint == "/System/Volumes/Data" {
			target.Mountpoint = "/"
			target.usagePath = "/System/Volumes/Data"
		} else if part.Mountpoint == "/" && hasDataVolume {
			continue
		}
		filtered = append(filtered, target)
	}
	return filtered
}

func shouldSkipDarwinMount(mountpoint, fstype string) bool {
	switch strings.ToLower(fstype) {
	case "autofs", "devfs", "nullfs", "tmpfs":
		return true
	}
	if mountpoint == "/dev" || strings.HasPrefix(mountpoint, "/dev/") {
		return true
	}
	if mountpoint == "/System/Volumes/Data/home" {
		return true
	}
	if strings.HasPrefix(mountpoint, "/System/Volumes/") && mountpoint != "/System/Volumes/Data" {
		return true
	}
	return false
}

func diskIOCounterKey(device string) string {
	name := strings.TrimPrefix(strings.TrimSpace(device), "/dev/")
	if !strings.HasPrefix(name, "disk") {
		return name
	}
	rest := strings.TrimPrefix(name, "disk")
	if rest == "" {
		return name
	}
	idx := strings.IndexByte(rest, 's')
	if idx <= 0 {
		return name
	}
	diskNum := rest[:idx]
	slicePart := rest[idx+1:]
	if slicePart == "" || slicePart[0] < '0' || slicePart[0] > '9' {
		return name
	}
	for i := 0; i < len(diskNum); i++ {
		if diskNum[i] < '0' || diskNum[i] > '9' {
			return name
		}
	}
	return "disk" + diskNum
}

func includeHostInterface(name string) bool {
	if name == "lo0" || strings.HasPrefix(name, "lo") {
		return false
	}
	for _, prefix := range []string{"awdl", "llw", "anpi", "ap", "gif", "stf", "XHC", "pktap", "bridge"} {
		if strings.HasPrefix(name, prefix) {
			return false
		}
	}
	return name != ""
}
