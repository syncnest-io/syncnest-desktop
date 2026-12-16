package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	pathpkg "path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/syncnest-io/syncnest-desktop/internal/drive/model"
)

const (
	// autoSyncInterval is how often the backend polls the server change log.
	// The cursor keeps each cycle incremental, so the interval only bounds the
	// latency for changes made by other devices.
	autoSyncInterval    = 30 * time.Second
	autoSyncOpTimeout   = 30 * time.Minute
	autoSyncStatusEvent = "syncnest:auto-sync-status"
)

// Sync states published to the UI.
const (
	syncStateDisabled = "disabled"
	syncStateIdle     = "idle"
	syncStateScanning = "scanning"
	syncStateSyncing  = "syncing"
	syncStateError    = "error"
)

// SetAutoSyncEnabled turns the background synchronization loop on or off.
// Enabling it wakes the loop immediately instead of waiting for the next tick.
func (s *FolderService) SetAutoSyncEnabled(enabled bool) {
	s.autoSyncEnabled.Store(enabled)
	if enabled {
		s.publishSyncStatus(model.SyncStatus{State: syncStateScanning, Message: "正在同步"})
		s.requestSync()
		return
	}
	s.publishSyncStatus(model.SyncStatus{State: syncStateDisabled, Message: "已关闭"})
}

// GetSyncStatus returns the most recently published synchronization snapshot.
func (s *FolderService) GetSyncStatus() model.SyncStatus {
	s.autoSyncStatusMu.Lock()
	defer s.autoSyncStatusMu.Unlock()
	return s.autoSyncStatus
}

// SyncNow runs one synchronization cycle immediately.
func (s *FolderService) SyncNow() (model.SyncStatus, error) {
	return s.runAutoSyncCycle(false)
}

func (s *FolderService) publishSyncStatus(status model.SyncStatus) {
	s.autoSyncStatusMu.Lock()
	s.autoSyncStatus = status
	s.autoSyncStatusMu.Unlock()
	if s.app != nil {
		s.app.Event.Emit(autoSyncStatusEvent, status)
	}
}

// requestSync wakes the background loop without blocking. Repeated requests
// coalesce into a single pending wake-up.
func (s *FolderService) requestSync() {
	if s.autoSyncWake == nil {
		return
	}
	select {
	case s.autoSyncWake <- struct{}{}:
	default:
	}
}

func (s *FolderService) startAutoSync() {
	go s.autoSyncLoop()
}

func (s *FolderService) stopAutoSync() {
	s.autoSyncStopOnce.Do(func() {
		if s.autoSyncStop != nil {
			close(s.autoSyncStop)
		}
	})
}

func (s *FolderService) autoSyncLoop() {
	// Seed change cursors for folders mounted before incremental sync existed so
	// the first cycle does not replay the whole history. This runs off the
	// startup path, before the loop consumes any wake-up.
	s.initializeRemoteChangeCursors(context.Background())
	ticker := time.NewTicker(autoSyncInterval)
	defer ticker.Stop()
	for {
		select {
		case <-s.autoSyncStop:
			return
		case <-s.autoSyncWake:
		case <-ticker.C:
		}
		if !s.autoSyncEnabled.Load() {
			continue
		}
		if _, err := s.runAutoSyncCycle(true); err != nil {
			log.Printf("自动同步: %v", err)
		}
	}
}

// runAutoSyncCycle applies the remote change log, then drains local uploads,
// downloads, and deletions for every mounted folder. The returned status is
// also published to the frontend through the auto-sync status event.
//
// background reports whether the cycle was started by the auto-sync loop. A
// background cycle stops and re-publishes the disabled state when the user
// turns synchronization off mid-cycle, while a manual SyncNow always completes.
func (s *FolderService) runAutoSyncCycle(background bool) (model.SyncStatus, error) {
	s.autoSyncCycleMu.Lock()
	defer s.autoSyncCycleMu.Unlock()

	s.mu.Lock()
	remote := s.remote
	s.mu.Unlock()

	if remote == nil {
		status := model.SyncStatus{State: syncStateIdle, Message: "等待服务器"}
		s.publishSyncStatus(status)
		return status, nil
	}

	folders, err := s.folders.ListFoldersWithAvailability()
	if err != nil {
		return s.failAutoSync(err)
	}
	mounted := make([]Folder, 0, len(folders))
	for _, folder := range folders {
		if folder.IsMounted() && folder.RemoteFolderID != "" {
			mounted = append(mounted, folder)
		}
	}
	if len(mounted) == 0 {
		status := model.SyncStatus{State: syncStateIdle, Message: "等待关联文件夹"}
		s.publishSyncStatus(status)
		return status, nil
	}

	status := model.SyncStatus{State: syncStateScanning, Message: "正在同步", Total: len(mounted)}
	s.publishSyncStatus(status)

	failures := make([]string, 0, 1)
	conflicts := 0
	for _, folder := range mounted {
		changedBefore := status.Changed
		stats, applyErr := s.applyRemoteEntryChanges(folder.Path)
		status.Processed++
		if applyErr != nil {
			failures = append(failures, applyErr.Error())
		} else {
			status.Changed += stats.Changed
			conflicts += stats.Conflicts
			s.publishSyncStatus(status)
			if folder.Available {
				uploaded, downloaded, removed, localConflicts, localFailures := s.syncLocalChanges(folder)
				status.Changed += uploaded + downloaded + removed
				conflicts += localConflicts
				failures = append(failures, localFailures...)
				s.publishSyncStatus(status)
			}
		}
		// Let the UI refresh folder sizes and the open directory when the
		// backend applied remote changes or transferred files.
		if status.Changed != changedBefore && s.folderChanged != nil {
			s.folderChanged(folder.Path)
		}
	}

	if background && !s.autoSyncEnabled.Load() {
		status := model.SyncStatus{State: syncStateDisabled, Message: "已关闭"}
		s.publishSyncStatus(status)
		return status, nil
	}

	status.State = syncStateIdle
	switch {
	case len(failures) > 0 && allServerUnavailable(failures):
		// Logged out or offline: keep retrying quietly instead of showing a
		// hard failure for a condition the user expects to resolve itself.
		status.Message = "等待服务器"
	case len(failures) > 0:
		status.State = syncStateError
		status.Message = "同步失败"
		status.Error = failures[0]
	case conflicts > 0:
		status.Message = fmt.Sprintf("%d 项冲突", conflicts)
		status.Error = "冲突项目需要手动处理"
	case status.Changed > 0:
		status.Message = fmt.Sprintf("已同步 %d 项", status.Changed)
	default:
		status.Message = "已是最新"
	}
	status.Conflicts = conflicts
	s.publishSyncStatus(status)
	if status.State == syncStateError {
		return status, errors.New(status.Error)
	}
	return status, nil
}

// allServerUnavailable reports whether every failure is just a server that is
// unreachable or not authenticated, which the auto-sync loop retries later.
func allServerUnavailable(failures []string) bool {
	for _, failure := range failures {
		if !isServerUnavailableText(failure) {
			return false
		}
	}
	return len(failures) > 0
}

func isServerUnavailableText(text string) bool {
	switch text {
	case errNotAuthenticated.Error(), "无法连接 SyncNest Server", "SyncNest Server 访问令牌无效或已过期":
		return true
	}
	return false
}

func (s *FolderService) failAutoSync(err error) (model.SyncStatus, error) {
	status := model.SyncStatus{State: syncStateError, Message: "同步失败", Error: err.Error()}
	s.publishSyncStatus(status)
	return status, err
}

// syncLocalChanges pushes locally changed entries to the server, pulls entries
// the change log marked for download, and propagates local deletions.
func (s *FolderService) syncLocalChanges(folder Folder) (uploaded, downloaded, removed, conflicts int, failures []string) {
	// Local changes are recorded by the filesystem watcher as "pending". Resolve
	// them against the server one directory at a time so conflict detection stays
	// exact without ever scanning the whole tree.
	s.reconcilePendingDirectories(folder)

	entries, err := s.entries.ActiveSyncEntries(folder.ID)
	if err != nil {
		return 0, 0, 0, 0, []string{err.Error()}
	}
	sort.SliceStable(entries, func(i, j int) bool {
		return entries[i].RelativePath < entries[j].RelativePath
	})

	// Uploading or downloading a directory covers its whole subtree, so
	// descendants whose ancestor was already processed are skipped.
	coveredUpload := make([]string, 0, 4)
	coveredDownload := make([]string, 0, 4)
	isCovered := func(prefixes []string, relativePath string) bool {
		for _, prefix := range prefixes {
			if relativePath == prefix || strings.HasPrefix(relativePath, prefix+"/") {
				return true
			}
		}
		return false
	}

	for _, entry := range entries {
		// The hidden-file preference is enforced here, where transfers happen,
		// so disabling hidden sync also skips whole hidden subtrees instead of
		// uploading them through the single-file path.
		if !s.syncHiddenFiles.Load() && relativePathHasHiddenComponent(entry.RelativePath) {
			continue
		}
		if entry.SyncStatus == "conflict" {
			conflicts++
			continue
		}
		if entry.EntryType == "symlink" {
			continue
		}
		switch entry.SyncStatus {
		case "upload":
			if isCovered(coveredUpload, entry.RelativePath) {
				continue
			}
			target := filepath.Join(folder.Path, filepath.FromSlash(entry.RelativePath))
			if _, statErr := os.Lstat(target); statErr != nil {
				// A vanished local entry is handled by the watcher refresh,
				// which records the deletion instead of uploading it.
				continue
			}
			if err := s.withAutoSyncContext(func(ctx context.Context) error {
				_, uploadErr := s.uploadEntry(ctx, folder.Path, target)
				return uploadErr
			}); err != nil {
				failures = append(failures, err.Error())
				continue
			}
			coveredUpload = append(coveredUpload, entry.RelativePath)
			uploaded++
		case "download":
			if isCovered(coveredDownload, entry.RelativePath) {
				continue
			}
			target := filepath.Join(folder.Path, filepath.FromSlash(entry.RelativePath))
			if err := s.withAutoSyncContext(func(ctx context.Context) error {
				_, downloadErr := s.downloadEntry(ctx, folder.Path, target)
				return downloadErr
			}); err != nil {
				failures = append(failures, err.Error())
				continue
			}
			coveredDownload = append(coveredDownload, entry.RelativePath)
			downloaded++
		}
	}

	pending, err := s.entries.PendingDeletedEntries(folder.ID)
	if err != nil {
		failures = append(failures, err.Error())
		return uploaded, downloaded, removed, conflicts, failures
	}
	for _, entry := range pending {
		if entry.RemoteEntryID == "" || entry.RemoteRevision == 0 {
			continue
		}
		if err := s.entries.SetDeletedEntrySyncStatus(folder.ID, entry.RelativePath, "deleting"); err != nil {
			failures = append(failures, err.Error())
			continue
		}
		if err := s.withAutoSyncContext(func(ctx context.Context) error {
			return s.remote.DeleteEntry(ctx, folder.RemoteFolderID, entry.RemoteEntryID, entry.RemoteRevision)
		}); err != nil {
			_ = s.entries.SetDeletedEntrySyncStatus(folder.ID, entry.RelativePath, "deleted")
			failures = append(failures, err.Error())
			continue
		}
		if err := s.entries.AcknowledgeEntryDeletion(folder.ID, entry.RelativePath, entry.EntryType == "directory"); err != nil {
			failures = append(failures, err.Error())
			continue
		}
		removed++
	}
	return uploaded, downloaded, removed, conflicts, failures
}

// reconcilePendingDirectories refreshes the sync status of every directory
// that contains an unresolved local change. Only those directories are listed
// on the server; untouched directories are never visited.
func (s *FolderService) reconcilePendingDirectories(folder Folder) {
	entries, err := s.entries.ActiveSyncEntries(folder.ID)
	if err != nil {
		return
	}
	pendingDirectories := make(map[string]struct{})
	pendingTreeRoots := make(map[string]struct{})
	for _, entry := range entries {
		if entry.SyncStatus != "pending" {
			continue
		}
		pendingDirectories[entry.ParentPath] = struct{}{}
		if entry.EntryType == "directory" && entry.RemoteEntryID == "" {
			// Uploading a brand-new local tree covers every child, so the
			// per-directory reconcile of its descendants is redundant.
			pendingTreeRoots[entry.RelativePath] = struct{}{}
		}
	}
	if len(pendingDirectories) == 0 {
		return
	}
	directories := make([]string, 0, len(pendingDirectories))
	for directory := range pendingDirectories {
		directories = append(directories, directory)
	}
	sort.SliceStable(directories, func(i, j int) bool {
		depthI, depthJ := relativeDepth(directories[i]), relativeDepth(directories[j])
		if depthI != depthJ {
			return depthI < depthJ
		}
		return directories[i] < directories[j]
	})
	for _, directory := range directories {
		if hasPendingTreeAncestor(pendingTreeRoots, directory) {
			continue
		}
		s.reconcileLocalDirectory(folder, directory)
	}
}

func relativeDepth(relativePath string) int {
	if relativePath == "" {
		return 0
	}
	return strings.Count(relativePath, "/") + 1
}

func hasPendingTreeAncestor(roots map[string]struct{}, relativePath string) bool {
	for current := relativePath; current != ""; {
		if _, exists := roots[current]; exists {
			return true
		}
		current = pathpkg.Dir(current)
		if current == "." || current == "/" {
			return false
		}
	}
	return false
}

// reconcileLocalDirectory lists one directory locally and remotely and stores
// the resulting per-entry sync statuses.
func (s *FolderService) reconcileLocalDirectory(folder Folder, relativeDirectory string) {
	resolvedRoot, err := filepath.EvalSymlinks(folder.Path)
	if err != nil {
		return
	}
	directoryPath := resolvedRoot
	if relativeDirectory != "" {
		directoryPath = filepath.Join(resolvedRoot, filepath.FromSlash(relativeDirectory))
	}
	items, err := os.ReadDir(directoryPath)
	if err != nil {
		return
	}
	items = withoutSyncNestInternalEntries(items)

	entries := make([]DirectoryEntry, 0, len(items))
	for _, item := range items {
		info, err := item.Info()
		if err != nil {
			continue
		}
		size := info.Size()
		if item.IsDir() {
			relativePath, err := filepath.Rel(resolvedRoot, filepath.Join(directoryPath, item.Name()))
			if err != nil {
				continue
			}
			if directorySize, err := s.entries.DirectorySize(folder.ID, filepath.ToSlash(relativePath)); err == nil {
				size = directorySize
			}
		}
		entries = append(entries, DirectoryEntry{
			Name:        item.Name(),
			Path:        filepath.Join(directoryPath, item.Name()),
			IsDirectory: item.IsDir(),
			Local:       true,
			Size:        size,
			ModifiedAt:  info.ModTime().Format(time.RFC3339Nano),
		})
	}

	remoteEntries, err := s.remote.ListDirectory(context.Background(), folder.RemoteFolderID, relativeDirectory)
	if err != nil {
		// The remote directory may not exist yet (a new local tree) or the
		// server may be unreachable; the upload pass reports the real error.
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	_, _ = s.applySyncStatuses(folder.ID, folder.RemoteFolderID, resolvedRoot, directoryPath, entries, remoteEntries)
}

// relativePathHasHiddenComponent reports whether any segment of a sync-relative
// path is hidden, so a disabled hidden-file preference skips entire hidden
// directory subtrees, not just the top-level entry.
func relativePathHasHiddenComponent(relativePath string) bool {
	for _, segment := range strings.Split(relativePath, "/") {
		if isHiddenName(segment) {
			return true
		}
	}
	return false
}

func (s *FolderService) withAutoSyncContext(run func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(context.Background(), autoSyncOpTimeout)
	defer cancel()
	return run(ctx)
}

// initializeRemoteChangeCursors seeds the change cursor for folders that were
// mounted before the incremental sync existed. Without this step the first
// cycle would replay the whole change history.
func (s *FolderService) initializeRemoteChangeCursors(ctx context.Context) {
	s.mu.Lock()
	remote := s.remote
	s.mu.Unlock()
	if remote == nil {
		return
	}
	folders, err := s.folders.ListFolders()
	if err != nil {
		return
	}
	for _, folder := range folders {
		if !folder.IsMounted() || folder.RemoteFolderID == "" || folder.RemoteChangeCursor != 0 {
			continue
		}
		latest, err := remote.LatestEntryChangeCursor(ctx, folder.RemoteFolderID)
		if err != nil || latest == 0 {
			continue
		}
		_ = s.folders.SetRemoteChangeCursor(folder.ID, latest)
	}
}
