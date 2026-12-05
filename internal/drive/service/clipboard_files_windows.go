//go:build windows

package service

import (
	"fmt"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const clipboardFormatFileDrop = 15
const (
	globalMemoryMoveable = 0x0002
	globalMemoryZeroInit = 0x0040
	dropFilesHeaderSize  = 20
)

var (
	clipboardUser32          = windows.NewLazySystemDLL("user32.dll")
	clipboardShell32         = windows.NewLazySystemDLL("shell32.dll")
	clipboardKernel32        = windows.NewLazySystemDLL("kernel32.dll")
	procOpenClipboard        = clipboardUser32.NewProc("OpenClipboard")
	procCloseClipboard       = clipboardUser32.NewProc("CloseClipboard")
	procEmptyClipboard       = clipboardUser32.NewProc("EmptyClipboard")
	procGetClipboardData     = clipboardUser32.NewProc("GetClipboardData")
	procSetClipboardData     = clipboardUser32.NewProc("SetClipboardData")
	procClipboardFormatReady = clipboardUser32.NewProc("IsClipboardFormatAvailable")
	procDragQueryFile        = clipboardShell32.NewProc("DragQueryFileW")
	procGlobalAlloc          = clipboardKernel32.NewProc("GlobalAlloc")
	procGlobalFree           = clipboardKernel32.NewProc("GlobalFree")
	procGlobalLock           = clipboardKernel32.NewProc("GlobalLock")
	procGlobalUnlock         = clipboardKernel32.NewProc("GlobalUnlock")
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

type clipboardDropFiles struct {
	FilesOffset uint32
	X           int32
	Y           int32
	NonClient   int32
	Wide        int32
}

func (s *FolderService) writeClipboardFiles(paths []string) error {
	encoded := make([]uint16, 0)
	for _, path := range paths {
		value, err := windows.UTF16FromString(path)
		if err != nil {
			return fmt.Errorf("编码文件剪贴板路径: %w", err)
		}
		encoded = append(encoded, value...)
	}
	encoded = append(encoded, 0)
	byteSize := uintptr(dropFilesHeaderSize + len(encoded)*2)
	handle, _, allocErr := procGlobalAlloc.Call(globalMemoryMoveable|globalMemoryZeroInit, byteSize)
	if handle == 0 {
		return fmt.Errorf("分配文件剪贴板内存: %w", allocErr)
	}
	ownedByClipboard := false
	defer func() {
		if !ownedByClipboard {
			procGlobalFree.Call(handle)
		}
	}()

	memory, _, lockErr := procGlobalLock.Call(handle)
	if memory == 0 {
		return fmt.Errorf("锁定文件剪贴板内存: %w", lockErr)
	}
	header := (*clipboardDropFiles)(unsafe.Pointer(memory))
	header.FilesOffset = dropFilesHeaderSize
	header.Wide = 1
	destination := unsafe.Slice((*uint16)(unsafe.Add(unsafe.Pointer(memory), dropFilesHeaderSize)), len(encoded))
	copy(destination, encoded)
	procGlobalUnlock.Call(handle)

	opened, _, openErr := procOpenClipboard.Call(0)
	if opened == 0 {
		return fmt.Errorf("写入文件剪贴板: %w", openErr)
	}
	defer procCloseClipboard.Call()
	cleared, _, clearErr := procEmptyClipboard.Call()
	if cleared == 0 {
		return fmt.Errorf("清空文件剪贴板: %w", clearErr)
	}
	stored, _, storeErr := procSetClipboardData.Call(clipboardFormatFileDrop, handle)
	if stored == 0 {
		return fmt.Errorf("保存文件剪贴板: %w", storeErr)
	}
	ownedByClipboard = true
	return nil
}
