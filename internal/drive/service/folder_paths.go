package service

import (
	"errors"
	"fmt"
	"os"
	pathpkg "path"
	"path/filepath"
	"strings"
)

func normalizeRemoteEntryPath(raw string) (string, error) {
	cleaned := pathpkg.Clean(strings.TrimSpace(raw))
	if cleaned == "" || cleaned == "." || cleaned == ".." ||
		pathpkg.IsAbs(cleaned) || strings.HasPrefix(cleaned, "../") ||
		strings.ContainsRune(cleaned, '\\') || strings.ContainsRune(cleaned, 0) {
		return "", errors.New("SyncNest Server 返回了无效的条目路径")
	}
	return cleaned, nil
}

func resolveRemoteChangePath(resolvedRoot, relativePath string) (string, error) {
	localPath := filepath.Join(resolvedRoot, filepath.FromSlash(relativePath))
	if !pathWithinRoot(resolvedRoot, localPath) {
		return "", errors.New("SyncNest Server 返回了同步根目录之外的条目路径")
	}
	return localPath, nil
}

func resolveBrowsableDirectory(registeredRoot, resolvedRoot, requestedPath string) (string, bool, error) {
	resolvedPath, err := filepath.EvalSymlinks(requestedPath)
	if err == nil {
		return resolvedPath, true, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", false, fmt.Errorf("读取目录: %w", err)
	}

	absPath, err := filepath.Abs(requestedPath)
	if err != nil {
		return "", false, fmt.Errorf("解析目录路径: %w", err)
	}
	absPath = filepath.Clean(absPath)
	registeredAbs, err := filepath.Abs(registeredRoot)
	if err != nil {
		return "", false, fmt.Errorf("解析根目录路径: %w", err)
	}
	registeredAbs = filepath.Clean(registeredAbs)
	if pathWithinRoot(registeredAbs, absPath) {
		relativePath, relErr := filepath.Rel(registeredAbs, absPath)
		if relErr != nil {
			return "", false, fmt.Errorf("解析目录相对路径: %w", relErr)
		}
		absPath = filepath.Join(resolvedRoot, relativePath)
	}
	if !pathWithinRoot(resolvedRoot, absPath) {
		return "", false, errors.New("不能浏览已添加文件夹之外的路径")
	}

	ancestor := absPath
	for {
		resolvedAncestor, ancestorErr := filepath.EvalSymlinks(ancestor)
		if ancestorErr == nil {
			if !pathWithinRoot(resolvedRoot, resolvedAncestor) {
				return "", false, errors.New("不能浏览已添加文件夹之外的路径")
			}
			return absPath, false, nil
		}
		if !errors.Is(ancestorErr, os.ErrNotExist) {
			return "", false, fmt.Errorf("读取目录: %w", ancestorErr)
		}
		parent := filepath.Dir(ancestor)
		if parent == ancestor {
			return "", false, fmt.Errorf("读取目录: %w", err)
		}
		ancestor = parent
	}
}

func pathWithinRoot(root, path string) bool {
	relative, err := filepath.Rel(filepath.Clean(root), filepath.Clean(path))
	if err != nil {
		return false
	}
	return relative == "." || (relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)))
}
