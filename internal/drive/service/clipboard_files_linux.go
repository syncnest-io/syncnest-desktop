//go:build linux

package service

import (
	"errors"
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

func (s *FolderService) writeClipboardFiles(paths []string) error {
	if s.app == nil {
		return errors.New("无法访问系统剪贴板")
	}
	fileURLs := make([]string, 0, len(paths))
	for _, path := range paths {
		fileURLs = append(fileURLs, (&url.URL{Scheme: "file", Path: path}).String())
	}
	if !s.app.Clipboard.SetText(strings.Join(fileURLs, "\r\n")) {
		return errors.New("无法将文件写入系统剪贴板")
	}
	return nil
}
