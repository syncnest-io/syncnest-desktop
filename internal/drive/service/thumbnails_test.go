package service

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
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
	cacheItems, err := os.ReadDir(filepath.Join(rootPath, syncNestInternalDirectoryName, previewCacheDirectoryName, previewCacheVersionDirectoryName))
	if err != nil {
		t.Fatalf("read preview cache: %v", err)
	}
	if len(cacheItems) != 1 || filepath.Ext(cacheItems[0].Name()) != ".png" {
		t.Fatalf("preview cache items = %#v", cacheItems)
	}
}

func TestGetImageThumbnailStoresCacheBesideNestedSource(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	directoryPath := filepath.Join(rootPath, "Documents")
	imagePath := filepath.Join(directoryPath, "small.png")
	if err := os.MkdirAll(directoryPath, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestPNG(t, imagePath, 20, 10)

	service := newTestFolderService(t, tempDir)
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	if _, err := service.GetPreviewThumbnail(rootPath, imagePath, 176, 128); err != nil {
		t.Fatalf("get preview thumbnail: %v", err)
	}
	cacheDirectory := filepath.Join(directoryPath, syncNestInternalDirectoryName, previewCacheDirectoryName, previewCacheVersionDirectoryName)
	items, err := os.ReadDir(cacheDirectory)
	if err != nil {
		t.Fatalf("read nested preview cache: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("nested preview cache contains %d items, want 1", len(items))
	}
	if _, err := os.Stat(filepath.Join(rootPath, syncNestInternalDirectoryName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("root preview cache unexpectedly exists: %v", err)
	}
}

func TestPreviewThumbnailCacheInvalidatesWhenSourceChanges(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	imagePath := filepath.Join(rootPath, "image.png")
	if err := os.Mkdir(rootPath, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestPNG(t, imagePath, 20, 10)

	service := newTestFolderService(t, tempDir)
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	if _, err := service.GetPreviewThumbnail(rootPath, imagePath, 176, 128); err != nil {
		t.Fatalf("get first preview thumbnail: %v", err)
	}
	writeTestPNG(t, imagePath, 30, 10)
	modifiedAt := time.Now().Add(time.Second)
	if err := os.Chtimes(imagePath, modifiedAt, modifiedAt); err != nil {
		t.Fatal(err)
	}
	if _, err := service.GetPreviewThumbnail(rootPath, imagePath, 176, 128); err != nil {
		t.Fatalf("get changed preview thumbnail: %v", err)
	}
	items, err := os.ReadDir(filepath.Join(rootPath, syncNestInternalDirectoryName, previewCacheDirectoryName, previewCacheVersionDirectoryName))
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 {
		t.Fatalf("preview cache contains %d items, want 2 versions", len(items))
	}
}

func TestSaveAndGetVideoPreviewThumbnail(t *testing.T) {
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
	if dataURL, err := service.GetPreviewThumbnail(rootPath, videoPath, 176, 128); err != nil || dataURL != "" {
		t.Fatalf("uncached video preview = %q, %v", dataURL, err)
	}
	dataURL := testJPEGDataURL(t, 160, 90)
	if err := service.SavePreviewThumbnail(rootPath, videoPath, dataURL, 176, 128); err != nil {
		t.Fatalf("save video preview: %v", err)
	}
	result, err := service.GetPreviewThumbnail(rootPath, videoPath, 176, 128)
	if err != nil {
		t.Fatalf("get cached video preview: %v", err)
	}
	if result != dataURL {
		t.Fatal("cached video preview differs from saved data")
	}
}

func TestPreviewThumbnailRejectsSymlinkedCacheDirectory(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	imagePath := filepath.Join(rootPath, "image.png")
	internalPath := filepath.Join(rootPath, syncNestInternalDirectoryName)
	if err := os.MkdirAll(internalPath, 0o700); err != nil {
		t.Fatal(err)
	}
	writeTestPNG(t, imagePath, 20, 10)
	if err := os.Symlink(t.TempDir(), filepath.Join(internalPath, previewCacheDirectoryName)); err != nil {
		t.Skipf("create symlink: %v", err)
	}

	service := newTestFolderService(t, tempDir)
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	if _, err := service.GetPreviewThumbnail(rootPath, imagePath, 176, 128); err == nil || !strings.Contains(err.Error(), "普通文件夹") {
		t.Fatalf("symlinked cache error = %v", err)
	}
}

func TestPreviewCachePruningDoesNotTouchDownloadStaging(t *testing.T) {
	parentPath := t.TempDir()
	versionPath := filepath.Join(parentPath, syncNestInternalDirectoryName, previewCacheDirectoryName, previewCacheVersionDirectoryName)
	downloadPath := filepath.Join(parentPath, syncNestInternalDirectoryName, "download-stale")
	if err := os.MkdirAll(versionPath, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(downloadPath, 0o700); err != nil {
		t.Fatal(err)
	}
	oldCachePath := filepath.Join(versionPath, "old.png")
	stagedPath := filepath.Join(downloadPath, "partial.bin")
	if err := os.WriteFile(oldCachePath, []byte("old cache"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stagedPath, []byte("partial download"), 0o600); err != nil {
		t.Fatal(err)
	}
	oldTime := time.Now().Add(-previewCacheMaxAge - time.Hour)
	if err := os.Chtimes(oldCachePath, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}

	prunePreviewCache(versionPath, "", time.Now())
	if _, err := os.Stat(oldCachePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("old preview cache still exists: %v", err)
	}
	if contents, err := os.ReadFile(stagedPath); err != nil || string(contents) != "partial download" {
		t.Fatalf("download staging changed: %q, %v", contents, err)
	}
}

func writeTestPNG(t *testing.T, path string, width, height int) {
	t.Helper()
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, image.NewNRGBA(image.Rect(0, 0, width, height))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, encoded.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

func testJPEGDataURL(t *testing.T, width, height int) string {
	t.Helper()
	var encoded bytes.Buffer
	if err := jpeg.Encode(&encoded, image.NewNRGBA(image.Rect(0, 0, width, height)), nil); err != nil {
		t.Fatal(err)
	}
	return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(encoded.Bytes())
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
