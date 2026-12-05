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
*/
import "C"

import (
	"encoding/json"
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
