//go:build darwin && !cgo

package service

import "errors"

func (s *FolderService) ClipboardFiles() ([]string, error) {
	return nil, nil
}

func (s *FolderService) writeClipboardFiles([]string) error {
	return errors.New("当前 macOS 构建不支持复制文件到系统剪贴板")
}
