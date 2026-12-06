package service

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/syncnest-io/syncnest-desktop/internal/drive"
)

func TestGetVideoPreviewURLResolvesRegisteredVideo(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	videoPath := filepath.Join(rootPath, "clip.mp4")
	if err := os.Mkdir(rootPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(videoPath, []byte("video fixture"), 0o600); err != nil {
		t.Fatal(err)
	}

	service := newTestFolderService(t, tempDir)
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	previewURL, err := service.GetVideoPreviewURL(rootPath, videoPath)
	if err != nil {
		t.Fatalf("get video preview URL: %v", err)
	}
	token := strings.TrimPrefix(previewURL, drive.VideoPreviewPathPrefix)
	if token == previewURL || len(token) != 32 {
		t.Fatalf("preview URL = %q", previewURL)
	}
	resolvedPath, ok := service.ResolveVideoPreview(token)
	expectedPath, err := filepath.EvalSymlinks(videoPath)
	if err != nil {
		t.Fatalf("resolve expected path: %v", err)
	}
	if !ok || resolvedPath != expectedPath {
		t.Fatalf("resolved preview = %q, %t", resolvedPath, ok)
	}
}

func TestGetVideoPreviewURLRejectsPathOutsideRegisteredRoot(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	outsidePath := filepath.Join(tempDir, "outside.mp4")
	if err := os.Mkdir(rootPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outsidePath, []byte("video fixture"), 0o600); err != nil {
		t.Fatal(err)
	}

	service := newTestFolderService(t, tempDir)
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	if _, err := service.GetVideoPreviewURL(rootPath, outsidePath); err == nil || !strings.Contains(err.Error(), "之外") {
		t.Fatalf("outside-root error = %v", err)
	}
}

func TestResolveVideoPreviewRejectsExpiredToken(t *testing.T) {
	service := newTestFolderService(t, t.TempDir())
	service.videoPreviews = map[string]videoPreview{
		"expired": {path: "unused", expiresAt: time.Now().Add(-time.Second)},
	}
	if path, ok := service.ResolveVideoPreview("expired"); ok || path != "" {
		t.Fatalf("resolved expired preview = %q, %t", path, ok)
	}
}
