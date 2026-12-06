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
	wantPath, resolveErr := filepath.EvalSymlinks(videoPath)
	if resolveErr != nil {
		t.Fatal(resolveErr)
	}
	if !ok || resolvedPath != wantPath {
		t.Fatalf("resolved preview = %q, %v", resolvedPath, ok)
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

func TestGetVideoPreviewURLRejectsSymlink(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	outsidePath := filepath.Join(tempDir, "outside.mp4")
	linkPath := filepath.Join(rootPath, "linked.mp4")
	if err := os.Mkdir(rootPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outsidePath, []byte("video fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsidePath, linkPath); err != nil {
		t.Skipf("create symlink: %v", err)
	}

	service := newTestFolderService(t, tempDir)
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	if _, err := service.GetVideoPreviewURL(rootPath, linkPath); err == nil || !strings.Contains(err.Error(), "普通视频") {
		t.Fatalf("symlink error = %v", err)
	}
}

func TestResolveVideoPreviewRejectsExpiredToken(t *testing.T) {
	service := newTestFolderService(t, t.TempDir())
	service.videoPreviews = map[string]videoPreview{
		"expired": {path: "unused", expiresAt: time.Now().Add(-time.Second)},
	}
	if _, ok := service.ResolveVideoPreview("expired"); ok {
		t.Fatal("expired preview token was served")
	}
}
