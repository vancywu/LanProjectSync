//go:build windows

package engine

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

func currentACLUser() (*windows.SID, []*windows.SID, error) {
	var token windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_QUERY, &token); err != nil {
		return nil, nil, err
	}
	defer token.Close()
	accessToken := token
	if token.IsElevated() {
		if linked, err := token.GetLinkedToken(); err == nil {
			defer linked.Close()
			accessToken = linked
		}
	}
	user, err := accessToken.GetTokenUser()
	if err != nil {
		return nil, nil, err
	}
	allowed := []*windows.SID{user.User.Sid}
	groups, err := accessToken.GetTokenGroups()
	if err != nil {
		return nil, nil, err
	}
	for _, group := range groups.AllGroups() {
		if group.Sid != nil && group.Attributes&windows.SE_GROUP_ENABLED != 0 && group.Attributes&windows.SE_GROUP_USE_FOR_DENY_ONLY == 0 {
			allowed = append(allowed, group.Sid)
		}
	}
	for _, kind := range []windows.WELL_KNOWN_SID_TYPE{windows.WinBuiltinUsersSid, windows.WinAuthenticatedUserSid} {
		if sid, sidErr := windows.CreateWellKnownSid(kind); sidErr == nil {
			allowed = append(allowed, sid)
		}
	}
	return user.User.Sid, allowed, nil
}

func accountName(sid *windows.SID) string {
	if sid == nil {
		return ""
	}
	name := make([]uint16, 256)
	domain := make([]uint16, 256)
	nameLen := uint32(len(name))
	domainLen := uint32(len(domain))
	var use uint32
	if err := windows.LookupAccountSid(nil, sid, &name[0], &nameLen, &domain[0], &domainLen, &use); err == nil {
		domainName := windows.UTF16ToString(domain[:domainLen])
		account := windows.UTF16ToString(name[:nameLen])
		if domainName != "" {
			return domainName + "\\" + account
		}
		return account
	}
	return sid.String()
}

func aclAllowsAny(dacl *windows.ACL, sids []*windows.SID) bool {
	if dacl == nil {
		return true
	}
	const required = windows.FILE_GENERIC_READ | windows.FILE_GENERIC_WRITE
	remaining := uint32(required)
	for index := uint16(0); index < dacl.AceCount; index++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, uint32(index), &ace); err != nil || ace == nil {
			// An ACL we could not fully inspect is not safe to rewrite based on
			// an incomplete access calculation.
			return true
		}
		switch ace.Header.AceType {
		case 0x05, 0x06, 0x09, 0x0a, 0x0b, 0x0c:
			// Object and callback ACEs can grant or deny conditional rights.
			// Conservatively leave these ACLs alone instead of risking a false
			// positive and resetting a customized DACL.
			return true
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE && ace.Header.AceType != windows.ACCESS_DENIED_ACE_TYPE {
			continue
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		matched := false
		for _, allowed := range sids {
			if windows.EqualSid(sid, allowed) {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		mask := uint32(ace.Mask)
		if mask&windows.GENERIC_ALL != 0 {
			mask = mask&^windows.GENERIC_ALL | required
		}
		if mask&windows.GENERIC_READ != 0 {
			mask = mask&^windows.GENERIC_READ | windows.FILE_GENERIC_READ
		}
		if mask&windows.GENERIC_WRITE != 0 {
			mask = mask&^windows.GENERIC_WRITE | windows.FILE_GENERIC_WRITE
		}
		if ace.Header.AceType == windows.ACCESS_DENIED_ACE_TYPE && mask&remaining != 0 {
			return false
		}
		if ace.Header.AceType == windows.ACCESS_ALLOWED_ACE_TYPE {
			remaining &^= mask
			if remaining == 0 {
				return true
			}
		}
	}
	return false
}

// ScanACLs walks the configured projects and reports entries whose owner is a
// service/administrator account or whose DACL no longer grants the signed-in
// user. Excluded paths and reparse points are skipped for the same reasons the
// sync scanner skips them.
func ScanACLs(ctx context.Context, projects []ACLProject, report Reporter) ACLScanResult {
	result := ACLScanResult{Projects: len(projects)}
	user, allowed, err := currentACLUser()
	if err != nil {
		result.Errors = append(result.Errors, "读取当前用户失败："+err.Error())
		return result
	}
	adminSID, _ := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	systemSID, _ := windows.CreateWellKnownSid(windows.WinLocalSystemSid)
	scannedPerProject := int64(0)
	total := int64(len(projects))
	for index, project := range projects {
		if err := ContextError(ctx); err != nil {
			break
		}
		scannedPerProject = 0
		root := filepath.Clean(project.Root)
		walkErr := filepath.WalkDir(root, func(current string, entry os.DirEntry, walkErr error) error {
			skipDir := false
			if walkErr != nil {
				result.Errors = append(result.Errors, current+"："+walkErr.Error())
				if entry == nil {
					return nil
				}
				skipDir = entry.IsDir()
			}
			if err := ContextError(ctx); err != nil {
				return err
			}
			rel, relErr := filepath.Rel(root, current)
			if relErr != nil {
				return nil
			}
			if rel != "." {
				rel = filepath.ToSlash(rel)
				if Excluded(rel, project.Excludes) || InternalPath(rel) {
					if entry.IsDir() {
						return filepath.SkipDir
					}
					return nil
				}
			}
			info, infoErr := entry.Info()
			if infoErr != nil {
				result.Errors = append(result.Errors, current+"："+infoErr.Error())
				if skipDir {
					return filepath.SkipDir
				}
				return nil
			}
			if info.Mode()&os.ModeSymlink != 0 || linked(current, info) {
				if info.IsDir() || skipDir {
					return filepath.SkipDir
				}
				return nil
			}
			scannedPerProject++
			result.Scanned++
			if scannedPerProject%500 == 0 {
				Report(report, "acl-scan", int64(index), total, current)
			}
			sd, sdErr := windows.GetNamedSecurityInfo(longPath(current), windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
			if sdErr != nil || sd == nil {
				result.Errors = append(result.Errors, current+"：无法读取安全信息")
				if skipDir {
					return filepath.SkipDir
				}
				return nil
			}
			owner, _, ownerErr := sd.Owner()
			dacl, _, _ := sd.DACL()
			ownerUnhealthy := false
			if ownerErr == nil && owner != nil && user != nil && !windows.EqualSid(owner, user) {
				if adminSID != nil && windows.EqualSid(owner, adminSID) || systemSID != nil && windows.EqualSid(owner, systemSID) {
					ownerUnhealthy = true
				}
			}
			accessDenied := !aclAllowsAny(dacl, allowed)
			if !ownerUnhealthy && !accessDenied {
				if skipDir {
					return filepath.SkipDir
				}
				return nil
			}
			kind := "file"
			if info.IsDir() {
				kind = "dir"
			}
			reasons := make([]string, 0, 2)
			if ownerUnhealthy {
				reasons = append(reasons, "所有者是 "+accountName(owner))
			}
			if accessDenied {
				reasons = append(reasons, "当前用户没有访问权限")
			}
			result.Candidates = append(result.Candidates, ACLCandidate{
				Project: project.Name, Name: project.ID, Path: current, Kind: kind,
				Owner: accountName(owner), OwnerUnhealthy: ownerUnhealthy, AccessDenied: accessDenied,
				Reason: strings.Join(reasons, "；"),
			})
			if skipDir {
				return filepath.SkipDir
			}
			return nil
		})
		if walkErr != nil && walkErr != context.Canceled {
			result.Errors = append(result.Errors, project.Name+"："+walkErr.Error())
		}
		Report(report, "acl-scan", int64(index+1), total, project.Name)
	}
	sort.Slice(result.Candidates, func(i, j int) bool {
		if result.Candidates[i].Name == result.Candidates[j].Name {
			return result.Candidates[i].Path < result.Candidates[j].Path
		}
		return result.Candidates[i].Name < result.Candidates[j].Name
	})
	return result
}

// BackupACLTree writes an icacls restore file before any ACL is changed.
func BackupACLTree(ctx context.Context, root, backupPath string) error {
	if err := os.MkdirAll(filepath.Dir(backupPath), 0700); err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, "icacls", longPath(root), "/save", backupPath, "/T", "/C", "/Q")
	cmd.Dir = filepath.Dir(root)
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("备份 ACL 失败：%s", strings.TrimSpace(string(output)))
	}
	info, err := os.Stat(backupPath)
	if err != nil || info.Size() == 0 {
		return fmt.Errorf("ACL 备份没有生成有效文件")
	}
	return nil
}

// RepairACLs sets the owner to the signed-in user and re-enables inheritance
// for each candidate. Resetting the DACL is delegated to icacls because the
// documented re-inheritance path is easy to get subtly wrong by hand.
func RepairACLs(ctx context.Context, candidates []ACLCandidate, report Reporter) ACLRepairResult {
	result := ACLRepairResult{}
	if len(candidates) == 0 {
		return result
	}
	if !windows.GetCurrentProcessToken().IsElevated() {
		result.Errors = append(result.Errors, "修复文件权限需要以管理员身份运行")
		result.Failed = len(candidates)
		return result
	}
	user, _, err := currentACLUser()
	if err != nil {
		result.Errors = append(result.Errors, "读取当前用户失败："+err.Error())
		result.Failed = len(candidates)
		return result
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		di := strings.Count(candidates[i].Path, string(os.PathSeparator))
		dj := strings.Count(candidates[j].Path, string(os.PathSeparator))
		if di == dj {
			return candidates[i].Path < candidates[j].Path
		}
		return di < dj
	})
	for index, candidate := range candidates {
		if err := ContextError(ctx); err != nil {
			result.Failed += len(candidates) - index
			break
		}
		if _, statErr := os.Lstat(candidate.Path); statErr != nil {
			result.Failed++
			result.Errors = append(result.Errors, candidate.Path+"："+statErr.Error())
			continue
		}
		if setErr := windows.SetNamedSecurityInfo(longPath(candidate.Path), windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION, user, nil, nil, nil); setErr != nil {
			result.Failed++
			result.Errors = append(result.Errors, candidate.Path+"：设置所有者失败："+setErr.Error())
			continue
		}
		cmd := exec.CommandContext(ctx, "icacls", longPath(candidate.Path), "/reset")
		if output, resetErr := cmd.CombinedOutput(); resetErr != nil {
			result.Failed++
			result.Errors = append(result.Errors, candidate.Path+"：重置继承失败："+strings.TrimSpace(string(output)))
			continue
		}
		result.Repaired++
		Report(report, "acl-repair", int64(index+1), int64(len(candidates)), candidate.Path)
	}
	return result
}
