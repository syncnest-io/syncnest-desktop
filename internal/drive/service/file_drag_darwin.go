//go:build darwin && cgo

package service

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Cocoa
#import <Cocoa/Cocoa.h>
#include <stdlib.h>
#include <string.h>

@interface SyncNestDraggingSource : NSObject <NSDraggingSource>
@end

@implementation SyncNestDraggingSource
- (NSDragOperation)draggingSession:(NSDraggingSession *)session
	sourceOperationMaskForDraggingContext:(NSDraggingContext)context {
	return context == NSDraggingContextOutsideApplication ? NSDragOperationCopy : NSDragOperationMove;
}
@end

static SyncNestDraggingSource *syncnestDraggingSource(void) {
	static SyncNestDraggingSource *source = nil;
	static dispatch_once_t onceToken;
	dispatch_once(&onceToken, ^{
		source = [[SyncNestDraggingSource alloc] init];
	});
	return source;
}

static int syncnestStartFileDrag(void *windowPointer, const char *value) {
	@autoreleasepool {
		if (windowPointer == NULL || value == NULL) {
			return 0;
		}
		NSWindow *window = (__bridge NSWindow *)windowPointer;
		NSView *view = [window contentView];
		if (view == nil) {
			return 0;
		}

		NSData *json = [NSData dataWithBytes:value length:strlen(value)];
		NSArray<NSString *> *paths = [NSJSONSerialization JSONObjectWithData:json options:0 error:nil];
		if (![paths isKindOfClass:[NSArray class]] || [paths count] == 0) {
			return 0;
		}

		NSPoint location = [window mouseLocationOutsideOfEventStream];
		NSPoint viewLocation = [view convertPoint:location fromView:nil];
		NSMutableArray<NSDraggingItem *> *items = [NSMutableArray arrayWithCapacity:[paths count]];
		NSUInteger index = 0;
		for (NSString *path in paths) {
			if (![path isKindOfClass:[NSString class]] || [path length] == 0) {
				return 0;
			}
			NSURL *url = [NSURL fileURLWithPath:path];
			NSDraggingItem *item = [[NSDraggingItem alloc] initWithPasteboardWriter:url];
			NSImage *icon = [[NSWorkspace sharedWorkspace] iconForFile:path];
			CGFloat offset = MIN((CGFloat)index * 3.0, 12.0);
			NSRect frame = NSMakeRect(viewLocation.x - 24.0 + offset,
				viewLocation.y - 24.0 - offset, 48.0, 48.0);
			[item setDraggingFrame:frame contents:icon];
			[items addObject:item];
			index++;
		}

		if (([NSEvent pressedMouseButtons] & 1) == 0) {
			return -1;
		}

		// AppKit requires the event that starts a dragging session to be a
		// left-mouse-down event. The Wails call reaches this code through the
		// webview bridge, so NSApp.currentEvent is usually the bridge event
		// rather than the original mouse event. Recreate the initiating event
		// at the current pointer position while the physical button is held.
		NSEvent *event = [NSEvent mouseEventWithType:NSEventTypeLeftMouseDown
			location:location
			modifierFlags:[NSEvent modifierFlags]
			timestamp:[NSProcessInfo processInfo].systemUptime
			windowNumber:[window windowNumber]
			context:nil
			eventNumber:0
			clickCount:1
			pressure:1.0];
		if (event == nil) {
			return 0;
		}

		NSDraggingSession *session = [view beginDraggingSessionWithItems:items
			event:event
			source:syncnestDraggingSource()];
		if (session == nil) {
			return 0;
		}
		return 1;
	}
}
*/
import "C"

import (
	"encoding/json"
	"errors"
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/application"
)

func (s *FolderService) startFileDrag(paths []string) error {
	if s.app == nil {
		return errors.New("无法访问应用窗口")
	}
	value, err := json.Marshal(paths)
	if err != nil {
		return err
	}
	encoded := C.CString(string(value))
	defer C.free(unsafe.Pointer(encoded))

	return application.InvokeSyncWithError(func() error {
		window := s.app.Window.Current()
		if window == nil {
			for _, candidate := range s.app.Window.GetAll() {
				if candidate.NativeWindow() != nil {
					window = candidate
					break
				}
			}
		}
		if window == nil {
			return errors.New("无法访问应用窗口")
		}
		nativeWindow := window.NativeWindow()
		if nativeWindow == nil {
			return errors.New("无法访问应用窗口")
		}

		switch C.syncnestStartFileDrag(nativeWindow, encoded) {
		case 1:
			return nil
		case -1:
			return errors.New("请按住鼠标左键拖动文件")
		default:
			return errors.New("无法启动系统文件拖拽")
		}
	})
}
