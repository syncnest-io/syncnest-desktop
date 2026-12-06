package service

import (
	"bytes"
	"context"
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
	maxThumbnailDimension  = 512
	maxThumbnailSourceSize = 64 << 20
	maxThumbnailPixels     = 100_000_000
)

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

	source, err := s.resolvePreviewSource(rootPath, path)
	if err != nil {
		return "", err
	}
	if !source.regular {
		return "", errors.New("只能为普通图片文件生成缩略图")
	}
	if source.size > maxThumbnailSourceSize {
		return "", errors.New("图片过大，无法生成缩略图")
	}

	var contents []byte
	if source.localPath != "" {
		file, err := os.Open(source.localPath)
		if err != nil {
			return "", fmt.Errorf("打开图片: %w", err)
		}
		defer file.Close()
		contents, err = io.ReadAll(io.LimitReader(file, maxThumbnailSourceSize+1))
		if err != nil {
			return "", fmt.Errorf("读取图片: %w", err)
		}
	} else {
		downloaded := limitedBuffer{remaining: maxThumbnailSourceSize}
		if _, err := source.remote.DownloadFile(context.Background(), source.remoteFolderID, source.relativePath, &downloaded); err != nil {
			return "", fmt.Errorf("读取服务器图片: %w", err)
		}
		contents = downloaded.buffer.Bytes()
	}
	if len(contents) > maxThumbnailSourceSize {
		return "", errors.New("图片过大，无法生成缩略图")
	}
	thumbnail, err := resizeImage(contents, maxWidth, maxHeight)
	if err == nil {
		return imageDataURL("image/png", thumbnail), nil
	}

	mediaType, ok := browserImageMediaTypes[strings.ToLower(filepath.Ext(source.name))]
	if !ok {
		return "", errors.New("不支持该图片格式的缩略图")
	}
	return imageDataURL(mediaType, contents), nil
}

type previewSource struct {
	name           string
	localPath      string
	remoteFolderID string
	relativePath   string
	size           int64
	regular        bool
	remote         folderRegistrar
}

type limitedBuffer struct {
	buffer    bytes.Buffer
	remaining int
}

func (b *limitedBuffer) Write(contents []byte) (int, error) {
	if len(contents) > b.remaining {
		return 0, errors.New("图片过大，无法生成缩略图")
	}
	written, err := b.buffer.Write(contents)
	b.remaining -= written
	return written, err
}

func (s *FolderService) resolvePreviewSource(rootPath, path string) (previewSource, error) {
	s.mu.Lock()
	registeredFolder, _, err := s.folders.FindFolder(filepath.Clean(rootPath))
	remote := s.remote
	s.mu.Unlock()
	if errors.Is(err, os.ErrNotExist) {
		return previewSource{}, errors.New("该文件夹尚未添加")
	}
	if err != nil {
		return previewSource{}, err
	}
	resolvedRoot, err := filepath.EvalSymlinks(registeredFolder.Path)
	if err != nil {
		return previewSource{}, fmt.Errorf("读取根文件夹: %w", err)
	}
	localPath, relativePath, err := resolveDownloadTarget(registeredFolder.Path, resolvedRoot, path)
	if err != nil {
		return previewSource{}, err
	}
	info, err := os.Lstat(localPath)
	if err == nil {
		return previewSource{
			name: info.Name(), localPath: localPath, size: info.Size(), regular: info.Mode().IsRegular(),
		}, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return previewSource{}, fmt.Errorf("读取预览文件: %w", err)
	}
	if remote == nil || registeredFolder.RemoteFolderID == "" {
		return previewSource{}, errors.New("服务器文件不可用")
	}
	return previewSource{
		name: filepath.Base(localPath), remoteFolderID: registeredFolder.RemoteFolderID,
		relativePath: relativePath, regular: true, remote: remote,
	}, nil
}

func resizeImage(contents []byte, maxWidth, maxHeight int) ([]byte, error) {
	config, _, err := image.DecodeConfig(bytes.NewReader(contents))
	if err != nil {
		return nil, err
	}
	if config.Width <= 0 || config.Height <= 0 || int64(config.Width)*int64(config.Height) > maxThumbnailPixels {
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
