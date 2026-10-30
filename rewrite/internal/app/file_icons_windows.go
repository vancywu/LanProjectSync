//go:build windows

package app

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	shgfiIcon              = 0x000000100
	shgfiUseFileAttributes = 0x000000010
	fileAttributeDirectory = 0x00000010
	fileAttributeNormal    = 0x00000080
	dibRGBColors           = 0
	diNormal               = 0x0003
)

type shellFileInfo struct {
	icon        windows.Handle
	iconIndex   int32
	attributes  uint32
	displayName [260]uint16
	typeName    [80]uint16
}

type bitmapInfoHeader struct {
	size          uint32
	width         int32
	height        int32
	planes        uint16
	bitCount      uint16
	compression   uint32
	sizeImage     uint32
	xPelsPerMeter int32
	yPelsPerMeter int32
	clrUsed       uint32
	clrImportant  uint32
}

type rgbQuad struct{ blue, green, red, reserved byte }

type bitmapInfo struct {
	header bitmapInfoHeader
	color  rgbQuad
}

var (
	fileIconShell32        = windows.NewLazySystemDLL("shell32.dll")
	fileIconUser32         = windows.NewLazySystemDLL("user32.dll")
	fileIconGDI32          = windows.NewLazySystemDLL("gdi32.dll")
	procSHGetFileInfoW     = fileIconShell32.NewProc("SHGetFileInfoW")
	procDestroyIcon        = fileIconUser32.NewProc("DestroyIcon")
	procDrawIconEx         = fileIconUser32.NewProc("DrawIconEx")
	procCreateCompatibleDC = fileIconGDI32.NewProc("CreateCompatibleDC")
	procCreateDIBSection   = fileIconGDI32.NewProc("CreateDIBSection")
	procSelectObject       = fileIconGDI32.NewProc("SelectObject")
	procDeleteObject       = fileIconGDI32.NewProc("DeleteObject")
	procDeleteDC           = fileIconGDI32.NewProc("DeleteDC")
	shellIconCache         sync.Map
)

// ShellFileIcon returns the local Windows Shell icon for a file association.
// A name is used only for its extension; SHGFI_USEFILEATTRIBUTES avoids any
// disk access, so remote listings receive the same lightweight lookup.
func (a *App) ShellFileIcon(name string, isDir bool, size int) string {
	if size < 16 {
		size = 16
	}
	if size > 96 {
		size = 96
	}
	extension := filepath.Ext(name)
	if len(extension) > 32 {
		extension = ""
	}
	key := "file:" + strings.ToLower(extension) + ":" + strconv.Itoa(size)
	attributes := uint32(fileAttributeNormal)
	shellPath := "file" + extension
	if isDir {
		key = "dir:" + strconv.Itoa(size)
		attributes = fileAttributeDirectory
		shellPath = "folder"
	}
	if cached, ok := shellIconCache.Load(key); ok {
		return cached.(string)
	}
	value := extractShellIcon(shellPath, attributes, size)
	actual, _ := shellIconCache.LoadOrStore(key, value)
	return actual.(string)
}

func extractShellIcon(path string, attributes uint32, size int) string {
	pathPtr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return ""
	}
	var info shellFileInfo
	_, _, _ = procSHGetFileInfoW.Call(
		uintptr(unsafe.Pointer(pathPtr)), uintptr(attributes), uintptr(unsafe.Pointer(&info)),
		unsafe.Sizeof(info), shgfiIcon|shgfiUseFileAttributes,
	)
	runtime.KeepAlive(pathPtr)
	runtime.KeepAlive(&info)
	if info.icon == 0 {
		return ""
	}
	defer procDestroyIcon.Call(uintptr(info.icon))

	hdc, _, _ := procCreateCompatibleDC.Call(0)
	if hdc == 0 {
		return ""
	}
	defer procDeleteDC.Call(hdc)

	bmi := bitmapInfo{
		header: bitmapInfoHeader{
			size: uint32(unsafe.Sizeof(bitmapInfoHeader{})), width: int32(size), height: -int32(size),
			planes: 1, bitCount: 32, compression: 0, sizeImage: uint32(size * size * 4),
		},
	}
	var pixels unsafe.Pointer
	hbitmap, _, _ := procCreateDIBSection.Call(
		hdc, uintptr(unsafe.Pointer(&bmi)), dibRGBColors, uintptr(unsafe.Pointer(&pixels)), 0, 0,
	)
	runtime.KeepAlive(&bmi)
	runtime.KeepAlive(&pixels)
	if hbitmap == 0 || pixels == nil {
		return ""
	}
	defer procDeleteObject.Call(hbitmap)
	previous, _, _ := procSelectObject.Call(hdc, hbitmap)
	if previous == 0 || previous == ^uintptr(0) {
		return ""
	}
	defer procSelectObject.Call(hdc, previous)
	for i := 0; i < size*size*4; i++ {
		*(*byte)(unsafe.Add(pixels, i)) = 0
	}
	ok, _, _ := procDrawIconEx.Call(hdc, 0, 0, uintptr(info.icon), uintptr(size), uintptr(size), 0, 0, diNormal)
	if ok == 0 {
		return ""
	}

	imageData := image.NewRGBA(image.Rect(0, 0, size, size))
	raw := unsafe.Slice((*byte)(pixels), size*size*4)
	allTransparent := true
	for i := 0; i < size*size; i++ {
		source := i * 4
		target := i * 4
		alpha := raw[source+3]
		if alpha != 0 {
			allTransparent = false
		}
		imageData.Pix[target] = raw[source+2]
		imageData.Pix[target+1] = raw[source+1]
		imageData.Pix[target+2] = raw[source]
		imageData.Pix[target+3] = alpha
	}
	if allTransparent {
		for i := 0; i < size*size; i++ {
			base := i * 4
			if imageData.Pix[base] != 0 || imageData.Pix[base+1] != 0 || imageData.Pix[base+2] != 0 {
				imageData.Pix[base+3] = 0xff
			}
		}
	}
	var encoded bytes.Buffer
	if png.Encode(&encoded, imageData) != nil {
		return ""
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(encoded.Bytes())
}
