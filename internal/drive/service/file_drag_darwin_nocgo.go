//go:build darwin && !cgo

package service

import "errors"

func (s *FolderService) startFileDrag([]string) error {
	return errors.New("当前 macOS 构建不支持系统文件拖拽")
}
