package service

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	previewCacheDirectoryName        = "previews"
	previewCacheVersionDirectoryName = "v1"
	previewCacheMaxBytes             = int64(256 << 20)
	previewCacheMaxAge               = 30 * 24 * time.Hour
)

type localPreviewKind string

const (
	localPreviewImage localPreviewKind = "image"
	localPreviewVideo localPreviewKind = "video"
)

var previewImageExtensions = map[string]struct{}{
	".avif": {}, ".bmp": {}, ".gif": {}, ".heic": {}, ".heif": {}, ".jpeg": {},
	".jpg": {}, ".png": {}, ".svg": {}, ".tif": {}, ".tiff": {}, ".webp": {},
}

// GetPreviewThumbnail returns a persistent local thumbnail. Video cache misses
// return an empty string so the frontend can generate a frame with the browser.
func (s *FolderService) GetPreviewThumbnail(rootPath, path string, maxWidth, maxHeight int) (string, error) {
	return s.getPreviewThumbnail(rootPath, path, maxWidth, maxHeight, false)
}

func (s *FolderService) getPreviewThumbnail(rootPath, path string, maxWidth, maxHeight int, imageOnly bool) (string, error) {
	if err := validatePreviewDimensions(maxWidth, maxHeight); err != nil {
		return "", err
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
		if imageOnly {
			return "", errors.New("只能为普通图片文件生成缩略图")
		}
		return "", errors.New("只能为普通文件生成预览缩略图")
	}

	kind, ok := localPreviewKindForPath(resolvedPath)
	if imageOnly {
		kind, ok = localPreviewImage, true
	}
	if !ok {
		return "", errors.New("不支持该文件格式的预览")
	}
	cachePath := previewCacheFilePath(resolvedPath, info, kind, maxWidth, maxHeight)
	mediaType := previewCacheMediaType(kind)
	contents, found, err := s.readPreviewCache(cachePath, kind, maxWidth, maxHeight)
	if err != nil {
		return "", err
	}
	if found {
		return imageDataURL(mediaType, contents), nil
	}
	if kind == localPreviewVideo {
		return "", nil
	}
	if info.Size() > maxThumbnailSourceSize {
		return "", errors.New("图片过大，无法生成缩略图")
	}

	return withThumbnailGenerationSlot(func() (string, error) {
		generatedMediaType, generated, err := generateImageThumbnail(resolvedPath, maxWidth, maxHeight)
		if err != nil {
			return "", err
		}
		if generatedMediaType == mediaType {
			// A read-only registered folder may still be previewable even when its
			// derived cache cannot be persisted.
			_ = s.writePreviewCache(cachePath, generated)
		}
		return imageDataURL(generatedMediaType, generated), nil
	})
}

// SavePreviewThumbnail persists a browser-generated preview for a local file.
// maxWidth and maxHeight identify the requested cache variant, not necessarily
// the contained image's exact dimensions.
func (s *FolderService) SavePreviewThumbnail(rootPath, path, dataURL string, maxWidth, maxHeight int) error {
	if err := validatePreviewDimensions(maxWidth, maxHeight); err != nil {
		return err
	}

	s.mu.Lock()
	_, _, resolvedRoot, resolvedPath, info, err := s.resolveEntry(rootPath, path)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	if isSyncNestInternalPath(resolvedRoot, resolvedPath) {
		return errors.New("不能缓存 SyncNest 内部目录的预览")
	}
	if !info.Mode().IsRegular() {
		return errors.New("只能缓存普通文件的预览")
	}
	kind, ok := localPreviewKindForPath(resolvedPath)
	if !ok {
		return errors.New("不支持该文件格式的预览")
	}

	mediaType, contents, err := decodeThumbnailDataURL(dataURL)
	if err != nil {
		return err
	}
	if mediaType != previewCacheMediaType(kind) {
		if kind == localPreviewVideo {
			return errors.New("视频预览缩略图必须是 JPEG")
		}
		return errors.New("图片预览缩略图必须是 PNG")
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(contents))
	if err != nil || config.Width <= 0 || config.Height <= 0 || config.Width > maxWidth || config.Height > maxHeight {
		return errors.New("预览缩略图尺寸无效")
	}

	cachePath := previewCacheFilePath(resolvedPath, info, kind, maxWidth, maxHeight)
	return s.writePreviewCache(cachePath, contents)
}

func validatePreviewDimensions(maxWidth, maxHeight int) error {
	if maxWidth <= 0 || maxWidth > maxThumbnailDimension || maxHeight <= 0 || maxHeight > maxThumbnailDimension {
		return fmt.Errorf("缩略图尺寸必须在 1 到 %d 像素之间", maxThumbnailDimension)
	}
	return nil
}

func localPreviewKindForPath(path string) (localPreviewKind, bool) {
	extension := strings.ToLower(filepath.Ext(path))
	if _, ok := previewImageExtensions[extension]; ok {
		return localPreviewImage, true
	}
	if _, ok := videoPreviewExtensions[extension]; ok {
		return localPreviewVideo, true
	}
	return "", false
}

func previewCacheMediaType(kind localPreviewKind) string {
	if kind == localPreviewVideo {
		return "image/jpeg"
	}
	return "image/png"
}

func previewCacheFilePath(sourcePath string, info os.FileInfo, kind localPreviewKind, maxWidth, maxHeight int) string {
	key := fmt.Sprintf(
		"%s\x00%s\x00%d\x00%d\x00%s\x00%dx%d",
		previewCacheVersionDirectoryName,
		filepath.Base(sourcePath),
		info.Size(),
		info.ModTime().UnixNano(),
		kind,
		maxWidth,
		maxHeight,
	)
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(key)))
	extension := ".png"
	if kind == localPreviewVideo {
		extension = ".jpg"
	}
	return filepath.Join(
		filepath.Dir(sourcePath),
		syncNestInternalDirectoryName,
		previewCacheDirectoryName,
		previewCacheVersionDirectoryName,
		digest+extension,
	)
}

func (s *FolderService) readPreviewCache(path string, kind localPreviewKind, maxWidth, maxHeight int) ([]byte, bool, error) {
	s.previewCacheMu.Lock()
	defer s.previewCacheMu.Unlock()

	if err := validatePreviewCacheParents(filepath.Dir(path)); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, err
	}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("检查预览缓存: %w", err)
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return nil, false, errors.New("预览缓存必须是普通文件")
	}
	if info.Size() <= 0 || info.Size() > maxBlobVariantBytes {
		_ = os.Remove(path)
		return nil, false, nil
	}
	contents, err := os.ReadFile(path)
	if err != nil {
		return nil, false, fmt.Errorf("读取预览缓存: %w", err)
	}
	config, format, decodeErr := image.DecodeConfig(bytes.NewReader(contents))
	expectedFormat := "png"
	if kind == localPreviewVideo {
		expectedFormat = "jpeg"
	}
	if decodeErr != nil || format != expectedFormat || config.Width <= 0 || config.Height <= 0 ||
		config.Width > maxWidth || config.Height > maxHeight {
		_ = os.Remove(path)
		return nil, false, nil
	}
	now := time.Now()
	_ = os.Chtimes(path, now, now)
	return contents, true, nil
}

func (s *FolderService) writePreviewCache(path string, contents []byte) error {
	if len(contents) == 0 || len(contents) > maxBlobVariantBytes {
		return errors.New("预览缩略图大小无效")
	}

	s.previewCacheMu.Lock()
	defer s.previewCacheMu.Unlock()

	directory, err := ensurePreviewCacheDirectory(filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(path)))))
	if err != nil {
		return err
	}
	versionDirectory := filepath.Join(directory, previewCacheDirectoryName, previewCacheVersionDirectoryName)
	if filepath.Clean(filepath.Dir(path)) != filepath.Clean(versionDirectory) {
		return errors.New("预览缓存路径无效")
	}
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
			return errors.New("预览缓存必须是普通文件")
		}
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("检查预览缓存: %w", err)
	}

	temporary, err := os.CreateTemp(versionDirectory, ".preview-*")
	if err != nil {
		return fmt.Errorf("创建预览缓存临时文件: %w", err)
	}
	temporaryPath := temporary.Name()
	committed := false
	defer func() {
		_ = temporary.Close()
		if !committed {
			_ = os.Remove(temporaryPath)
		}
	}()
	if err := temporary.Chmod(0o600); err != nil {
		return fmt.Errorf("设置预览缓存权限: %w", err)
	}
	if _, err := temporary.Write(contents); err != nil {
		return fmt.Errorf("写入预览缓存: %w", err)
	}
	if err := temporary.Sync(); err != nil {
		return fmt.Errorf("同步预览缓存: %w", err)
	}
	if err := temporary.Close(); err != nil {
		return fmt.Errorf("关闭预览缓存: %w", err)
	}
	if err := os.Rename(temporaryPath, path); err != nil {
		return fmt.Errorf("保存预览缓存: %w", err)
	}
	committed = true
	prunePreviewCache(versionDirectory, path, time.Now())
	return nil
}

func ensurePreviewCacheDirectory(parentPath string) (string, error) {
	internalDirectory, err := ensureSyncNestInternalDirectory(parentPath)
	if err != nil {
		return "", err
	}
	previewsDirectory, err := ensureOrdinaryDirectory(internalDirectory, previewCacheDirectoryName)
	if err != nil {
		return "", err
	}
	if _, err := ensureOrdinaryDirectory(previewsDirectory, previewCacheVersionDirectoryName); err != nil {
		return "", err
	}
	return internalDirectory, nil
}

func ensureOrdinaryDirectory(parentPath, name string) (string, error) {
	path := filepath.Join(parentPath, name)
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.Mkdir(path, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
			return "", fmt.Errorf("创建预览缓存目录: %w", err)
		}
		info, err = os.Lstat(path)
	}
	if err != nil {
		return "", fmt.Errorf("检查预览缓存目录: %w", err)
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("预览缓存目录必须是普通文件夹")
	}
	return path, nil
}

func validatePreviewCacheParents(versionDirectory string) error {
	previewsDirectory := filepath.Dir(versionDirectory)
	internalDirectory := filepath.Dir(previewsDirectory)
	for _, path := range []string{internalDirectory, previewsDirectory, versionDirectory} {
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return errors.New("预览缓存目录必须是普通文件夹")
		}
	}
	if filepath.Base(internalDirectory) != syncNestInternalDirectoryName ||
		filepath.Base(previewsDirectory) != previewCacheDirectoryName ||
		filepath.Base(versionDirectory) != previewCacheVersionDirectoryName {
		return errors.New("预览缓存路径无效")
	}
	return nil
}

func prunePreviewCache(directory, keepPath string, now time.Time) {
	items, err := os.ReadDir(directory)
	if err != nil {
		return
	}
	type cacheItem struct {
		path       string
		size       int64
		modifiedAt time.Time
	}
	cacheItems := make([]cacheItem, 0, len(items))
	var totalSize int64
	for _, item := range items {
		path := filepath.Join(directory, item.Name())
		info, err := item.Info()
		if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if path != keepPath && now.Sub(info.ModTime()) > previewCacheMaxAge {
			_ = os.Remove(path)
			continue
		}
		cacheItems = append(cacheItems, cacheItem{path: path, size: info.Size(), modifiedAt: info.ModTime()})
		totalSize += info.Size()
	}
	sort.Slice(cacheItems, func(i, j int) bool {
		return cacheItems[i].modifiedAt.Before(cacheItems[j].modifiedAt)
	})
	for _, item := range cacheItems {
		if totalSize <= previewCacheMaxBytes {
			break
		}
		if item.path == keepPath {
			continue
		}
		if err := os.Remove(item.path); err == nil {
			totalSize -= item.size
		}
	}
}
