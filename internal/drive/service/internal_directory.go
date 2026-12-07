package service

import (
	"errors"
	"fmt"
	"os"
	pathpkg "path"
	"path/filepath"
	"strings"
)

const syncNestInternalDirectoryName = ".syncnest"

func isSyncNestInternalName(name string) bool {
	return name == syncNestInternalDirectoryName
}

func isSyncNestInternalRelativePath(relativePath string) bool {
	cleaned := pathpkg.Clean(filepath.ToSlash(relativePath))
	for _, name := range strings.Split(cleaned, "/") {
		if isSyncNestInternalName(name) {
			return true
		}
	}
	return false
}

func isSyncNestInternalPath(rootPath, targetPath string) bool {
	relativePath, err := filepath.Rel(rootPath, targetPath)
	return err == nil && isSyncNestInternalRelativePath(relativePath)
}

func withoutSyncNestInternalEntries(items []os.DirEntry) []os.DirEntry {
	visible := make([]os.DirEntry, 0, len(items))
	for _, item := range items {
		if !isSyncNestInternalName(item.Name()) {
			visible = append(visible, item)
		}
	}
	return visible
}

func ensureSyncNestInternalDirectory(rootPath string) (string, error) {
	internalPath := filepath.Join(rootPath, syncNestInternalDirectoryName)
	info, err := os.Lstat(internalPath)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.Mkdir(internalPath, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
			return "", fmt.Errorf("创建 SyncNest 内部目录: %w", err)
		}
		info, err = os.Lstat(internalPath)
	}
	if err != nil {
		return "", fmt.Errorf("检查 SyncNest 内部目录: %w", err)
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", errors.New(".syncnest 必须是普通文件夹")
	}
	return internalPath, nil
}
