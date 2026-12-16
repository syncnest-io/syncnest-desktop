package service

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
)

const indexDebounceDelay = 250 * time.Millisecond

type watchedRoot struct {
	folderID       int64
	registeredPath string
	Path           string
}

type folderWatcher struct {
	service    *FolderService
	watcher    *fsnotify.Watcher
	mu         sync.Mutex
	roots      map[int64]watchedRoot
	timers     map[int64]*time.Timer
	generation map[int64]uint64
	pending    map[int64]map[string]struct{}
	closed     bool
	done       chan struct{}
	wait       sync.WaitGroup
}

func newFolderWatcher(service *FolderService) (*folderWatcher, error) {
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, fmt.Errorf("启动文件监听: %w", err)
	}

	result := &folderWatcher{
		service:    service,
		watcher:    watcher,
		roots:      make(map[int64]watchedRoot),
		timers:     make(map[int64]*time.Timer),
		generation: make(map[int64]uint64),
		pending:    make(map[int64]map[string]struct{}),
		done:       make(chan struct{}),
	}
	folders, err := service.folders.ListFolders()
	if err != nil {
		watcher.Close()
		return nil, err
	}
	for _, folder := range folders {
		if !folder.IsMounted() {
			continue
		}
		_, folderID, err := service.folders.FindFolder(folder.Path)
		if err != nil {
			continue
		}
		resolvedPath, err := filepath.EvalSymlinks(folder.Path)
		if err != nil {
			continue
		}
		_ = result.addRoot(folderID, folder.Path, resolvedPath)
	}

	result.wait.Add(1)
	go result.run()
	return result, nil
}

func (w *folderWatcher) addRoot(folderID int64, registeredPath, rootPath string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return nil
	}
	if err := w.addDirectoryTree(rootPath); err != nil {
		return fmt.Errorf("监听文件夹: %w", err)
	}
	w.roots[folderID] = watchedRoot{
		folderID:       folderID,
		registeredPath: registeredPath,
		Path:           rootPath,
	}
	return nil
}

func (w *folderWatcher) addDirectoryTree(rootPath string) error {
	return filepath.WalkDir(rootPath, func(path string, item os.DirEntry, walkErr error) error {
		if walkErr != nil {
			if path == rootPath {
				return walkErr
			}
			if item != nil && item.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if path != rootPath && isSyncNestInternalPath(rootPath, path) {
			if item.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if item.IsDir() {
			if err := w.watcher.Add(path); err != nil && path == rootPath {
				return err
			}
		}
		return nil
	})
}

func (w *folderWatcher) removeRoot(folderID int64) {
	w.mu.Lock()
	defer w.mu.Unlock()

	root, exists := w.roots[folderID]
	if !exists {
		return
	}
	delete(w.roots, folderID)
	delete(w.pending, folderID)
	w.generation[folderID]++
	if timer := w.timers[folderID]; timer != nil {
		timer.Stop()
		delete(w.timers, folderID)
	}

	for _, watchedPath := range w.watcher.WatchList() {
		if !pathWithinRoot(root.Path, watchedPath) || watchedByAnyRoot(w.roots, watchedPath) {
			continue
		}
		_ = w.watcher.Remove(watchedPath)
	}
}

func watchedByAnyRoot(roots map[int64]watchedRoot, path string) bool {
	for _, root := range roots {
		if pathWithinRoot(root.Path, path) {
			return true
		}
	}
	return false
}

func (w *folderWatcher) run() {
	defer w.wait.Done()
	for {
		select {
		case event, ok := <-w.watcher.Events:
			if !ok {
				return
			}
			w.handleEvent(event)
		case _, ok := <-w.watcher.Errors:
			if !ok {
				return
			}
		case <-w.done:
			return
		}
	}
}

func (w *folderWatcher) handleEvent(event fsnotify.Event) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return
	}
	for _, root := range w.roots {
		if pathWithinRoot(root.Path, event.Name) && isSyncNestInternalPath(root.Path, event.Name) {
			return
		}
	}

	createdDirectory := false
	if event.Has(fsnotify.Create) {
		if info, err := os.Stat(event.Name); err == nil && info.IsDir() {
			createdDirectory = true
			_ = w.addDirectoryTree(event.Name)
		}
	}

	for _, root := range w.roots {
		if !pathWithinRoot(root.Path, event.Name) {
			continue
		}
		parents := []string{filepath.Dir(event.Name)}
		if createdDirectory {
			// Files created together with their parent directory may not emit
			// individual events, so index the whole new subtree right away.
			parents = append(parents, directoryTreePaths(event.Name)...)
		}
		w.scheduleRefresh(root, parents...)
	}
}

// scheduleRefresh debounces index refreshes per root and only records the
// directories that actually changed, so a large tree is never rescanned.
func (w *folderWatcher) scheduleRefresh(root watchedRoot, directories ...string) {
	w.generation[root.folderID]++
	generation := w.generation[root.folderID]
	pending := w.pending[root.folderID]
	if pending == nil {
		pending = make(map[string]struct{}, len(directories))
		w.pending[root.folderID] = pending
	}
	for _, directory := range directories {
		if directory == "" {
			continue
		}
		pending[directory] = struct{}{}
	}
	if timer := w.timers[root.folderID]; timer != nil {
		timer.Stop()
	}
	w.timers[root.folderID] = time.AfterFunc(indexDebounceDelay, func() {
		w.refresh(root, generation)
	})
}

func (w *folderWatcher) refresh(root watchedRoot, generation uint64) {
	w.mu.Lock()
	if w.closed || w.generation[root.folderID] != generation {
		w.mu.Unlock()
		return
	}
	delete(w.timers, root.folderID)
	directories := make([]string, 0, len(w.pending[root.folderID]))
	for directory := range w.pending[root.folderID] {
		directories = append(directories, directory)
	}
	delete(w.pending, root.folderID)
	w.mu.Unlock()

	// A missing root means the volume is unavailable. Never mark indexed
	// entries as deleted in that case; only a live directory listing can
	// prove an entry is gone.
	rootInfo, err := os.Stat(root.Path)
	if err != nil || !rootInfo.IsDir() {
		return
	}

	sort.Strings(directories)
	for _, directory := range directories {
		info, err := os.Stat(directory)
		if err != nil || !info.IsDir() {
			// Removed directories are handled by refreshing their parent,
			// which marks the whole subtree as deleted.
			continue
		}
		items, err := os.ReadDir(directory)
		if err != nil {
			continue
		}
		visible := make([]os.DirEntry, 0, len(items))
		for _, item := range items {
			if isSyncNestInternalName(item.Name()) {
				continue
			}
			visible = append(visible, item)
		}
		w.service.mu.Lock()
		err = w.service.refreshDirectory(root.folderID, root.Path, directory, visible)
		w.service.mu.Unlock()
		if err != nil {
			continue
		}
	}

	if w.service.folderChanged != nil {
		w.service.folderChanged(root.registeredPath)
	}
	w.service.requestSync()
}

// directoryTreePaths lists every directory below path, skipping SyncNest's
// internal state directory.
func directoryTreePaths(rootPath string) []string {
	directories := []string{rootPath}
	_ = filepath.WalkDir(rootPath, func(path string, item os.DirEntry, walkErr error) error {
		if walkErr != nil {
			if path == rootPath {
				return walkErr
			}
			return nil
		}
		if !item.IsDir() || path == rootPath {
			return nil
		}
		if isSyncNestInternalPath(rootPath, path) {
			return filepath.SkipDir
		}
		directories = append(directories, path)
		return nil
	})
	return directories
}

func (w *folderWatcher) isClosed() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.closed
}

func (w *folderWatcher) close() {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return
	}
	w.closed = true
	close(w.done)
	for _, timer := range w.timers {
		timer.Stop()
	}
	w.timers = nil
	w.mu.Unlock()
	w.watcher.Close()
	w.wait.Wait()
}
