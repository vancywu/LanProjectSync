//go:build !windows

package engine

import (
	"context"
	"fmt"
)

func ScanACLs(ctx context.Context, projects []ACLProject, report Reporter) ACLScanResult {
	return ACLScanResult{Projects: len(projects), Errors: []string{"文件权限修复仅支持 Windows"}}
}

func BackupACLTree(ctx context.Context, root, backupPath string) error {
	return fmt.Errorf("文件权限修复仅支持 Windows")
}

func RepairACLs(ctx context.Context, candidates []ACLCandidate, report Reporter) ACLRepairResult {
	return ACLRepairResult{Failed: len(candidates), Errors: []string{"文件权限修复仅支持 Windows"}}
}
