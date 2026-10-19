package engine

import (
	"os"
	"path"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// copyWindowsACL preserves the target object's existing DACL when a staged
// file replaces it. It intentionally does not copy SACL (auditing) because that
// requires SeSecurityPrivilege and is rarely appropriate for a user sync.
// Callers treat failure as best-effort; inheriting a parent ACL is still safe.
func copyWindowsACL(source, destination string) error {
	if source == destination {
		return nil
	}
	const info = windows.DACL_SECURITY_INFORMATION | windows.OWNER_SECURITY_INFORMATION | windows.GROUP_SECURITY_INFORMATION
	sd, err := windows.GetNamedSecurityInfo(longPath(source), windows.SE_FILE_OBJECT, info)
	if err != nil || sd == nil {
		return err
	}
	owner, _, ownerErr := sd.Owner()
	group, _, groupErr := sd.Group()
	dacl, _, daclErr := sd.DACL()
	if daclErr != nil {
		return daclErr
	}
	if ownerErr == nil && groupErr == nil {
		if err = windows.SetNamedSecurityInfo(longPath(destination), windows.SE_FILE_OBJECT, info, owner, group, dacl, nil); err == nil {
			return nil
		}
	}
	// Copying owner/group can require restore privileges; the access-control
	// list is the part that determines who can read/write the synced file.
	return windows.SetNamedSecurityInfo(longPath(destination), windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION, nil, nil, dacl, nil)
}

// preserveStageACL best-effort copies the ACL of the file being replaced (or
// the destination parent for a new file) onto the staged file before the
// rename. If the target object had explicit permissions, they survive the
// replace instead of silently becoming the staging directory's ACL.
func preserveStageACL(root, stage, name string, before *Entry) {
	source := filepath.Join(root, filepath.FromSlash(path.Dir(name)))
	if before != nil && before.Kind == "file" {
		source = filepath.Join(root, filepath.FromSlash(name))
	}
	destination := filepath.Join(stage, filepath.FromSlash(name))
	if fi, err := os.Lstat(destination); err != nil || !fi.Mode().IsRegular() {
		return
	}
	_ = copyWindowsACL(source, destination)
}
