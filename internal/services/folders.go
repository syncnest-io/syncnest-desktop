package services

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// Folder is a local folder registered with SyncNest.
type Folder struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	AddedAt string `json:"addedAt"`
}

// DirectoryEntry describes one direct child of a registered folder.
type DirectoryEntry struct {
	Name        string `json:"name"`
	Path        string `json:"path"`
	IsDirectory bool   `json:"isDirectory"`
	Size        int64  `json:"size"`
	ModifiedAt  string `json:"modifiedAt"`
}

// DirectoryListing is the result of browsing one local directory.
type DirectoryListing struct {
	Path    string           `json:"path"`
	Entries []DirectoryEntry `json:"entries"`
}

type FolderService struct {
	app        *application.App
	configPath string
	mu         sync.Mutex
}

func NewFolderService(app *application.App) *FolderService {
	configDir, err := os.UserConfigDir()
	if err != nil {
		configDir = "."
	}

	return &FolderService{
		app:        app,
		configPath: filepath.Join(configDir, "SyncNest", "folders.json"),
	}
}

// ListFolders returns folders in the order they were added, newest first.
func (s *FolderService) ListFolders() ([]Folder, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.readFolders()
}

// ListDirectory returns the direct children of path. Both rootPath and path
// must remain inside a folder that the user previously registered.
func (s *FolderService) ListDirectory(rootPath, path string) (*DirectoryListing, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	folders, err := s.readFolders()
	if err != nil {
		return nil, err
	}

	registeredRoot := ""
	for _, folder := range folders {
		if samePath(folder.Path, rootPath) {
			registeredRoot = folder.Path
			break
		}
	}
	if registeredRoot == "" {
		return nil, errors.New("该文件夹尚未添加")
	}

	resolvedRoot, err := filepath.EvalSymlinks(registeredRoot)
	if err != nil {
		return nil, fmt.Errorf("读取根文件夹: %w", err)
	}
	requestedPath := path
	if requestedPath == "" {
		requestedPath = registeredRoot
	}
	resolvedPath, err := filepath.EvalSymlinks(requestedPath)
	if err != nil {
		return nil, fmt.Errorf("读取目录: %w", err)
	}
	if !pathWithinRoot(resolvedRoot, resolvedPath) {
		return nil, errors.New("不能浏览已添加文件夹之外的路径")
	}

	items, err := os.ReadDir(resolvedPath)
	if err != nil {
		return nil, fmt.Errorf("读取目录内容: %w", err)
	}
	entries := make([]DirectoryEntry, 0, len(items))
	for _, item := range items {
		info, err := item.Info()
		if err != nil {
			continue
		}
		entries = append(entries, DirectoryEntry{
			Name:        item.Name(),
			Path:        filepath.Join(resolvedPath, item.Name()),
			IsDirectory: item.IsDir(),
			Size:        info.Size(),
			ModifiedAt:  info.ModTime().Format(time.RFC3339),
		})
	}
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].IsDirectory != entries[j].IsDirectory {
			return entries[i].IsDirectory
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})

	return &DirectoryListing{Path: resolvedPath, Entries: entries}, nil
}

// AddFolder opens the native folder picker and persists a new selection.
// A nil result means the user cancelled the picker.
func (s *FolderService) AddFolder() (*Folder, error) {
	path, err := s.app.Dialog.OpenFile().
		SetTitle("添加同步文件夹").
		SetMessage("选择一个要添加到 SyncNest 的本地文件夹").
		SetButtonText("添加").
		CanChooseFiles(false).
		CanChooseDirectories(true).
		CanCreateDirectories(true).
		PromptForSingleSelection()
	if err != nil {
		return nil, fmt.Errorf("选择文件夹: %w", err)
	}
	if path == "" {
		return nil, nil
	}

	return s.addFolder(path)
}

func (s *FolderService) addFolder(path string) (*Folder, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	absPath, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("解析文件夹路径: %w", err)
	}
	info, err := os.Stat(absPath)
	if err != nil {
		return nil, fmt.Errorf("读取文件夹: %w", err)
	}
	if !info.IsDir() {
		return nil, errors.New("所选路径不是文件夹")
	}

	folders, err := s.readFolders()
	if err != nil {
		return nil, err
	}
	for i := range folders {
		if samePath(folders[i].Path, absPath) {
			return &folders[i], nil
		}
	}

	folder := Folder{
		Name:    filepath.Base(absPath),
		Path:    absPath,
		AddedAt: time.Now().Format(time.RFC3339),
	}
	folders = append([]Folder{folder}, folders...)
	if err := s.writeFolders(folders); err != nil {
		return nil, err
	}

	return &folder, nil
}

func (s *FolderService) readFolders() ([]Folder, error) {
	data, err := os.ReadFile(s.configPath)
	if errors.Is(err, os.ErrNotExist) {
		return []Folder{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("读取文件夹列表: %w", err)
	}

	var folders []Folder
	if err := json.Unmarshal(data, &folders); err != nil {
		return nil, fmt.Errorf("解析文件夹列表: %w", err)
	}
	sort.SliceStable(folders, func(i, j int) bool {
		return folders[i].AddedAt > folders[j].AddedAt
	})
	return folders, nil
}

func (s *FolderService) writeFolders(folders []Folder) error {
	if err := os.MkdirAll(filepath.Dir(s.configPath), 0o755); err != nil {
		return fmt.Errorf("创建配置目录: %w", err)
	}
	data, err := json.MarshalIndent(folders, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化文件夹列表: %w", err)
	}
	if err := os.WriteFile(s.configPath, data, 0o600); err != nil {
		return fmt.Errorf("保存文件夹列表: %w", err)
	}
	return nil
}

func samePath(a, b string) bool {
	return filepath.Clean(a) == filepath.Clean(b)
}

func pathWithinRoot(root, path string) bool {
	relative, err := filepath.Rel(filepath.Clean(root), filepath.Clean(path))
	if err != nil {
		return false
	}
	return relative == "." || (relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)))
}
