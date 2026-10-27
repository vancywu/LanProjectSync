//go:build windows

package assistant

import (
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

func protect(raw []byte) ([]byte, error) {
	if len(raw) == 0 {
		return nil, errors.New("空密钥")
	}
	return crypt(raw, true)
}

func unprotect(raw []byte) ([]byte, error) {
	if len(raw) == 0 {
		return nil, errors.New("空密钥")
	}
	return crypt(raw, false)
}

func crypt(raw []byte, encrypt bool) ([]byte, error) {
	in := windows.DataBlob{Size: uint32(len(raw)), Data: &raw[0]}
	var out windows.DataBlob
	var err error
	if encrypt {
		err = windows.CryptProtectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	} else {
		err = windows.CryptUnprotectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	}
	if err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	buf := make([]byte, out.Size)
	copy(buf, unsafe.Slice(out.Data, out.Size))
	return buf, nil
}
