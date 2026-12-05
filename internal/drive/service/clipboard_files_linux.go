//go:build linux

package service

import (
	"net/url"
	"os"
	"strings"
)

func (s *FolderService) ClipboardFiles() ([]string, error) {
	if s.app == nil {
		return nil, nil
	}
	value, ok := s.app.Clipboard.Text()
	if !ok {
		return nil, nil
	}
	paths := make([]string, 0)
	for _, line := range strings.Split(value, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "file://") {
			continue
		}
		fileURL, err := url.Parse(line)
		if err != nil || fileURL.Path == "" {
			continue
		}
		if _, err := os.Lstat(fileURL.Path); err == nil {
			paths = append(paths, fileURL.Path)
		}
	}
	return paths, nil
}
