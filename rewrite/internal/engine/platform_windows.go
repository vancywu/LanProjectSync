package engine

import (
	"fmt"
	"os"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

func replaceFile(from, to string) error {
	a, e := windows.UTF16PtrFromString(from)
	if e != nil {
		return e
	}
	b, e := windows.UTF16PtrFromString(to)
	if e != nil {
		return e
	}
	return windows.MoveFileEx(a, b, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH)
}
func linked(path string, info os.FileInfo) bool {
	p, e := windows.UTF16PtrFromString(path)
	if e != nil {
		return true
	}
	attrs, e := windows.GetFileAttributes(p)
	return e != nil || attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0
}

// Windows ReadDir already contains attributes, length and modification time in
// its native enumeration buffer. Use that snapshot during quick discovery; all
// actual reads/writes still go through rooted path and identity validation.
func enumeratedLink(path string, info os.FileInfo) bool {
	if attributes, ok := info.Sys().(*syscall.Win32FileAttributeData); ok {
		return attributes.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0
	}
	return linked(path, info)
}
func identity(path string, info os.FileInfo) string {
	p, e := windows.UTF16PtrFromString(path)
	if e != nil {
		return ""
	}
	handle, e := windows.CreateFile(p, windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if e != nil {
		return ""
	}
	defer windows.CloseHandle(handle)
	return identityHandle(handle)
}
func identityFile(file *os.File) string {
	if file == nil {
		return ""
	}
	return identityHandle(windows.Handle(file.Fd()))
}
func identityHandle(handle windows.Handle) string {
	var id windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(handle, &id) != nil {
		return ""
	}
	var basic struct {
		Creation, Access, Write, Change int64
		Attributes                      uint32
	}
	if windows.GetFileInformationByHandleEx(handle, 0, (*byte)(unsafe.Pointer(&basic)), uint32(unsafe.Sizeof(basic))) != nil || basic.Change == 0 {
		return ""
	}
	return fmt.Sprintf("%d|%d|%d|%d", id.VolumeSerialNumber, id.FileIndexHigh, id.FileIndexLow, basic.Change)
}
func diskFree(path string) (uint64, error) {
	p, e := windows.UTF16PtrFromString(path)
	if e != nil {
		return 0, e
	}
	var free, total, all uint64
	e = windows.GetDiskFreeSpaceEx(p, &free, &total, &all)
	return free, e
}

func objectIdentity(path string, info os.FileInfo) string {
	value := identity(path, info)
	return objectIdentityValue(value)
}
func objectIdentityFromFile(file *os.File, info os.FileInfo) string {
	return objectIdentityValue(identityFile(file))
}
func objectIdentityValue(value string) string {
	if i := strings.LastIndex(value, "|"); i >= 0 {
		return value[:i]
	}
	return value
}
