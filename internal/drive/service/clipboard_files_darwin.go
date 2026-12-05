//go:build darwin && cgo

package service

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Cocoa
#import <Cocoa/Cocoa.h>
#include <stdlib.h>
#include <string.h>

static char* syncnestClipboardFilePaths(void) {
	@autoreleasepool {
		NSDictionary *options = @{NSPasteboardURLReadingFileURLsOnlyKey: @YES};
		NSArray<NSURL *> *urls = [[NSPasteboard generalPasteboard]
			readObjectsForClasses:@[[NSURL class]] options:options];
		NSMutableArray<NSString *> *paths = [NSMutableArray array];
		for (NSURL *url in urls) {
			if ([url isFileURL] && [url path] != nil) {
				[paths addObject:[url path]];
			}
		}
		if ([paths count] == 0) {
			return NULL;
		}
		NSData *json = [NSJSONSerialization dataWithJSONObject:paths options:0 error:nil];
		if (json == nil) {
			return NULL;
		}
		NSUInteger length = [json length];
		char *value = malloc(length + 1);
		if (value == NULL) {
			return NULL;
		}
		memcpy(value, [json bytes], length);
		value[length] = '\0';
		return value;
	}
}

static int syncnestSetClipboardFilePaths(const char* value) {
	@autoreleasepool {
		NSData *json = [NSData dataWithBytes:value length:strlen(value)];
		NSArray<NSString *> *paths = [NSJSONSerialization JSONObjectWithData:json options:0 error:nil];
		if (![paths isKindOfClass:[NSArray class]] || [paths count] == 0) {
			return 0;
		}
		NSMutableArray<NSURL *> *urls = [NSMutableArray arrayWithCapacity:[paths count]];
		for (NSString *path in paths) {
			if (![path isKindOfClass:[NSString class]] || [path length] == 0) {
				return 0;
			}
			[urls addObject:[NSURL fileURLWithPath:path]];
		}
		NSPasteboard *pasteboard = [NSPasteboard generalPasteboard];
		[pasteboard clearContents];
		return [pasteboard writeObjects:urls] ? 1 : 0;
	}
}
*/
import "C"

import (
	"encoding/json"
	"errors"
	"unsafe"
)

func (s *FolderService) ClipboardFiles() ([]string, error) {
	value := C.syncnestClipboardFilePaths()
	if value == nil {
		return nil, nil
	}
	defer C.free(unsafe.Pointer(value))
	var paths []string
	if err := json.Unmarshal([]byte(C.GoString(value)), &paths); err != nil {
		return nil, err
	}
	return paths, nil
}

func (s *FolderService) writeClipboardFiles(paths []string) error {
	value, err := json.Marshal(paths)
	if err != nil {
		return err
	}
	encoded := C.CString(string(value))
	defer C.free(unsafe.Pointer(encoded))
	if C.syncnestSetClipboardFilePaths(encoded) == 0 {
		return errors.New("无法将文件写入系统剪贴板")
	}
	return nil
}
