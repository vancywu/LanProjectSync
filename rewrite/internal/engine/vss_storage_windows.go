package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

type VSSStorageSummary struct {
	Used      uint64 `json:"used"`
	Allocated uint64 `json:"allocated"`
	Max       uint64 `json:"max"`
	Volumes   int    `json:"volumes"`
}

// VSSStorageSummary queries Win32_ShadowStorage. It is cached by the app and
// should not be called on every UI poll.
func VSSStorage(ctx context.Context) (VSSStorageSummary, error) {
	if !VSSElevated() {
		return VSSStorageSummary{}, fmt.Errorf("查询快照容量需要管理员权限")
	}
	if err := acquireVSSOperation(ctx); err != nil {
		return VSSStorageSummary{}, err
	}
	defer releaseVSSOperation()
	out, err := runVSSPowerShellContext(ctx, `$ErrorActionPreference='Stop'
Get-CimInstance Win32_ShadowStorage | Select-Object UsedSpace,AllocatedSpace,MaxSpace | ConvertTo-Json -Compress`)
	if err != nil {
		return VSSStorageSummary{}, err
	}
	raw := strings.TrimSpace(string(out))
	if raw == "" {
		return VSSStorageSummary{}, nil
	}
	if strings.HasPrefix(raw, "{") {
		raw = "[" + raw + "]"
	}
	var rows []struct {
		Used      uint64 `json:"UsedSpace"`
		Allocated uint64 `json:"AllocatedSpace"`
		Max       uint64 `json:"MaxSpace"`
	}
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		return VSSStorageSummary{}, fmt.Errorf("无法解析卷影存储信息")
	}
	var summary VSSStorageSummary
	for _, row := range rows {
		summary.Used += row.Used
		summary.Allocated += row.Allocated
		summary.Max += row.Max
		summary.Volumes++
	}
	return summary, nil
}
