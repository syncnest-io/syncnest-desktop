//go:build !darwin && !windows && !linux

package service

func (s *FolderService) ClipboardFiles() ([]string, error) {
	return nil, nil
}
