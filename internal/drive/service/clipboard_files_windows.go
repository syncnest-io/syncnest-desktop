//go:build windows

package service

import (
	"fmt"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const clipboardFormatFileDrop = 15

var (
	clipboardUser32          = windows.NewLazySystemDLL("user32.dll")
	clipboardShell32         = windows.NewLazySystemDLL("shell32.dll")
	procOpenClipboard        = clipboardUser32.NewProc("OpenClipboard")
	procCloseClipboard       = clipboardUser32.NewProc("CloseClipboard")
	procGetClipboardData     = clipboardUser32.NewProc("GetClipboardData")
	procClipboardFormatReady = clipboardUser32.NewProc("IsClipboardFormatAvailable")
	procDragQueryFile        = clipboardShell32.NewProc("DragQueryFileW")
)

func (s *FolderService) ClipboardFiles() ([]string, error) {
	ready, _, _ := procClipboardFormatReady.Call(clipboardFormatFileDrop)
	if ready == 0 {
		return nil, nil
	}
	opened, _, openErr := procOpenClipboard.Call(0)
	if opened == 0 {
		return nil, fmt.Errorf("读取文件剪贴板: %w", openErr)
	}
	defer procCloseClipboard.Call()

	handle, _, handleErr := procGetClipboardData.Call(clipboardFormatFileDrop)
	if handle == 0 {
		return nil, fmt.Errorf("读取文件剪贴板: %w", handleErr)
	}
	count, _, _ := procDragQueryFile.Call(handle, ^uintptr(0), 0, 0)
	paths := make([]string, 0, count)
	for index := uintptr(0); index < count; index++ {
		length, _, queryErr := procDragQueryFile.Call(handle, index, 0, 0)
		if length == 0 {
			if queryErr != syscall.Errno(0) {
				return nil, fmt.Errorf("读取文件剪贴板路径: %w", queryErr)
			}
			continue
		}
		buffer := make([]uint16, length+1)
		read, _, queryErr := procDragQueryFile.Call(handle, index, uintptr(unsafe.Pointer(&buffer[0])), length+1)
		if read == 0 {
			return nil, fmt.Errorf("读取文件剪贴板路径: %w", queryErr)
		}
		paths = append(paths, windows.UTF16ToString(buffer))
	}
	return paths, nil
}
