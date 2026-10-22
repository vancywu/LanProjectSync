//go:build windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	foDelete          = 3
	fofSilent         = 0x0004
	fofNoConfirmation = 0x0010
	fofAllowUndo      = 0x0040
	fofNoErrorUI      = 0x0400
)

type shFileOpStruct struct {
	hwnd                  uintptr
	wFunc                 uint32
	pFrom                 *uint16
	pTo                   *uint16
	fFlags                uint16
	fAnyOperationsAborted int32
	hNameMappings         uintptr
	lpszProgressTitle     *uint16
}

var (
	shell32             = windows.NewLazySystemDLL("shell32.dll")
	procSHFileOperation = shell32.NewProc("SHFileOperationW")
)

func protectedLocalPath(path string) bool {
	clean := strings.ToLower(filepath.Clean(path))
	if clean == "" || filepath.Dir(clean) == clean {
		return true
	}
	protected := []string{`c:\windows`, `c:\program files`, `c:\program files (x86)`, `c:\programdata`}
	if clean == `c:\users` {
		return true
	}
	for _, root := range protected {
		if clean == root || strings.HasPrefix(clean, root+`\`) {
			return true
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		if strings.EqualFold(clean, filepath.Clean(home)) {
			return true
		}
	}
	return false
}

// recycleLocalPath uses the Windows shell so delete goes to the Recycle Bin
// instead of removing experiment data permanently.
func recycleLocalPath(path string) error {
	clean := filepath.Clean(path)
	if !filepath.IsAbs(clean) {
		return fmt.Errorf("只能删除绝对路径")
	}
	if protectedLocalPath(clean) {
		return fmt.Errorf("系统目录、用户主目录或盘符根禁止删除")
	}
	if _, err := os.Lstat(clean); err != nil {
		return err
	}
	from := utf16DoubleNull(clean)
	op := shFileOpStruct{
		wFunc:  foDelete,
		pFrom:  from,
		fFlags: fofAllowUndo | fofNoConfirmation | fofSilent | fofNoErrorUI,
	}
	result, _, _ := procSHFileOperation.Call(uintptr(unsafe.Pointer(&op)))
	if result != 0 {
		return fmt.Errorf("移到回收站失败（Shell 返回 %d）", result)
	}
	if op.fAnyOperationsAborted != 0 {
		return fmt.Errorf("删除已取消")
	}
	return nil
}

func utf16DoubleNull(value string) *uint16 {
	units, err := windows.UTF16FromString(value)
	if err != nil {
		return nil
	}
	units = append(units, 0)
	return &units[0]
}
