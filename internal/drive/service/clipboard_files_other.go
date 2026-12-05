//go:build !darwin && !windows && !linux

package service

import "errors"

func (s *FolderService) ClipboardFiles() ([]string, error) {
	return nil, nil
}

func (s *FolderService) writeClipboardFiles([]string) error {
	return errors.New("当前平台不支持复制文件到系统剪贴板")
}
