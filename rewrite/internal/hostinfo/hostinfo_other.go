//go:build !darwin

package hostinfo

import "github.com/shirou/gopsutil/v4/disk"

type diskTarget struct {
	disk.PartitionStat
	usagePath string
}

func filterHostDisks(parts []disk.PartitionStat) []diskTarget {
	out := make([]diskTarget, 0, len(parts))
	for _, part := range parts {
		out = append(out, diskTarget{PartitionStat: part, usagePath: part.Mountpoint})
	}
	return out
}

func diskIOCounterKey(device string) string {
	return device
}

func includeHostInterface(name string) bool {
	return true
}
