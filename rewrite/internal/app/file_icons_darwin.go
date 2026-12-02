//go:build darwin && cgo

package app

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework AppKit -framework CoreGraphics -framework ImageIO -framework UniformTypeIdentifiers
#import <AppKit/AppKit.h>
#import <CoreGraphics/CoreGraphics.h>
#import <ImageIO/ImageIO.h>
#import <UniformTypeIdentifiers/UniformTypeIdentifiers.h>
#include <stdlib.h>
#include <string.h>

static int lps_darwin_file_icon_png(const char *ext, int isDir, int size, void **outData, size_t *outLen) {
	if (!outData || !outLen || size <= 0) {
		return 0;
	}
	*outData = NULL;
	*outLen = 0;
	@autoreleasepool {
		if (@available(macOS 11.0, *)) {
			UTType *ut = nil;
			if (isDir) {
				ut = UTTypeFolder;
			} else {
				if (ext && ext[0] != '\0') {
					NSString *nsExt = [NSString stringWithUTF8String:ext];
					if (nsExt && [nsExt length] > 0) {
						ut = [UTType typeWithFilenameExtension:nsExt];
					}
				}
				if (!ut) {
					ut = UTTypeData;
				}
			}
			NSImage *img = [[NSWorkspace sharedWorkspace] iconForContentType:ut];
			if (!img) {
				return 0;
			}
			NSRect rect = NSMakeRect(0, 0, (CGFloat)size, (CGFloat)size);
			CGImageRef cgImg = [img CGImageForProposedRect:&rect context:NULL hints:nil];
			if (!cgImg) {
				return 0;
			}
			CGColorSpaceRef cs = CGColorSpaceCreateWithName(kCGColorSpaceSRGB);
			if (!cs) {
				cs = CGColorSpaceCreateDeviceRGB();
			}
			if (!cs) {
				return 0;
			}
			CGContextRef ctx = CGBitmapContextCreate(
				NULL,
				(size_t)size,
				(size_t)size,
				8,
				(size_t)size * 4,
				cs,
				kCGImageAlphaPremultipliedLast | kCGBitmapByteOrder32Big
			);
			CGColorSpaceRelease(cs);
			if (!ctx) {
				return 0;
			}
			CGContextSetInterpolationQuality(ctx, kCGInterpolationHigh);
			CGContextClearRect(ctx, CGRectMake(0, 0, (CGFloat)size, (CGFloat)size));
			CGContextDrawImage(ctx, CGRectMake(0, 0, (CGFloat)size, (CGFloat)size), cgImg);
			CGImageRef scaled = CGBitmapContextCreateImage(ctx);
			CGContextRelease(ctx);
			if (!scaled) {
				return 0;
			}
			CFMutableDataRef data = CFDataCreateMutable(kCFAllocatorDefault, 0);
			if (!data) {
				CGImageRelease(scaled);
				return 0;
			}
			CGImageDestinationRef dest = CGImageDestinationCreateWithData(data, (CFStringRef)UTTypePNG.identifier, 1, NULL);
			if (!dest) {
				CFRelease(data);
				CGImageRelease(scaled);
				return 0;
			}
			CGImageDestinationAddImage(dest, scaled, NULL);
			BOOL ok = CGImageDestinationFinalize(dest);
			CFRelease(dest);
			CGImageRelease(scaled);
			if (!ok) {
				CFRelease(data);
				return 0;
			}
			CFIndex len = CFDataGetLength(data);
			if (len <= 0) {
				CFRelease(data);
				return 0;
			}
			void *buf = malloc((size_t)len);
			if (!buf) {
				CFRelease(data);
				return 0;
			}
			memcpy(buf, CFDataGetBytePtr(data), (size_t)len);
			CFRelease(data);
			*outData = buf;
			*outLen = (size_t)len;
			return 1;
		}
		return 0;
	}
}
*/
import "C"

import (
	"encoding/base64"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"unsafe"
)

var darwinShellIconCache sync.Map

// ShellFileIcon returns the macOS Finder icon for a file extension or folder as
// a base64-encoded PNG data URL. Only the extension is inspected, avoiding disk
// access so remote listings share the exact same lightweight icon lookup.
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
	lowerExt := strings.ToLower(extension)
	key := "file:" + lowerExt + ":" + strconv.Itoa(size)
	if isDir {
		key = "dir:" + strconv.Itoa(size)
	}
	if cached, ok := darwinShellIconCache.Load(key); ok {
		return cached.(string)
	}
	value := extractDarwinShellIcon(strings.TrimPrefix(lowerExt, "."), isDir, size)
	actual, _ := darwinShellIconCache.LoadOrStore(key, value)
	return actual.(string)
}

func extractDarwinShellIcon(ext string, isDir bool, size int) string {
	cExt := C.CString(ext)
	defer C.free(unsafe.Pointer(cExt))
	dirFlag := C.int(0)
	if isDir {
		dirFlag = 1
	}
	var outData unsafe.Pointer
	var outLen C.size_t
	if C.lps_darwin_file_icon_png(cExt, dirFlag, C.int(size), &outData, &outLen) == 0 || outData == nil || outLen == 0 {
		if outData != nil {
			C.free(outData)
		}
		return ""
	}
	defer C.free(outData)
	raw := C.GoBytes(outData, C.int(outLen))
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(raw)
}
