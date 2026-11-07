//go:build windows

package engine

import (
	"golang.org/x/sys/windows"
)

// copyWindowsACL preserves the target object's existing DACL when a staged file
// replaces it. Owner and group are deliberately not copied: those are the
// identity of the creating process, and copying an old elevated owner back onto
// every replacement is what kept files stuck on BUILTIN\Administrators. New
// files created through asUser are owned by the signed-in user, and the repair
// tool normalizes existing trees. Failure is best-effort; inheriting the
// parent ACL is still safe.
func copyWindowsACL(source, destination string) error {
	if source == destination {
		return nil
	}
	sd, err := windows.GetNamedSecurityInfo(longPath(source), windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil || sd == nil {
		return err
	}
	dacl, _, daclErr := sd.DACL()
	if daclErr != nil {
		return daclErr
	}
	return windows.SetNamedSecurityInfo(longPath(destination), windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION, nil, nil, dacl, nil)
}
