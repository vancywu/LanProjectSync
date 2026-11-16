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
	"sync"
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

const (
	aclRepairMaxWorkers = 4
	aclRepairMaxErrors  = 1000
)

type aclRepairWork struct {
	candidate ACLCandidate
	aliases   int
	depth     int
}

type aclRepairOutcome struct {
	work      aclRepairWork
	err       error
	cancelled bool
}

func aclRepairPathKey(path string) string {
	clean := filepath.Clean(path)
	if absolute, err := filepath.Abs(clean); err == nil {
		clean = absolute
	}
	return strings.ToUpper(clean)
}

func aclRepairPathDepth(path string) int {
	clean := filepath.Clean(path)
	volume := filepath.VolumeName(clean)
	relative := strings.TrimLeft(clean[len(volume):], string(os.PathSeparator))
	if relative == "" {
		return 0
	}
	return 1 + strings.Count(relative, string(os.PathSeparator))
}

func repairACLPath(ctx context.Context, candidate ACLCandidate, user *windows.SID) (error, bool) {
	if err := ContextError(ctx); err != nil {
		return nil, true
	}
	if _, err := os.Lstat(candidate.Path); err != nil {
		return fmt.Errorf("%s：%w", candidate.Path, err), false
	}
	if err := ContextError(ctx); err != nil {
		return nil, true
	}
	if err := windows.SetNamedSecurityInfo(longPath(candidate.Path), windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION, user, nil, nil, nil); err != nil {
		return fmt.Errorf("%s：设置所有者失败：%w", candidate.Path, err), false
	}
	if err := ContextError(ctx); err != nil {
		return fmt.Errorf("%s：所有者已更新，权限重置被取消", candidate.Path), false
	}
	cmd := exec.CommandContext(ctx, "icacls", longPath(candidate.Path), "/reset")
	output, err := cmd.CombinedOutput()
	if err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("%s：所有者已更新，权限重置被取消", candidate.Path), false
		}
		return fmt.Errorf("%s：重置继承失败：%s", candidate.Path, strings.TrimSpace(string(output))), false
	}
	return nil, false
}

// RepairACLs sets the owner to the signed-in user and re-enables inheritance.
// Independent paths at the same depth can be repaired in parallel. Processing
// each depth level completely before the next prevents a parent directory and
// its descendants from racing over inherited ACL changes.
func RepairACLs(ctx context.Context, candidates []ACLCandidate, report Reporter) ACLRepairResult {
	result := ACLRepairResult{}
	if len(candidates) == 0 {
		return result
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ContextError(ctx); err != nil {
		result.Cancelled = len(candidates)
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
	if err := ContextError(ctx); err != nil {
		result.Cancelled = len(candidates)
		return result
	}

	// Projects can overlap, so collapse identical paths before dispatching work.
	// This prevents two workers from running icacls on the same object at once.
	work := make([]aclRepairWork, 0, len(candidates))
	byPath := make(map[string]int, len(candidates))
	for index, candidate := range candidates {
		if index&1023 == 0 && ctx.Err() != nil {
			result.Cancelled = len(candidates)
			return result
		}
		key := aclRepairPathKey(candidate.Path)
		if prior, ok := byPath[key]; ok {
			work[prior].aliases++
			continue
		}
		byPath[key] = len(work)
		work = append(work, aclRepairWork{candidate: candidate, aliases: 1, depth: aclRepairPathDepth(candidate.Path)})
	}
	sort.SliceStable(work, func(i, j int) bool {
		if work[i].depth == work[j].depth {
			return strings.ToUpper(work[i].candidate.Path) < strings.ToUpper(work[j].candidate.Path)
		}
		return work[i].depth < work[j].depth
	})
	// Sorting reorders the compact work list, so the deduplication map is no
	// longer needed and can be released before processing large projects.
	byPath = nil

	completed := 0
	errorOverflow := 0
	appendError := func(err error, aliases int) {
		if len(result.Errors) < aclRepairMaxErrors {
			result.Errors = append(result.Errors, err.Error())
		} else {
			errorOverflow += aliases
		}
	}

	for start := 0; start < len(work); {
		if ctx.Err() != nil {
			for index := start; index < len(work); index++ {
				result.Cancelled += work[index].aliases
			}
			break
		}
		end := start + 1
		for end < len(work) && work[end].depth == work[start].depth {
			end++
		}
		workerCount := end - start
		if workerCount > aclRepairMaxWorkers {
			workerCount = aclRepairMaxWorkers
		}
		jobs := make(chan aclRepairWork)
		outcomes := make(chan aclRepairOutcome, workerCount)
		var workers sync.WaitGroup
		workers.Add(workerCount)
		for worker := 0; worker < workerCount; worker++ {
			go func() {
				defer workers.Done()
				for item := range jobs {
					if ctx.Err() != nil {
						outcomes <- aclRepairOutcome{work: item, cancelled: true}
						continue
					}
					err, cancelled := repairACLPath(ctx, item.candidate, user)
					outcomes <- aclRepairOutcome{work: item, err: err, cancelled: cancelled}
				}
			}()
		}

		var submitted sync.WaitGroup
		submitted.Add(1)
		go func(first, last int) {
			defer submitted.Done()
			defer close(jobs)
			for index := first; index < last; index++ {
				select {
				case jobs <- work[index]:
				case <-ctx.Done():
					return
				}
			}
		}(start, end)
		go func() {
			workers.Wait()
			close(outcomes)
		}()

		sent := 0
		for outcome := range outcomes {
			sent++
			aliases := outcome.work.aliases
			if outcome.cancelled {
				result.Cancelled += aliases
				continue
			}
			completed += aliases
			if outcome.err != nil {
				result.Failed += aliases
				appendError(outcome.err, aliases)
			} else {
				result.Repaired += aliases
			}
			Report(report, "acl-repair", int64(completed), int64(len(candidates)), outcome.work.candidate.Path)
		}
		submitted.Wait()
		for index := start + sent; index < end; index++ {
			result.Cancelled += work[index].aliases
		}
		start = end
	}
	if errorOverflow > 0 {
		result.Errors = append(result.Errors, fmt.Sprintf("另有 %d 项错误未展开", errorOverflow))
	}
	return result
}
