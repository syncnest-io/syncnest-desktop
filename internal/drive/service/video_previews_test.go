package service

import (
	"net/http"
	"net/http/httptest"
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
	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, previewURL, nil)
	if !service.ServeVideoPreview(token, response, request) {
		t.Fatal("preview token was not served")
	}
	if response.Code != http.StatusOK || response.Body.String() != "video fixture" {
		t.Fatalf("preview response = %d %q", response.Code, response.Body.String())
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

func TestServeVideoPreviewProxiesRemoteOnlyVideoRange(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	videoPath := filepath.Join(rootPath, "remote.mp4")
	if err := os.Mkdir(rootPath, 0o755); err != nil {
		t.Fatal(err)
	}
	service := newTestFolderService(t, tempDir)
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	if _, err := testStoreDB(t, service).Exec(`UPDATE folders SET remote_folder_id = 'remote-root' WHERE path = ?`, rootPath); err != nil {
		t.Fatal(err)
	}
	remote := &recordingFolderRegistrar{
		directoryEntriesByPath: map[string][]remoteDirectoryEntry{
			"": {{ID: "remote-video", Name: "remote.mp4", Size: 10, Revision: 1}},
		},
		downloadContents: map[string][]byte{"remote.mp4": []byte("0123456789")},
	}
	service.remote = remote

	previewURL, err := service.GetVideoPreviewURL(rootPath, videoPath)
	if err != nil {
		t.Fatalf("get remote video preview URL: %v", err)
	}
	request := httptest.NewRequest(http.MethodGet, previewURL, nil)
	request.Header.Set("Range", "bytes=2-5")
	response := httptest.NewRecorder()
	token := strings.TrimPrefix(previewURL, drive.VideoPreviewPathPrefix)
	if !service.ServeVideoPreview(token, response, request) {
		t.Fatal("remote preview token was not served")
	}
	if response.Code != http.StatusPartialContent || response.Body.String() != "2345" {
		t.Fatalf("preview response = %d %q", response.Code, response.Body.String())
	}
	if response.Header().Get("Content-Range") != "bytes 2-5/10" {
		t.Fatalf("content range = %q", response.Header().Get("Content-Range"))
	}
	if _, err := os.Stat(videoPath); !os.IsNotExist(err) {
		t.Fatalf("remote video preview created a local file: %v", err)
	}
}

func TestServeVideoPreviewRejectsExpiredToken(t *testing.T) {
	service := newTestFolderService(t, t.TempDir())
	service.videoPreviews = map[string]videoPreview{
		"expired": {path: "unused", expiresAt: time.Now().Add(-time.Second)},
	}
	if ok := service.ServeVideoPreview("expired", httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil)); ok {
		t.Fatal("expired preview token was served")
	}
}
