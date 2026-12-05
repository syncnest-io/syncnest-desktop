//go:build !darwin

package service

import "errors"

func (s *FolderService) startFileDrag([]string) error {
	return errors.New("当前平台不支持系统文件拖拽")
}
