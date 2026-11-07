//go:build windows

package engine

import (
	"fmt"
	"runtime"
	"sync"

	"golang.org/x/sys/windows"
)

var (
	userTokenOnce     sync.Once
	userToken         windows.Token
	userTokenErr      error
	userTokenRequired bool
)

// initUserToken captures the filtered (non-elevated) linked token of the
// current user. When the app runs elevated for privileged reads, writes wrapped
// in asUser are performed with this token so new files are owned by the user and
// inherit ACLs exactly as a normal process would create them.
func initUserToken() {
	var processToken windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_QUERY, &processToken); err != nil {
		userTokenRequired = true
		userTokenErr = err
		return
	}
	defer processToken.Close()
	if !processToken.IsElevated() {
		return
	}
	userTokenRequired = true
	linked, err := processToken.GetLinkedToken()
	if err != nil {
		// An elevated token without a linked filtered token is possible when
		// UAC is disabled or for built-in Administrator accounts. In that case
		// there is no alternate interactive identity to impersonate.
		userTokenRequired = false
		return
	}
	defer linked.Close()
	var impersonation windows.Token
	if err := windows.DuplicateTokenEx(linked, windows.TOKEN_QUERY|windows.TOKEN_IMPERSONATE, nil,
		windows.SecurityImpersonation, windows.TokenImpersonation, &impersonation); err != nil {
		userTokenErr = err
		return
	}
	userToken = impersonation
}

// asUser runs fn under the filtered user token. LockOSThread is required: Go
// may otherwise resume the goroutine on a different OS thread and leak the
// elevated identity into a later filesystem call.
func asUser(fn func() error) error {
	userTokenOnce.Do(initUserToken)
	if userToken == 0 {
		if userTokenRequired {
			return fmt.Errorf("无法切换到当前用户权限，已阻止以管理员身份写入：%w", userTokenErr)
		}
		return fn()
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.SetThreadToken(nil, userToken); err != nil {
		return fmt.Errorf("无法切换到当前用户权限，已阻止以管理员身份写入：%w", err)
	}
	defer windows.RevertToSelf()
	return fn()
}

func userTokenAvailable() bool {
	userTokenOnce.Do(initUserToken)
	return userToken != 0
}
