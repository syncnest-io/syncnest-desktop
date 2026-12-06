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
	"testing"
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

func TestGetImageThumbnailRejectsInvalidDimensions(t *testing.T) {
	service := newTestFolderService(t, t.TempDir())
	if _, err := service.GetImageThumbnail("unused", "unused", 0, 100); err == nil || !strings.Contains(err.Error(), "尺寸") {
		t.Fatalf("invalid-dimensions error = %v", err)
	}
}
