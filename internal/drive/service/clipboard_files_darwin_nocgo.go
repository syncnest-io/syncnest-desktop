//go:build darwin && !cgo

package service

func (s *FolderService) ClipboardFiles() ([]string, error) {
	return nil, nil
}
