package service

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"

	_ "golang.org/x/image/bmp"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"
)

const (
	maxConcurrentThumbnailGenerations = 2
	maxThumbnailDimension             = 512
	maxThumbnailSourceSize            = 64 << 20
	maxThumbnailPixels                = 100_000_000
)

var thumbnailGenerationSlots = make(chan struct{}, maxConcurrentThumbnailGenerations)

var browserImageMediaTypes = map[string]string{
	".avif": "image/avif",
	".heic": "image/heic",
	".heif": "image/heif",
	".svg":  "image/svg+xml",
}

// GetImageThumbnail returns a data URL for an image inside a registered root.
func (s *FolderService) GetImageThumbnail(rootPath, path string, maxWidth, maxHeight int) (string, error) {
	if maxWidth <= 0 || maxWidth > maxThumbnailDimension || maxHeight <= 0 || maxHeight > maxThumbnailDimension {
		return "", fmt.Errorf("缩略图尺寸必须在 1 到 %d 像素之间", maxThumbnailDimension)
	}

	s.mu.Lock()
	_, _, resolvedRoot, resolvedPath, info, err := s.resolveEntry(rootPath, path)
	s.mu.Unlock()
	if err != nil {
		return "", err
	}
	if isSyncNestInternalPath(resolvedRoot, resolvedPath) {
		return "", errors.New("不能为 SyncNest 内部目录生成缩略图")
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("只能为普通图片文件生成缩略图")
	}
	if info.Size() > maxThumbnailSourceSize {
		return "", errors.New("图片过大，无法生成缩略图")
	}

	return withThumbnailGenerationSlot(func() (string, error) {
		file, err := os.Open(resolvedPath)
		if err != nil {
			return "", fmt.Errorf("打开图片: %w", err)
		}
		defer file.Close()
		contents, err := io.ReadAll(io.LimitReader(file, maxThumbnailSourceSize+1))
		if err != nil {
			return "", fmt.Errorf("读取图片: %w", err)
		}
		if len(contents) > maxThumbnailSourceSize {
			return "", errors.New("图片过大，无法生成缩略图")
		}
		thumbnail, err := resizeImage(contents, maxWidth, maxHeight)
		if err == nil {
			return imageDataURL("image/png", thumbnail), nil
		}

		mediaType, ok := browserImageMediaTypes[strings.ToLower(filepath.Ext(resolvedPath))]
		if !ok {
			return "", errors.New("不支持该图片格式的缩略图")
		}
		return imageDataURL(mediaType, contents), nil
	})
}

func withThumbnailGenerationSlot(generate func() (string, error)) (string, error) {
	thumbnailGenerationSlots <- struct{}{}
	defer func() { <-thumbnailGenerationSlots }()
	return generate()
}

func resizeImage(contents []byte, maxWidth, maxHeight int) ([]byte, error) {
	config, _, err := image.DecodeConfig(bytes.NewReader(contents))
	if err != nil {
		return nil, err
	}
	if !validThumbnailDimensions(config.Width, config.Height) {
		return nil, errors.New("图片尺寸无效或过大")
	}
	source, _, err := image.Decode(bytes.NewReader(contents))
	if err != nil {
		return nil, err
	}

	width, height := thumbnailDimensions(config.Width, config.Height, maxWidth, maxHeight)
	destination := image.NewNRGBA(image.Rect(0, 0, width, height))
	draw.CatmullRom.Scale(destination, destination.Bounds(), source, source.Bounds(), draw.Over, nil)

	var output bytes.Buffer
	if err := png.Encode(&output, destination); err != nil {
		return nil, fmt.Errorf("编码缩略图: %w", err)
	}
	return output.Bytes(), nil
}

func validThumbnailDimensions(width, height int) bool {
	return width > 0 && height > 0 && int64(width)*int64(height) <= maxThumbnailPixels
}

func thumbnailDimensions(width, height, maxWidth, maxHeight int) (int, int) {
	if width <= maxWidth && height <= maxHeight {
		return width, height
	}
	if int64(maxWidth)*int64(height) <= int64(maxHeight)*int64(width) {
		return maxWidth, max(1, height*maxWidth/width)
	}
	return max(1, width*maxHeight/height), maxHeight
}

func imageDataURL(mediaType string, contents []byte) string {
	var result strings.Builder
	result.Grow(len("data:;base64,") + len(mediaType) + base64.StdEncoding.EncodedLen(len(contents)))
	result.WriteString("data:")
	result.WriteString(mediaType)
	result.WriteString(";base64,")
	encoder := base64.NewEncoder(base64.StdEncoding, &result)
	_, _ = io.Copy(encoder, bytes.NewReader(contents))
	_ = encoder.Close()
	return result.String()
}
