package service

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	gridBlobVariantName = "grid-v1"
	maxBlobVariantBytes = 1 << 20
	maxBlobVariantEdge  = 512
)

var errRemoteBlobVariantNotFound = errors.New("服务器缩略图不存在")

func (s *FolderService) UploadThumbnail(rootPath, path, dataURL string, width, height int) error {
	mediaType, contents, err := decodeThumbnailDataURL(dataURL)
	if err != nil {
		return err
	}
	if width <= 0 || width > maxBlobVariantEdge || height <= 0 || height > maxBlobVariantEdge {
		return errors.New("缩略图尺寸无效")
	}

	s.mu.Lock()
	registeredFolder, folderID, resolvedRoot, resolvedPath, info, err := s.resolveEntry(rootPath, path)
	remote := s.remote
	if err == nil && !info.Mode().IsRegular() {
		err = errors.New("只能上传普通文件的缩略图")
	}
	if err == nil && isSyncNestInternalPath(resolvedRoot, resolvedPath) {
		err = errors.New("不能上传 SyncNest 内部目录的缩略图")
	}
	var baseline entrySyncBaseline
	if err == nil {
		var relativePath string
		relativePath, err = filepath.Rel(resolvedRoot, resolvedPath)
		if err == nil {
			var found bool
			baseline, found, err = s.entries.EntrySyncBaseline(folderID, filepath.ToSlash(relativePath))
			if err == nil && (!found || baseline.RemoteEntryID == "" || baseline.RemoteRevision == 0) {
				err = errors.New("文件尚未上传完成")
			}
		}
	}
	s.mu.Unlock()
	if err != nil {
		return err
	}
	if remote == nil || registeredFolder.RemoteFolderID == "" {
		return errors.New("未配置 SyncNest Server")
	}
	return remote.PutBlobVariant(context.Background(), baseline.RemoteEntryID, baseline.RemoteRevision, blobVariant{
		FolderID: registeredFolder.RemoteFolderID,
		Name:     gridBlobVariantName, Content: contents, MediaType: mediaType,
		Width: uint32(width), Height: uint32(height),
	})
}

func (s *FolderService) UploadThumbnailIfMissing(rootPath, path, dataURL string, width, height int) error {
	if _, err := s.GetRemoteThumbnail(rootPath, path); err == nil {
		return nil
	} else if !errors.Is(err, errRemoteBlobVariantNotFound) {
		return err
	}
	return s.UploadThumbnail(rootPath, path, dataURL, width, height)
}

func (s *FolderService) GetRemoteThumbnail(rootPath, path string) (string, error) {
	s.mu.Lock()
	registeredFolder, _, err := s.folders.FindFolder(filepath.Clean(rootPath))
	remote := s.remote
	if err != nil {
		s.mu.Unlock()
		if errors.Is(err, os.ErrNotExist) {
			return "", errors.New("该文件夹尚未添加")
		}
		return "", err
	}
	resolvedRoot, err := filepath.EvalSymlinks(registeredFolder.Path)
	if err != nil {
		s.mu.Unlock()
		return "", fmt.Errorf("读取根文件夹: %w", err)
	}
	_, relativePath, err := resolveDownloadTarget(registeredFolder.Path, resolvedRoot, path)
	s.mu.Unlock()
	if err != nil {
		return "", err
	}
	if remote == nil || registeredFolder.RemoteFolderID == "" {
		return "", errors.New("未配置 SyncNest Server")
	}
	variant, err := remote.GetBlobVariant(context.Background(), registeredFolder.RemoteFolderID, relativePath, gridBlobVariantName)
	if err != nil {
		return "", err
	}
	return imageDataURL(variant.MediaType, variant.Content), nil
}

func decodeThumbnailDataURL(dataURL string) (string, []byte, error) {
	header, encoded, ok := strings.Cut(dataURL, ",")
	if !ok || !strings.HasPrefix(header, "data:") || !strings.HasSuffix(header, ";base64") {
		return "", nil, errors.New("缩略图数据无效")
	}
	mediaType := strings.TrimSuffix(strings.TrimPrefix(header, "data:"), ";base64")
	if mediaType != "image/jpeg" && mediaType != "image/png" {
		return "", nil, errors.New("缩略图格式必须是 JPEG 或 PNG")
	}
	if base64.StdEncoding.DecodedLen(len(encoded)) > maxBlobVariantBytes {
		return "", nil, errors.New("缩略图过大")
	}
	contents, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(contents) == 0 || len(contents) > maxBlobVariantBytes {
		return "", nil, errors.New("缩略图数据无效")
	}
	return mediaType, contents, nil
}
