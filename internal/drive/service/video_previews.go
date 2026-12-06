package service

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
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
	path           string
	remoteFolderID string
	relativePath   string
	remote         folderRegistrar
	expiresAt      time.Time
}

// GetVideoPreviewURL creates a short-lived opaque URL for a video in a registered root.
func (s *FolderService) GetVideoPreviewURL(rootPath, path string) (string, error) {
	source, err := s.resolvePreviewSource(rootPath, path)
	if err != nil {
		return "", err
	}
	if !source.regular {
		return "", errors.New("只能预览普通视频文件")
	}
	if _, ok := videoPreviewExtensions[strings.ToLower(filepath.Ext(source.name))]; !ok {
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
	s.videoPreviews[token] = videoPreview{
		path: source.localPath, remoteFolderID: source.remoteFolderID,
		relativePath: source.relativePath, remote: source.remote,
		expiresAt: now.Add(videoPreviewLifetime),
	}
	s.previewMu.Unlock()

	return drive.VideoPreviewPathPrefix + token, nil
}

// ServeVideoPreview serves a local video or proxies a remote video through an opaque URL.
func (s *FolderService) ServeVideoPreview(token string, response http.ResponseWriter, request *http.Request) bool {
	s.previewMu.Lock()
	preview, ok := s.videoPreviews[token]
	if ok && !preview.expiresAt.After(time.Now()) {
		delete(s.videoPreviews, token)
		ok = false
	}
	s.previewMu.Unlock()
	if !ok {
		return false
	}
	if preview.path != "" {
		info, err := os.Lstat(preview.path)
		if err != nil || !info.Mode().IsRegular() {
			return false
		}
		response.Header().Set("Cache-Control", "private, max-age=300")
		http.ServeFile(response, request, preview.path)
		return true
	}
	if preview.remote == nil || preview.remoteFolderID == "" || preview.relativePath == "" {
		return false
	}
	content, err := preview.remote.OpenFile(request.Context(), preview.remoteFolderID, preview.relativePath, request.Header.Get("Range"))
	if err != nil {
		http.Error(response, "无法读取服务器视频", http.StatusBadGateway)
		return true
	}
	defer content.Body.Close()
	copyPreviewHeader(response.Header(), "Content-Type", content.ContentType)
	copyPreviewHeader(response.Header(), "Content-Range", content.ContentRange)
	copyPreviewHeader(response.Header(), "Accept-Ranges", content.AcceptRanges)
	copyPreviewHeader(response.Header(), "ETag", content.ETag)
	copyPreviewHeader(response.Header(), "Last-Modified", content.LastModified)
	if content.ContentLength >= 0 {
		response.Header().Set("Content-Length", fmt.Sprintf("%d", content.ContentLength))
	}
	response.Header().Set("Cache-Control", "private, max-age=300")
	response.WriteHeader(content.StatusCode)
	_, _ = io.Copy(response, content.Body)
	return true
}

func copyPreviewHeader(header http.Header, name, value string) {
	if value != "" {
		header.Set(name, value)
	}
}
