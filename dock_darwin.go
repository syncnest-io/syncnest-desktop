//go:build darwin && cgo

package main

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Cocoa
#import <Cocoa/Cocoa.h>

// syncnestSetDockIconVisible switches the process between a regular app with a
// Dock icon and an accessory (menu-bar-only) app. AppKit requires activation
// policy changes on the main thread, and Wails window hooks run on a worker
// goroutine, so the change is posted to the main queue.
static void syncnestSetDockIconVisible(int visible) {
	dispatch_async(dispatch_get_main_queue(), ^{
		if (visible) {
			[NSApp setActivationPolicy:NSApplicationActivationPolicyRegular];
			[NSApp activateIgnoringOtherApps:YES];
			return;
		}
		[NSApp setActivationPolicy:NSApplicationActivationPolicyAccessory];
	});
}
*/
import "C"

func setDockIconVisible(visible bool) {
	if visible {
		C.syncnestSetDockIconVisible(1)
		return
	}
	C.syncnestSetDockIconVisible(0)
}
