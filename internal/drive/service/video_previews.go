package service

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/syncnest-io/syncnest-desktop/internal/drive"
)

const videoPreviewLifetime = 15 * time.Minute

var videoPreviewExtensions = map[string]struct{}{
	".avi":  {},
	".m4v":  {},
	".mkv":  {},
	".mov":  {},
	".mp4":  {},
	".mpeg": {},
	".mpg":  {},
	".webm": {},
	".wmv":  {},
}

type videoPreview struct {
	path      string
	expiresAt time.Time
}

// GetVideoPreviewURL creates a short-lived opaque URL for a video in a registered root.
func (s *FolderService) GetVideoPreviewURL(rootPath, path string) (string, error) {
	s.mu.Lock()
	_, _, resolvedRoot, resolvedPath, info, err := s.resolveEntry(rootPath, path)
	s.mu.Unlock()
	if err != nil {
		return "", err
	}
	if isSyncNestInternalPath(resolvedRoot, resolvedPath) {
		return "", errors.New("不能预览 SyncNest 内部目录中的视频")
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("只能预览普通视频文件")
	}
	if _, ok := videoPreviewExtensions[strings.ToLower(filepath.Ext(resolvedPath))]; !ok {
		return "", errors.New("不支持该视频格式的预览")
	}

	tokenBytes := make([]byte, 16)
	if _, err := rand.Read(tokenBytes); err != nil {
		return "", fmt.Errorf("创建视频预览令牌: %w", err)
	}
	token := hex.EncodeToString(tokenBytes)
	now := time.Now()

	s.previewMu.Lock()
	if s.videoPreviews == nil {
		s.videoPreviews = make(map[string]videoPreview)
	}
	for existingToken, preview := range s.videoPreviews {
		if !preview.expiresAt.After(now) {
			delete(s.videoPreviews, existingToken)
		}
	}
	s.videoPreviews[token] = videoPreview{path: resolvedPath, expiresAt: now.Add(videoPreviewLifetime)}
	s.previewMu.Unlock()

	return drive.VideoPreviewPathPrefix + token, nil
}

// ResolveVideoPreview resolves a previously validated opaque preview token.
func (s *FolderService) ResolveVideoPreview(token string) (string, bool) {
	s.previewMu.Lock()
	preview, ok := s.videoPreviews[token]
	if ok && !preview.expiresAt.After(time.Now()) {
		delete(s.videoPreviews, token)
		ok = false
	}
	s.previewMu.Unlock()
	if !ok {
		return "", false
	}
	info, err := os.Lstat(preview.path)
	if err != nil || !info.Mode().IsRegular() {
		return "", false
	}
	return preview.path, true
}
