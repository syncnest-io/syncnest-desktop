package service

import (
	"fmt"
	"os"
	"path/filepath"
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

	if event.Has(fsnotify.Create) {
		if info, err := os.Stat(event.Name); err == nil && info.IsDir() {
			_ = w.addDirectoryTree(event.Name)
		}
	}
	for _, root := range w.roots {
		if pathWithinRoot(root.Path, event.Name) {
			w.scheduleRescan(root)
		}
	}
}

func (w *folderWatcher) scheduleRescan(root watchedRoot) {
	w.generation[root.folderID]++
	generation := w.generation[root.folderID]
	if timer := w.timers[root.folderID]; timer != nil {
		timer.Stop()
	}
	w.timers[root.folderID] = time.AfterFunc(indexDebounceDelay, func() {
		w.rescan(root, generation)
	})
}

func (w *folderWatcher) rescan(root watchedRoot, generation uint64) {
	w.mu.Lock()
	if w.closed || w.generation[root.folderID] != generation {
		w.mu.Unlock()
		return
	}
	delete(w.timers, root.folderID)
	w.mu.Unlock()

	w.service.mu.Lock()
	if w.isClosed() {
		w.service.mu.Unlock()
		return
	}
	info, statErr := os.Stat(root.Path)
	if statErr == nil && info.IsDir() {
		_ = w.service.replaceFolderIndex(root.folderID, root.Path)
	} else {
		_ = w.service.markFolderEntriesDeleted(root.folderID)
	}
	w.service.mu.Unlock()

	if w.service.folderChanged != nil {
		w.service.folderChanged(root.registeredPath)
	}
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
