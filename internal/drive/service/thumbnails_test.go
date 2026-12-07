package service

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestGetImageThumbnailResizesImage(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	imagePath := filepath.Join(rootPath, "wide.png")
	if err := os.Mkdir(rootPath, 0o755); err != nil {
		t.Fatal(err)
	}
	source := image.NewNRGBA(image.Rect(0, 0, 400, 200))
	for y := 0; y < 200; y++ {
		for x := 0; x < 400; x++ {
			source.SetNRGBA(x, y, color.NRGBA{R: uint8(x % 255), G: uint8(y % 255), B: 120, A: 255})
		}
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, source); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(imagePath, encoded.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	service := newTestFolderService(t, tempDir)
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	dataURL, err := service.GetImageThumbnail(rootPath, imagePath, 160, 100)
	if err != nil {
		t.Fatalf("get thumbnail: %v", err)
	}
	const prefix = "data:image/png;base64,"
	if !strings.HasPrefix(dataURL, prefix) {
		t.Fatalf("thumbnail prefix = %q", dataURL[:min(len(dataURL), len(prefix))])
	}
	thumbnail, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(dataURL, prefix))
	if err != nil {
		t.Fatalf("decode thumbnail: %v", err)
	}
	config, err := png.DecodeConfig(bytes.NewReader(thumbnail))
	if err != nil {
		t.Fatalf("decode thumbnail config: %v", err)
	}
	if config.Width != 160 || config.Height != 80 {
		t.Fatalf("thumbnail dimensions = %dx%d, want 160x80", config.Width, config.Height)
	}
}

func TestGetImageThumbnailRejectsPathOutsideRegisteredRoot(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	outsidePath := filepath.Join(tempDir, "outside.png")
	if err := os.Mkdir(rootPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outsidePath, []byte("not an image"), 0o600); err != nil {
		t.Fatal(err)
	}

	service := newTestFolderService(t, tempDir)
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	if _, err := service.GetImageThumbnail(rootPath, outsidePath, 160, 100); err == nil || !strings.Contains(err.Error(), "之外") {
		t.Fatalf("outside-root error = %v", err)
	}
}

func TestGetImageThumbnailRejectsSymlink(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	outsidePath := filepath.Join(tempDir, "outside.png")
	linkPath := filepath.Join(rootPath, "linked.png")
	if err := os.Mkdir(rootPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outsidePath, []byte("not an image"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsidePath, linkPath); err != nil {
		t.Skipf("create symlink: %v", err)
	}

	service := newTestFolderService(t, tempDir)
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	if _, err := service.GetImageThumbnail(rootPath, linkPath, 160, 100); err == nil || !strings.Contains(err.Error(), "普通图片") {
		t.Fatalf("symlink error = %v", err)
	}
}

func TestGetImageThumbnailRejectsSyncNestInternalDirectory(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	internalPath := filepath.Join(rootPath, "Documents", syncNestInternalDirectoryName)
	imagePath := filepath.Join(internalPath, "preview.png")
	if err := os.MkdirAll(internalPath, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(imagePath, []byte("not an image"), 0o600); err != nil {
		t.Fatal(err)
	}

	service := newTestFolderService(t, tempDir)
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	if _, err := service.GetImageThumbnail(rootPath, imagePath, 160, 100); err == nil || !strings.Contains(err.Error(), "内部目录") {
		t.Fatalf("internal-directory error = %v", err)
	}
}

func TestGetImageThumbnailRejectsInvalidDimensions(t *testing.T) {
	service := newTestFolderService(t, t.TempDir())
	if _, err := service.GetImageThumbnail("unused", "unused", 0, 100); err == nil || !strings.Contains(err.Error(), "尺寸") {
		t.Fatalf("invalid-dimensions error = %v", err)
	}
}

func TestThumbnailDimensionsLimit(t *testing.T) {
	if !validThumbnailDimensions(10_000, 10_000) {
		t.Fatal("100 megapixel image should be accepted")
	}
	if validThumbnailDimensions(10_001, 10_000) {
		t.Fatal("image over 100 megapixels should be rejected")
	}
}

func TestThumbnailGenerationConcurrency(t *testing.T) {
	entered := make(chan struct{}, 3)
	release := make(chan struct{})
	done := make(chan struct{}, 3)
	var closeRelease sync.Once
	defer func() {
		closeRelease.Do(func() { close(release) })
		for range 3 {
			<-done
		}
	}()

	for range 3 {
		go func() {
			_, _ = withThumbnailGenerationSlot(func() (string, error) {
				entered <- struct{}{}
				<-release
				return "", nil
			})
			done <- struct{}{}
		}()
	}

	for range maxConcurrentThumbnailGenerations {
		select {
		case <-entered:
		case <-time.After(time.Second):
			t.Fatal("thumbnail generator did not enter available slot")
		}
	}
	select {
	case <-entered:
		t.Fatal("more than two thumbnail generators ran concurrently")
	case <-time.After(50 * time.Millisecond):
	}

	release <- struct{}{}
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("queued thumbnail generator did not start after a slot was released")
	}
	closeRelease.Do(func() { close(release) })
}
