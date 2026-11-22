package services

import (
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
	app     *application.App
	store   *folderStore
	watcher *folderWatcher
	mu      sync.Mutex
}

const dataDirectoryEnv = "SYNCNEST_DATA_DIR"

func NewFolderService(app *application.App) (*FolderService, error) {
	dataDir, err := appDataDirectory()
	if err != nil {
		return nil, err
	}

	return newFolderService(
		app,
		filepath.Join(dataDir, "syncnest.db"),
		filepath.Join(dataDir, "folders.json"),
	)
}

func appDataDirectory() (string, error) {
	if override := strings.TrimSpace(os.Getenv(dataDirectoryEnv)); override != "" {
		absolutePath, err := filepath.Abs(override)
		if err != nil {
			return "", fmt.Errorf("解析数据目录: %w", err)
		}
		return filepath.Clean(absolutePath), nil
	}

	configDir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("读取用户配置目录: %w", err)
	}
	return filepath.Join(configDir, "SyncNest"), nil
}

func newFolderService(app *application.App, databasePath, legacyConfigPath string) (*FolderService, error) {
	store, err := openFolderStore(databasePath)
	if err != nil {
		return nil, err
	}
	if err := store.migrateFoldersJSON(legacyConfigPath); err != nil {
		store.db.Close()
		return nil, err
	}
	service := &FolderService{app: app, store: store}
	if app != nil {
		watcher, err := newFolderWatcher(service)
		if err != nil {
			store.db.Close()
			return nil, err
		}
		service.watcher = watcher
		app.OnShutdown(service.close)
	}
	return service, nil
}

func (s *FolderService) close() {
	if s.watcher != nil {
		s.watcher.close()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.store.db.Close()
}

// ListFolders returns folders in the order they were added, newest first.
func (s *FolderService) ListFolders() ([]Folder, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.store.listFolders()
}

// RemoveFolder removes a registered folder and its index without deleting files from disk.
func (s *FolderService) RemoveFolder(path string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	absolutePath, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("解析文件夹路径: %w", err)
	}
	_, folderID, err := s.store.findFolder(filepath.Clean(absolutePath))
	if errors.Is(err, os.ErrNotExist) {
		return errors.New("该文件夹尚未添加")
	}
	if err != nil {
		return err
	}
	if err := s.store.deleteFolder(folderID); err != nil {
		return err
	}
	if s.watcher != nil {
		s.watcher.removeRoot(folderID)
	}
	return nil
}

// ListDirectory returns the direct children of path. Both rootPath and path
// must remain inside a folder that the user previously registered.
func (s *FolderService) ListDirectory(rootPath, path string) (*DirectoryListing, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	rootPath = filepath.Clean(rootPath)
	registeredFolder, folderID, err := s.store.findFolder(rootPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil, errors.New("该文件夹尚未添加")
	}
	if err != nil {
		return nil, err
	}
	registeredRoot := registeredFolder.Path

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
	if err := s.store.refreshDirectory(folderID, resolvedRoot, resolvedPath, items); err != nil {
		return nil, err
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
	resolvedPath, err := filepath.EvalSymlinks(absPath)
	if err != nil {
		return nil, fmt.Errorf("解析文件夹路径: %w", err)
	}

	if folder, folderID, err := s.store.findFolder(absPath); err == nil {
		if err := s.store.replaceFolderIndex(folderID, resolvedPath); err != nil {
			return nil, err
		}
		if s.watcher != nil {
			_ = s.watcher.addRoot(folderID, resolvedPath)
		}
		return &folder, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}

	folder := Folder{
		Name:    filepath.Base(absPath),
		Path:    absPath,
		AddedAt: time.Now().Format(time.RFC3339),
	}
	folderID, err := s.store.upsertFolder(folder)
	if err != nil {
		return nil, err
	}
	if err := s.store.replaceFolderIndex(folderID, resolvedPath); err != nil {
		if rollbackErr := s.store.deleteFolder(folderID); rollbackErr != nil {
			return nil, fmt.Errorf("%v; %w", err, rollbackErr)
		}
		return nil, err
	}
	if s.watcher != nil {
		_ = s.watcher.addRoot(folderID, resolvedPath)
	}
	return &folder, nil
}

func pathWithinRoot(root, path string) bool {
	relative, err := filepath.Rel(filepath.Clean(root), filepath.Clean(path))
	if err != nil {
		return false
	}
	return relative == "." || (relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)))
}
