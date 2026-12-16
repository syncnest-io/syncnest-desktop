package service

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	pathpkg "path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/samber/do/v2"
	"github.com/syncnest-io/syncnest-desktop/internal/config"
	"github.com/syncnest-io/syncnest-desktop/internal/drive"
	drivedao "github.com/syncnest-io/syncnest-desktop/internal/drive/dao"
	"github.com/syncnest-io/syncnest-desktop/internal/drive/model"
	"github.com/wailsapp/wails/v3/pkg/application"
)

type Folder = model.Folder
type DirectoryEntry = model.DirectoryEntry
type DirectoryListing = model.DirectoryListing
type FileDetails = model.FileDetails
type MoveEntryResult = model.MoveEntryResult
type UploadResult = model.UploadResult
type DownloadResult = model.DownloadResult
type TransferRecord = model.TransferRecord
type remoteFolder = model.RemoteFolder
type remoteDirectoryEntry = model.RemoteDirectoryEntry
type remoteEntryChange = model.RemoteEntryChange
type remoteEntryChangesPage = model.RemoteEntryChangesPage
type entrySyncBaseline = model.EntrySyncBaseline
type syncedUploadEntry = model.SyncedUploadEntry
type blobVariant = model.BlobVariant

type folderRegistrar interface {
	AddFolder(ctx context.Context, name string, modifiedAt time.Time) (remoteFolder, error)
	ListFolders(ctx context.Context) ([]remoteFolder, error)
	RenameFolder(ctx context.Context, folderID, name string, expectedRevision uint64) (remoteFolder, error)
	DeleteFolder(ctx context.Context, folderID string, expectedRevision uint64) error
	DeleteEntry(ctx context.Context, folderID, entryID string, expectedRevision uint64) error
	ListEntryChanges(ctx context.Context, folderID string, afterSequence uint64) (remoteEntryChangesPage, error)
	LatestEntryChangeCursor(ctx context.Context, folderID string) (uint64, error)
	MoveEntry(ctx context.Context, folderID, entryID string, expectedRevision uint64, parentID, name string) (remoteDirectoryEntry, error)
	ListDirectory(ctx context.Context, folderID, relativePath string) ([]remoteDirectoryEntry, error)
	UploadEntry(ctx context.Context, folderID, relativeParentPath, path string, includeHidden bool, baselines map[string]entrySyncBaseline, progress transferProgress, limiter *bandwidthLimiter) (*UploadResult, error)
	DownloadFile(ctx context.Context, folderID, relativePath string, destination io.Writer, offset int64, progress transferProgress, limiter *bandwidthLimiter) (remoteDirectoryEntry, error)
	PutBlobVariant(ctx context.Context, entryID string, entryRevision uint64, variant blobVariant) error
	GetBlobVariant(ctx context.Context, folderID, relativePath, variant string) (blobVariant, error)
}

type entryTransfer struct {
	source string
	target string
}

type downloadNode struct {
	RelativePath string
	Remote       remoteDirectoryEntry
	children     []*downloadNode
}

type FolderService struct {
	app               *application.App
	folders           *folderStore
	entries           *fileEntryStore
	transfers         *transferStore
	watcher           *folderWatcher
	remote            folderRegistrar
	openFileManager   func(string, bool) error
	folderChanged     func(string)
	mu                sync.Mutex
	remoteChangeMu    sync.Mutex
	previewMu         sync.Mutex
	previewCacheMu    sync.Mutex
	videoPreviews     map[string]videoPreview
	uploadBandwidth   *bandwidthLimiter
	downloadBandwidth *bandwidthLimiter
	syncHiddenFiles   atomic.Bool
	transferTasksMu   sync.Mutex
	transferTasks     map[string]context.CancelFunc

	autoSyncEnabled  atomic.Bool
	autoSyncWake     chan struct{}
	autoSyncStop     chan struct{}
	autoSyncStopOnce sync.Once
	autoSyncCycleMu  sync.Mutex
	autoSyncStatusMu sync.Mutex
	autoSyncStatus   model.SyncStatus
}

var _ drive.Service = (*FolderService)(nil)

const folderContentsChangedEvent = "syncnest:folder-contents-changed"
const transferProgressEvent = "syncnest:transfer-progress"

func New(i do.Injector) (*FolderService, error) {
	app, err := do.Invoke[*application.App](i)
	if err != nil {
		return nil, err
	}
	folders, err := do.Invoke[drive.FolderDAO](i)
	if err != nil {
		return nil, err
	}
	entries, err := do.Invoke[drive.FileEntryDAO](i)
	if err != nil {
		return nil, err
	}
	transfers, err := do.Invoke[drive.TransferRecordDAO](i)
	if err != nil {
		return nil, err
	}
	metadata, err := do.Invoke[drive.AppMetadataDAO](i)
	if err != nil {
		return nil, err
	}
	storeConfig, err := do.Invoke[config.StoreConfig](i)
	if err != nil {
		return nil, err
	}
	credentials, err := do.Invoke[drive.Credentials](i)
	if err != nil {
		return nil, err
	}
	service, err := newFolderServiceWithDAOs(app, folders, entries, transfers)
	if err != nil {
		return nil, err
	}
	if err := service.migrateFoldersJSON(storeConfig.LegacyConfigPath, metadata); err != nil {
		service.close()
		return nil, err
	}
	if err := service.start(); err != nil {
		service.close()
		return nil, err
	}
	service.remote = newAuthenticatedServerFolderRegistrar(credentials)
	service.startAutoSync()
	return service, nil
}

func Init(i do.Injector) {
	drivedao.Init(i)
	do.Provide(i, New)
	do.Provide(i, func(i do.Injector) (drive.Service, error) {
		return do.Invoke[*FolderService](i)
	})
}

func newFolderService(app *application.App, databasePath, legacyConfigPath string) (*FolderService, error) {
	folders, entries, metadata, transfers, err := drivedao.Open(databasePath)
	if err != nil {
		return nil, err
	}
	service, err := newFolderServiceWithDAOs(app, folders, entries, transfers)
	if err != nil {
		return nil, err
	}
	if err := service.migrateFoldersJSON(legacyConfigPath, metadata); err != nil {
		service.close()
		return nil, err
	}
	if err := service.start(); err != nil {
		service.close()
		return nil, err
	}
	return service, nil
}

func newFolderServiceWithDAOs(app *application.App, folders drive.FolderDAO, entries drive.FileEntryDAO, transfers drive.TransferRecordDAO) (*FolderService, error) {
	return &FolderService{
		app: app, folders: newFolderStore(folders), entries: newFileEntryStore(entries),
		transfers:       newTransferStore(transfers),
		uploadBandwidth: &bandwidthLimiter{}, downloadBandwidth: &bandwidthLimiter{},
		transferTasks:  make(map[string]context.CancelFunc),
		autoSyncWake:   make(chan struct{}, 1),
		autoSyncStop:   make(chan struct{}),
		autoSyncStatus: model.SyncStatus{State: syncStateDisabled, Message: "已关闭"},
	}, nil
}

func (s *FolderService) SetTransferLimits(uploadBytesPerSecond, downloadBytesPerSecond int64) {
	s.uploadBandwidth.setLimit(uploadBytesPerSecond)
	s.downloadBandwidth.setLimit(downloadBytesPerSecond)
}

func newTransferRecord(direction, rootPath, path string) model.TransferRecord {
	name := filepath.Base(filepath.Clean(path))
	if name == "." || name == string(filepath.Separator) {
		name = filepath.Base(filepath.Clean(rootPath))
	}
	return model.TransferRecord{
		Direction: direction,
		RootPath:  rootPath,
		Path:      path,
		Name:      name,
		StartedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}
}

func applyTransferRecordEntry(record *model.TransferRecord, rootPath, path string, info os.FileInfo) {
	relativePath, err := filepath.Rel(rootPath, path)
	if err == nil {
		record.RelativePath = filepath.ToSlash(relativePath)
	}
	if info != nil {
		record.Path = path
		record.Name = info.Name()
		record.IsDirectory = info.IsDir()
		record.Size = info.Size()
	}
}

func (s *FolderService) finishTransferRecord(record *model.TransferRecord, result any, returnErr *error) {
	record.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
	if returnErr != nil && *returnErr != nil {
		if errors.Is(*returnErr, context.Canceled) {
			return
		}
		record.State = "error"
		record.Detail = (*returnErr).Error()
	} else {
		record.State = "success"
		switch value := result.(type) {
		case **UploadResult:
			if *value != nil {
				record.Size = (*value).Bytes
				record.Transferred = (*value).Bytes
				record.FileCount = (*value).Files
				record.FolderCount = (*value).Folders
				record.ExistingCount = (*value).Existing
			}
		case **DownloadResult:
			if *value != nil {
				record.Size = (*value).Bytes
				record.Transferred = (*value).Bytes
				record.FileCount = (*value).Files
				record.FolderCount = (*value).Folders
			}
		}
	}
	if s.transfers == nil {
		return
	}
	if err := s.transfers.Create(record); err != nil {
		log.Printf("保存传输记录: %v", err)
	}
}

func (s *FolderService) SetSyncHiddenFiles(enabled bool) {
	s.syncHiddenFiles.Store(enabled)
}

func (s *FolderService) start() error {
	if s.app == nil {
		return nil
	}
	s.openFileManager = s.app.Env.OpenFileManager
	s.folderChanged = func(rootPath string) {
		s.app.Event.Emit(folderContentsChangedEvent, map[string]string{"rootPath": rootPath})
	}
	watcher, err := newFolderWatcher(s)
	if err != nil {
		return err
	}
	s.watcher = watcher
	s.app.OnShutdown(s.close)
	return nil
}

func (s *FolderService) close() {
	s.stopAutoSync()
	if s.watcher != nil {
		s.watcher.close()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.folders.Close()
}

func (s *FolderService) detachFolder(folderID int64) error {
	if err := s.folders.DetachFolder(folderID); err != nil {
		return err
	}
	return s.entries.DeleteFolderEntries(folderID)
}

func (s *FolderService) replaceFolderIndex(folderID int64, rootPath string) error {
	indexedAt, err := s.entries.ReplaceFolderIndex(folderID, rootPath)
	if err != nil {
		return err
	}
	return s.folders.SetIndexedAt(folderID, indexedAt)
}

func (s *FolderService) refreshDirectory(folderID int64, rootPath, directoryPath string, items []os.DirEntry) error {
	indexedAt, err := s.entries.RefreshDirectory(folderID, rootPath, directoryPath, items)
	if err != nil {
		return err
	}
	return s.folders.SetIndexedAt(folderID, indexedAt)
}

func (s *FolderService) markFolderEntriesDeleted(folderID int64) error {
	indexedAt, err := s.entries.MarkFolderEntriesDeleted(folderID)
	if err != nil {
		return err
	}
	return s.folders.SetIndexedAt(folderID, indexedAt)
}

// refreshSubtrees refreshes the index for the given paths and, for
// directories, every directory beneath them. Batch file operations use it to
// index exactly the content they moved or copied.
func (s *FolderService) refreshSubtrees(folderID int64, resolvedRoot string, roots []string) error {
	for _, root := range roots {
		info, err := os.Stat(root)
		if err != nil || !info.IsDir() {
			if err := s.refreshParents(folderID, resolvedRoot, filepath.Dir(root)); err != nil {
				return err
			}
			continue
		}
		err = filepath.WalkDir(root, func(path string, item os.DirEntry, walkErr error) error {
			if walkErr != nil {
				if path == root {
					return walkErr
				}
				return nil
			}
			if !item.IsDir() {
				return nil
			}
			if path != root && isSyncNestInternalPath(root, path) {
				return filepath.SkipDir
			}
			items, err := os.ReadDir(path)
			if err != nil {
				return nil
			}
			items = withoutSyncNestInternalEntries(items)
			return s.refreshDirectory(folderID, resolvedRoot, path, items)
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// refreshParents refreshes the index of the given directories only. Batch file
// operations use it instead of rescanning the entire registered tree.
func (s *FolderService) refreshParents(folderID int64, resolvedRoot string, directories ...string) error {
	seen := make(map[string]struct{}, len(directories))
	for _, directory := range directories {
		if directory == "" {
			continue
		}
		directory = filepath.Clean(directory)
		if _, exists := seen[directory]; exists {
			continue
		}
		seen[directory] = struct{}{}
		info, err := os.Stat(directory)
		if err != nil || !info.IsDir() {
			continue
		}
		items, err := os.ReadDir(directory)
		if err != nil {
			return fmt.Errorf("读取目录内容: %w", err)
		}
		items = withoutSyncNestInternalEntries(items)
		if err := s.refreshDirectory(folderID, resolvedRoot, directory, items); err != nil {
			return err
		}
	}
	return nil
}

// OpenInFileManager opens a registered root or one of its entries in the system file manager.
func (s *FolderService) OpenInFileManager(rootPath, path string) error {
	s.mu.Lock()
	_, _, resolvedRoot, resolvedPath, info, err := s.resolveEntry(rootPath, path)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		resolvedTarget, err := filepath.EvalSymlinks(resolvedPath)
		if err != nil {
			return fmt.Errorf("解析符号链接: %w", err)
		}
		if !pathWithinRoot(resolvedRoot, resolvedTarget) {
			return errors.New("不能打开已添加文件夹之外的路径")
		}
	}
	if s.openFileManager == nil {
		return errors.New("当前环境无法打开本地文件管理器")
	}
	if err := s.openFileManager(resolvedPath, !info.IsDir()); err != nil {
		return fmt.Errorf("打开本地文件管理器: %w", err)
	}
	return nil
}

// ListFolders returns folders in the order they were added, newest first.
func (s *FolderService) ListFolders() ([]Folder, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.folders.ListFoldersWithAvailability()
}

// RefreshFolders reconciles the local folder list with the server's authoritative roots.
func (s *FolderService) RefreshFolders() ([]Folder, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.remote == nil {
		return s.folders.ListFoldersWithAvailability()
	}
	remoteFolders, err := s.remote.ListFolders(context.Background())
	if err != nil {
		return nil, err
	}
	removed, err := s.folders.ReconcileRemoteFolders(remoteFolders)
	if err != nil {
		return nil, err
	}
	if s.watcher != nil {
		for _, folder := range removed {
			s.watcher.removeRoot(folder.id)
		}
	}
	return s.folders.ListFoldersWithAvailability()
}

// RenameFolder updates the shared server name without renaming the directory on disk.
func (s *FolderService) RenameFolder(remoteFolderID, name string) (*Folder, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	name = strings.TrimSpace(name)
	if name == "" {
		return nil, errors.New("文件夹名称不能为空")
	}
	if len([]rune(name)) > 100 {
		return nil, errors.New("文件夹名称不能超过 100 个字符")
	}
	folder, folderID, err := s.folders.FindFolderByRemoteID(remoteFolderID)
	if errors.Is(err, os.ErrNotExist) {
		return nil, errors.New("同步文件夹不存在")
	}
	if err != nil {
		return nil, err
	}
	if s.remote == nil {
		return nil, errors.New("未配置 SyncNest Server")
	}
	renamed, err := s.remote.RenameFolder(
		context.Background(),
		folder.RemoteFolderID,
		name,
		folder.RemoteRevision,
	)
	if err != nil {
		return nil, err
	}
	if err := s.folders.RenameFolder(folderID, renamed); err != nil {
		return nil, err
	}
	folder.Name = renamed.Name
	folder.RemoteRevision = renamed.Revision
	folder.RemoteModifiedAt = renamed.ModifiedAt.Format(time.RFC3339Nano)
	info, statErr := os.Stat(folder.Path)
	folder.Available = statErr == nil && info.IsDir()
	return &folder, nil
}

// RemoveFolder detaches a local path without deleting the shared server folder or local files.
func (s *FolderService) RemoveFolder(path string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	absolutePath, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("解析文件夹路径: %w", err)
	}
	folder, folderID, err := s.folders.FindFolder(filepath.Clean(absolutePath))
	if errors.Is(err, os.ErrNotExist) {
		return errors.New("该文件夹尚未添加")
	}
	if err != nil {
		return err
	}
	if folder.RemoteFolderID == "" {
		if err := s.folders.DeleteFolder(folderID); err != nil {
			return err
		}
	} else {
		if err := s.detachFolder(folderID); err != nil {
			return err
		}
	}
	if s.watcher != nil {
		s.watcher.removeRoot(folderID)
	}
	return nil
}

// DeleteFolder deletes a shared server folder and removes its local mount metadata.
// Files on disk are never deleted.
func (s *FolderService) DeleteFolder(remoteFolderID string, expectedRevision uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.remote == nil {
		return errors.New("未配置 SyncNest Server")
	}
	if err := s.remote.DeleteFolder(context.Background(), remoteFolderID, expectedRevision); err != nil {
		return err
	}
	removed, err := s.folders.DeleteFolderByRemoteID(remoteFolderID)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if s.watcher != nil {
		s.watcher.removeRoot(removed.id)
	}
	return nil
}

// ListDirectory returns the direct children of path. Both rootPath and path
// must remain inside a folder that the user previously registered.
func (s *FolderService) ListDirectory(rootPath, path string) (*DirectoryListing, error) {
	rootPath = filepath.Clean(rootPath)

	s.mu.Lock()
	registeredFolder, folderID, err := s.folders.FindFolder(rootPath)
	if errors.Is(err, os.ErrNotExist) {
		s.mu.Unlock()
		return nil, errors.New("该文件夹尚未添加")
	}
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	remote := s.remote
	resolvedRoot, err := filepath.EvalSymlinks(registeredFolder.Path)
	s.mu.Unlock()
	if err != nil {
		return nil, fmt.Errorf("读取根文件夹: %w", err)
	}
	s.mu.Lock()
	registeredFolder, folderID, err = s.folders.FindFolder(rootPath)
	if errors.Is(err, os.ErrNotExist) {
		s.mu.Unlock()
		return nil, errors.New("该文件夹尚未添加")
	}
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	registeredRoot := registeredFolder.Path
	resolvedRoot, err = filepath.EvalSymlinks(registeredRoot)
	if err != nil {
		s.mu.Unlock()
		return nil, fmt.Errorf("读取根文件夹: %w", err)
	}
	requestedPath := path
	if requestedPath == "" {
		requestedPath = registeredRoot
	}
	resolvedPath, localDirectory, err := resolveBrowsableDirectory(registeredRoot, resolvedRoot, requestedPath)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	if !pathWithinRoot(resolvedRoot, resolvedPath) {
		s.mu.Unlock()
		return nil, errors.New("不能浏览已添加文件夹之外的路径")
	}
	if isSyncNestInternalPath(resolvedRoot, resolvedPath) {
		s.mu.Unlock()
		return nil, errors.New("不能浏览 SyncNest 内部目录")
	}

	var items []os.DirEntry
	if localDirectory {
		items, err = os.ReadDir(resolvedPath)
		if err != nil {
			s.mu.Unlock()
			return nil, fmt.Errorf("读取目录内容: %w", err)
		}
		items = withoutSyncNestInternalEntries(items)
		if err := s.refreshDirectory(folderID, resolvedRoot, resolvedPath, items); err != nil {
			s.mu.Unlock()
			return nil, err
		}
	}
	entries := make([]DirectoryEntry, 0, len(items))
	for _, item := range items {
		info, err := item.Info()
		if err != nil {
			continue
		}
		size := info.Size()
		if item.IsDir() {
			relativePath, err := filepath.Rel(resolvedRoot, filepath.Join(resolvedPath, item.Name()))
			if err != nil {
				s.mu.Unlock()
				return nil, fmt.Errorf("解析文件夹相对路径: %w", err)
			}
			size, err = s.entries.DirectorySize(folderID, filepath.ToSlash(relativePath))
			if err != nil {
				s.mu.Unlock()
				return nil, err
			}
		}
		entries = append(entries, DirectoryEntry{
			Name:        item.Name(),
			Path:        filepath.Join(resolvedPath, item.Name()),
			IsDirectory: item.IsDir(),
			Local:       true,
			Size:        size,
			ModifiedAt:  info.ModTime().Format(time.RFC3339Nano),
		})
	}
	remote = s.remote
	remoteFolderID := registeredFolder.RemoteFolderID
	s.mu.Unlock()

	if remote != nil && remoteFolderID != "" {
		relativePath, err := filepath.Rel(resolvedRoot, resolvedPath)
		if err != nil {
			return nil, fmt.Errorf("解析远端目录相对路径: %w", err)
		}
		if relativePath == "." {
			relativePath = ""
		}
		remoteEntries, err := remote.ListDirectory(context.Background(), remoteFolderID, filepath.ToSlash(relativePath))
		if err != nil {
			return nil, err
		}
		s.mu.Lock()
		entries, err = s.applySyncStatuses(folderID, remoteFolderID, resolvedRoot, resolvedPath, entries, remoteEntries)
		s.mu.Unlock()
		if err != nil {
			return nil, err
		}
	}
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].IsDirectory != entries[j].IsDirectory {
			return entries[i].IsDirectory
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})

	return &DirectoryListing{Path: resolvedPath, Local: localDirectory, Entries: entries}, nil
}

type remoteChangeStats struct {
	Processed int
	Changed   int
	Conflicts int
}

type remoteChangeOutcome struct {
	changed  bool
	conflict bool
}

// applyRemoteEntryChanges consumes the server change log for a mounted folder
// and reconciles the local index/disk with it. It advances the stored cursor as
// it goes so that a process restart resumes from the last applied change.
func (s *FolderService) applyRemoteEntryChanges(rootPath string) (remoteChangeStats, error) {
	s.remoteChangeMu.Lock()
	defer s.remoteChangeMu.Unlock()

	s.mu.Lock()
	folder, folderID, err := s.folders.FindFolder(filepath.Clean(rootPath))
	remote := s.remote
	s.mu.Unlock()
	if err != nil {
		return remoteChangeStats{}, err
	}
	if remote == nil || folder.RemoteFolderID == "" {
		return remoteChangeStats{}, nil
	}
	resolvedRoot, err := filepath.EvalSymlinks(folder.Path)
	if err != nil {
		return remoteChangeStats{}, fmt.Errorf("读取根文件夹: %w", err)
	}

	stats := remoteChangeStats{}
	cursor := folder.RemoteChangeCursor
	for {
		page, err := remote.ListEntryChanges(context.Background(), folder.RemoteFolderID, cursor)
		if err != nil {
			return stats, err
		}
		s.mu.Lock()
		for _, change := range page.Changes {
			outcome, applyErr := s.applyRemoteEntryChange(folderID, resolvedRoot, change)
			if applyErr != nil {
				s.mu.Unlock()
				return stats, applyErr
			}
			stats.Processed++
			if outcome.changed {
				stats.Changed++
			}
			if outcome.conflict {
				stats.Conflicts++
			}
		}
		if page.NextSequence < cursor || (page.HasMore && page.NextSequence == cursor) {
			s.mu.Unlock()
			return stats, errors.New("SyncNest Server 返回了无效的变更游标")
		}
		if page.NextSequence != cursor {
			if err := s.folders.SetRemoteChangeCursor(folderID, page.NextSequence); err != nil {
				s.mu.Unlock()
				return stats, err
			}
			cursor = page.NextSequence
		}
		s.mu.Unlock()
		if !page.HasMore {
			return stats, nil
		}
	}
}

func (s *FolderService) applyRemoteEntryChange(folderID int64, resolvedRoot string, change remoteEntryChange) (remoteChangeOutcome, error) {
	if change.EntryKind != "file" && change.EntryKind != "directory" {
		return remoteChangeOutcome{}, errors.New("SyncNest Server 返回了不支持的条目变更")
	}
	if change.EntryID == "" || change.Revision == 0 {
		return remoteChangeOutcome{}, errors.New("SyncNest Server 返回了不支持的条目变更")
	}
	switch change.Kind {
	case "created", "updated":
		return s.applyRemoteEntryUpsert(folderID, resolvedRoot, change)
	case "moved":
		return s.applyRemoteEntryMove(folderID, resolvedRoot, change)
	case "deleted":
		return s.applyRemoteEntryDeletion(folderID, resolvedRoot, change)
	default:
		return remoteChangeOutcome{}, errors.New("SyncNest Server 返回了不支持的条目变更")
	}
}

func (s *FolderService) applyRemoteEntryUpsert(folderID int64, resolvedRoot string, change remoteEntryChange) (remoteChangeOutcome, error) {
	relativePath, err := normalizeRemoteEntryPath(change.RelativePath)
	if err != nil {
		return remoteChangeOutcome{}, err
	}
	if isSyncNestInternalRelativePath(relativePath) {
		return remoteChangeOutcome{}, nil
	}
	localPath, err := resolveRemoteChangePath(resolvedRoot, relativePath)
	if err != nil {
		return remoteChangeOutcome{}, err
	}

	baseline, entryType, found, err := s.entries.ActiveEntrySyncBaseline(folderID, relativePath)
	if err != nil {
		return remoteChangeOutcome{}, err
	}
	info, statErr := os.Lstat(localPath)
	localExists := statErr == nil
	if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		return remoteChangeOutcome{}, fmt.Errorf("检查远程条目: %w", statErr)
	}
	localIsDirectory := localExists && info.IsDir()

	if found {
		if baseline.RemoteEntryID != change.EntryID || entryType != change.EntryKind {
			// A different remote entry now occupies a path we already track.
			if err := s.entries.SetEntrySyncStatus(folderID, relativePath, "conflict"); err != nil {
				return remoteChangeOutcome{}, err
			}
			return remoteChangeOutcome{conflict: true}, nil
		}
		if baseline.RemoteRevision >= change.Revision {
			// Replay or stale record: identity already matches, nothing to do.
			return remoteChangeOutcome{}, nil
		}
		if change.EntryKind == "directory" {
			if localExists && !localIsDirectory {
				if err := s.entries.SetEntrySyncStatus(folderID, relativePath, "conflict"); err != nil {
					return remoteChangeOutcome{}, err
				}
				return remoteChangeOutcome{conflict: true}, nil
			}
			if err := s.entries.SetRemoteEntryRevision(folderID, relativePath, change.Revision); err != nil {
				if errors.Is(err, os.ErrNotExist) {
					return remoteChangeOutcome{}, nil
				}
				return remoteChangeOutcome{}, err
			}
			return remoteChangeOutcome{changed: true}, nil
		}
		// File revision advanced. Only schedule an overwrite when the local copy
		// still matches the last synchronized baseline.
		if !localExists {
			if err := s.entries.SetEntrySyncStatus(folderID, relativePath, "download"); err != nil {
				return remoteChangeOutcome{}, err
			}
			return remoteChangeOutcome{changed: true}, nil
		}
		if !info.Mode().IsRegular() || baseline.ContentHash == "" {
			if err := s.entries.SetEntrySyncStatus(folderID, relativePath, "conflict"); err != nil {
				return remoteChangeOutcome{}, err
			}
			return remoteChangeOutcome{conflict: true}, nil
		}
		contentHash, err := hashFile(localPath)
		if err != nil {
			return remoteChangeOutcome{}, err
		}
		if contentHash != baseline.ContentHash {
			if err := s.entries.SetEntrySyncStatus(folderID, relativePath, "conflict"); err != nil {
				return remoteChangeOutcome{}, err
			}
			return remoteChangeOutcome{conflict: true}, nil
		}
		if err := s.entries.SetEntrySyncStatus(folderID, relativePath, "download"); err != nil {
			return remoteChangeOutcome{}, err
		}
		return remoteChangeOutcome{changed: true}, nil
	}

	if localExists {
		// The path holds a local item that is not tied to this remote entry.
		// Record the remote identity but never overwrite the local content.
		if err := s.entries.EnsureRemoteEntryPlaceholder(folderID, relativePath, change.EntryKind, change.EntryID, change.Revision, 0, ""); err != nil && !errors.Is(err, ErrRemotePathConflict) {
			return remoteChangeOutcome{}, err
		}
		if err := s.entries.SetEntrySyncStatus(folderID, relativePath, "conflict"); err != nil {
			return remoteChangeOutcome{}, err
		}
		return remoteChangeOutcome{conflict: true}, nil
	}

	if err := s.entries.EnsureRemoteEntryPlaceholder(folderID, relativePath, change.EntryKind, change.EntryID, change.Revision, 0, ""); err != nil {
		if errors.Is(err, ErrRemotePathConflict) {
			if statusErr := s.entries.SetEntrySyncStatus(folderID, relativePath, "conflict"); statusErr != nil {
				return remoteChangeOutcome{}, statusErr
			}
			return remoteChangeOutcome{conflict: true}, nil
		}
		return remoteChangeOutcome{}, err
	}
	if change.EntryKind == "directory" {
		if err := s.entries.SetRemoteEntryRevision(folderID, relativePath, change.Revision); err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				return remoteChangeOutcome{}, err
			}
		}
	}
	return remoteChangeOutcome{changed: true}, nil
}

func (s *FolderService) applyRemoteEntryMove(folderID int64, resolvedRoot string, change remoteEntryChange) (remoteChangeOutcome, error) {
	relativePath, err := normalizeRemoteEntryPath(change.RelativePath)
	if err != nil {
		return remoteChangeOutcome{}, err
	}
	previousPath, err := normalizeRemoteEntryPath(change.PreviousRelativePath)
	if err != nil {
		return remoteChangeOutcome{}, err
	}
	if isSyncNestInternalRelativePath(relativePath) || isSyncNestInternalRelativePath(previousPath) {
		return remoteChangeOutcome{}, nil
	}
	if relativePath == previousPath {
		return remoteChangeOutcome{}, nil
	}
	newLocalPath, err := resolveRemoteChangePath(resolvedRoot, relativePath)
	if err != nil {
		return remoteChangeOutcome{}, err
	}
	previousLocalPath, err := resolveRemoteChangePath(resolvedRoot, previousPath)
	if err != nil {
		return remoteChangeOutcome{}, err
	}

	// Idempotency: the entry already lives at its destination.
	newBaseline, newType, newFound, err := s.entries.ActiveEntrySyncBaseline(folderID, relativePath)
	if err != nil {
		return remoteChangeOutcome{}, err
	}
	if newFound {
		if newBaseline.RemoteEntryID == change.EntryID && newType == change.EntryKind {
			if newBaseline.RemoteRevision < change.Revision {
				if err := s.entries.SetRemoteEntryRevision(folderID, relativePath, change.Revision); err != nil && !errors.Is(err, os.ErrNotExist) {
					return remoteChangeOutcome{}, err
				}
			}
			return remoteChangeOutcome{}, nil
		}
		if err := s.entries.SetEntrySyncStatus(folderID, relativePath, "conflict"); err != nil {
			return remoteChangeOutcome{}, err
		}
		return remoteChangeOutcome{conflict: true}, nil
	}

	previousBaseline, previousType, previousFound, err := s.entries.ActiveEntrySyncBaseline(folderID, previousPath)
	if err != nil {
		return remoteChangeOutcome{}, err
	}
	if !previousFound || previousBaseline.RemoteEntryID != change.EntryID || previousType != change.EntryKind {
		// The entry was never materialized on this device. Surface it at the new
		// path without touching any unrelated local item.
		if _, statErr := os.Lstat(newLocalPath); statErr == nil {
			_ = s.entries.EnsureRemoteEntryPlaceholder(folderID, relativePath, change.EntryKind, change.EntryID, change.Revision, 0, "")
			if err := s.entries.SetEntrySyncStatus(folderID, relativePath, "conflict"); err != nil {
				return remoteChangeOutcome{}, err
			}
			return remoteChangeOutcome{conflict: true}, nil
		} else if !errors.Is(statErr, os.ErrNotExist) {
			return remoteChangeOutcome{}, fmt.Errorf("检查远程移动目标: %w", statErr)
		}
		if err := s.entries.EnsureRemoteEntryPlaceholder(folderID, relativePath, change.EntryKind, change.EntryID, change.Revision, 0, ""); err != nil {
			if errors.Is(err, ErrRemotePathConflict) {
				if statusErr := s.entries.SetEntrySyncStatus(folderID, relativePath, "conflict"); statusErr != nil {
					return remoteChangeOutcome{}, statusErr
				}
				return remoteChangeOutcome{conflict: true}, nil
			}
			return remoteChangeOutcome{}, err
		}
		if change.EntryKind == "directory" {
			if err := s.entries.SetRemoteEntryRevision(folderID, relativePath, change.Revision); err != nil && !errors.Is(err, os.ErrNotExist) {
				return remoteChangeOutcome{}, err
			}
		}
		return remoteChangeOutcome{changed: true}, nil
	}

	_, statErr := os.Lstat(previousLocalPath)
	previousExists := statErr == nil
	if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		return remoteChangeOutcome{}, fmt.Errorf("检查远程移动源: %w", statErr)
	}
	if previousExists {
		unchanged, err := s.baselineSubtreeUnchanged(folderID, resolvedRoot, previousPath, change.EntryKind, previousBaseline)
		if err != nil {
			return remoteChangeOutcome{}, err
		}
		if !unchanged {
			if err := s.entries.SetEntrySyncStatus(folderID, previousPath, "conflict"); err != nil {
				return remoteChangeOutcome{}, err
			}
			return remoteChangeOutcome{conflict: true}, nil
		}
	}
	if _, statErr := os.Lstat(newLocalPath); statErr == nil {
		if err := s.entries.SetEntrySyncStatus(folderID, previousPath, "conflict"); err != nil {
			return remoteChangeOutcome{}, err
		}
		return remoteChangeOutcome{conflict: true}, nil
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return remoteChangeOutcome{}, fmt.Errorf("检查远程移动目标: %w", statErr)
	}

	renamed := false
	if previousExists {
		if err := os.MkdirAll(filepath.Dir(newLocalPath), 0o755); err != nil {
			return remoteChangeOutcome{}, fmt.Errorf("创建远程移动目标目录: %w", err)
		}
		if err := os.Rename(previousLocalPath, newLocalPath); err != nil {
			return remoteChangeOutcome{}, fmt.Errorf("应用其他客户端的移动: %w", err)
		}
		renamed = true
	}
	if err := s.entries.MoveEntrySubtree(folderID, previousPath, relativePath, change.EntryID, change.Revision); err != nil {
		if renamed {
			_ = os.Rename(newLocalPath, previousLocalPath)
		}
		if errors.Is(err, ErrRemotePathConflict) {
			if statusErr := s.entries.SetEntrySyncStatus(folderID, previousPath, "conflict"); statusErr != nil {
				return remoteChangeOutcome{}, statusErr
			}
			return remoteChangeOutcome{conflict: true}, nil
		}
		if errors.Is(err, os.ErrNotExist) {
			return remoteChangeOutcome{}, nil
		}
		return remoteChangeOutcome{}, err
	}
	if !previousExists && change.EntryKind == "file" {
		if err := s.entries.SetEntrySyncStatus(folderID, relativePath, "download"); err != nil {
			return remoteChangeOutcome{}, err
		}
	}
	return remoteChangeOutcome{changed: true}, nil
}

func (s *FolderService) applyRemoteEntryDeletion(folderID int64, resolvedRoot string, change remoteEntryChange) (remoteChangeOutcome, error) {
	relativePath, err := normalizeRemoteEntryPath(change.RelativePath)
	if err != nil {
		return remoteChangeOutcome{}, err
	}
	if isSyncNestInternalRelativePath(relativePath) {
		return remoteChangeOutcome{}, nil
	}
	localPath, err := resolveRemoteChangePath(resolvedRoot, relativePath)
	if err != nil {
		return remoteChangeOutcome{}, err
	}

	baseline, entryType, found, err := s.entries.ActiveEntrySyncBaseline(folderID, relativePath)
	if err != nil {
		return remoteChangeOutcome{}, err
	}
	// A retained tombstone can predate this mount or a delete-and-recreate at
	// the same path. Stable entry IDs prevent it from touching the new entry.
	if !found || baseline.RemoteEntryID != change.EntryID {
		return remoteChangeOutcome{}, nil
	}
	conflict := func() (remoteChangeOutcome, error) {
		if err := s.entries.SetEntrySyncStatus(folderID, relativePath, "conflict"); err != nil {
			return remoteChangeOutcome{}, err
		}
		return remoteChangeOutcome{conflict: true}, nil
	}
	if baseline.RemoteRevision != change.Revision || entryType != change.EntryKind {
		return conflict()
	}

	if change.EntryKind == "directory" {
		unchanged, err := s.baselineSubtreeUnchanged(folderID, resolvedRoot, relativePath, "directory", baseline)
		if err != nil {
			return remoteChangeOutcome{}, err
		}
		if !unchanged {
			return conflict()
		}
		if err := os.RemoveAll(localPath); err != nil {
			return remoteChangeOutcome{}, fmt.Errorf("应用其他客户端的删除: %w", err)
		}
		if err := s.entries.RemoveRemoteDeletedEntry(folderID, relativePath, true); err != nil {
			return remoteChangeOutcome{}, err
		}
		return remoteChangeOutcome{changed: true}, nil
	}

	info, statErr := os.Lstat(localPath)
	if errors.Is(statErr, os.ErrNotExist) {
		if err := s.entries.RemoveRemoteDeletedEntry(folderID, relativePath, false); err != nil {
			return remoteChangeOutcome{}, err
		}
		return remoteChangeOutcome{changed: true}, nil
	}
	if statErr != nil {
		return remoteChangeOutcome{}, fmt.Errorf("检查远程已删除文件: %w", statErr)
	}
	if !info.Mode().IsRegular() || baseline.ContentHash == "" {
		return conflict()
	}
	contentHash, err := hashFile(localPath)
	if err != nil {
		return remoteChangeOutcome{}, err
	}
	if contentHash != baseline.ContentHash {
		return conflict()
	}
	if err := os.Remove(localPath); err != nil {
		return remoteChangeOutcome{}, fmt.Errorf("应用其他客户端的删除: %w", err)
	}
	if err := s.entries.RemoveRemoteDeletedEntry(folderID, relativePath, false); err != nil {
		return remoteChangeOutcome{}, err
	}
	return remoteChangeOutcome{changed: true}, nil
}

// baselineSubtreeUnchanged reports whether a tracked entry (and, for a
// directory, every file beneath it) still matches the last synchronized hash.
func (s *FolderService) baselineSubtreeUnchanged(
	folderID int64,
	resolvedRoot, relativePath, entryKind string,
	baseline entrySyncBaseline,
) (bool, error) {
	if entryKind == "file" {
		return localBaselineUnchanged(resolvedRoot, relativePath, baseline.ContentHash)
	}
	entries, err := s.entries.SubtreeBaselines(folderID, relativePath)
	if err != nil {
		return false, err
	}
	for _, entry := range entries {
		if entry.entryType != "file" {
			continue
		}
		unchanged, err := localBaselineUnchanged(resolvedRoot, entry.relativePath, entry.contentHash)
		if err != nil {
			return false, err
		}
		if !unchanged {
			return false, nil
		}
	}
	return true, nil
}

func localBaselineUnchanged(resolvedRoot, relativePath, contentHash string) (bool, error) {
	localPath := filepath.Join(resolvedRoot, filepath.FromSlash(relativePath))
	info, err := os.Lstat(localPath)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() || contentHash == "" {
		return false, nil
	}
	current, err := hashFile(localPath)
	if err != nil {
		return false, err
	}
	return current == contentHash, nil
}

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

func (s *FolderService) applySyncStatuses(
	folderID int64,
	remoteFolderID string,
	resolvedRoot, resolvedPath string,
	entries []DirectoryEntry,
	remoteEntries []remoteDirectoryEntry,
) ([]DirectoryEntry, error) {
	parentPath, err := filepath.Rel(resolvedRoot, resolvedPath)
	if err != nil {
		return nil, fmt.Errorf("解析同步目录相对路径: %w", err)
	}
	if parentPath == "." {
		parentPath = ""
	} else {
		parentPath = filepath.ToSlash(parentPath)
	}
	deletedEntries, err := s.entries.DeletedEntriesInDirectory(folderID, parentPath)
	if err != nil {
		return nil, err
	}

	remoteByName := make(map[string]remoteDirectoryEntry, len(remoteEntries))
	for _, entry := range remoteEntries {
		if isSyncNestInternalName(entry.Name) {
			continue
		}
		remoteByName[entry.Name] = entry
	}
	localNames := make(map[string]struct{}, len(entries))
	for index := range entries {
		localNames[entries[index].Name] = struct{}{}
		relativePath, err := filepath.Rel(resolvedRoot, entries[index].Path)
		if err != nil {
			return nil, fmt.Errorf("解析同步条目相对路径: %w", err)
		}
		relativePath = filepath.ToSlash(relativePath)
		baseline, hasBaseline, err := s.entries.EntrySyncBaseline(folderID, relativePath)
		if err != nil {
			return nil, err
		}
		remoteEntry, exists := remoteByName[entries[index].Name]
		if !exists {
			status := "upload"
			if hasBaseline {
				status = "conflict"
				if !entries[index].IsDirectory {
					if _, err := s.localEntryHash(folderID, relativePath, entries[index], baseline, true); err != nil {
						return nil, err
					}
				}
			}
			entries[index].SyncStatus = status
			if err := s.entries.SetEntrySyncStatus(folderID, relativePath, status); err != nil {
				return nil, err
			}
			continue
		}
		if remoteEntry.IsDirectory != entries[index].IsDirectory {
			entries[index].SyncStatus = "conflict"
			if err := s.entries.SetEntrySyncStatus(folderID, relativePath, "conflict"); err != nil {
				return nil, err
			}
			continue
		}
		if entries[index].IsDirectory {
			if hasBaseline && baseline.RemoteEntryID != remoteEntry.ID {
				entries[index].SyncStatus = "conflict"
				if err := s.entries.SetEntrySyncStatus(folderID, relativePath, "conflict"); err != nil {
					return nil, err
				}
				continue
			}
			if err := s.entries.SaveEntrySyncBaseline(
				folderID,
				relativePath,
				remoteEntry.ID,
				remoteEntry.Revision,
				"",
				entries[index].Size,
				entries[index].ModifiedAt,
			); err != nil {
				return nil, err
			}
			entries[index].SyncStatus = "synced"
			continue
		}

		contentHash, err := s.localEntryHash(folderID, relativePath, entries[index], baseline, hasBaseline)
		if err != nil {
			return nil, err
		}
		if remoteEntry.ContentHash == "" {
			entries[index].SyncStatus = "conflict"
			if err := s.entries.SetEntrySyncStatus(folderID, relativePath, "conflict"); err != nil {
				return nil, err
			}
			continue
		}
		if !hasBaseline {
			if contentHash != remoteEntry.ContentHash {
				entries[index].SyncStatus = "conflict"
				if err := s.entries.SetEntrySyncStatus(folderID, relativePath, "conflict"); err != nil {
					return nil, err
				}
				continue
			}
			if err := s.entries.SaveEntrySyncBaseline(
				folderID,
				relativePath,
				remoteEntry.ID,
				remoteEntry.Revision,
				contentHash,
				entries[index].Size,
				entries[index].ModifiedAt,
			); err != nil {
				return nil, err
			}
			entries[index].SyncStatus = "synced"
			continue
		}

		localChanged := contentHash != baseline.ContentHash
		remoteChanged := remoteEntry.ID != baseline.RemoteEntryID ||
			remoteEntry.Revision != baseline.RemoteRevision ||
			remoteEntry.ContentHash != baseline.ContentHash
		switch {
		case localChanged && remoteChanged:
			entries[index].SyncStatus = "conflict"
		case localChanged:
			entries[index].SyncStatus = "upload"
		case remoteChanged:
			entries[index].SyncStatus = "download"
		default:
			if err := s.entries.SaveEntrySyncBaseline(
				folderID,
				relativePath,
				remoteEntry.ID,
				remoteEntry.Revision,
				contentHash,
				entries[index].Size,
				entries[index].ModifiedAt,
			); err != nil {
				return nil, err
			}
			entries[index].SyncStatus = "synced"
			continue
		}
		if err := s.entries.SetEntrySyncStatus(folderID, relativePath, entries[index].SyncStatus); err != nil {
			return nil, err
		}
	}

	addedRemoteNames := make(map[string]struct{}, len(remoteEntries))
	for _, remoteEntry := range remoteEntries {
		if isSyncNestInternalName(remoteEntry.Name) {
			continue
		}
		if _, exists := localNames[remoteEntry.Name]; exists {
			continue
		}
		if _, exists := addedRemoteNames[remoteEntry.Name]; exists {
			continue
		}
		if remoteEntry.Name == "" || remoteEntry.Name == "." || remoteEntry.Name == ".." ||
			filepath.Base(remoteEntry.Name) != remoteEntry.Name {
			return nil, errors.New("SyncNest Server 返回了无效的目录条目")
		}
		relativePath, err := filepath.Rel(resolvedRoot, filepath.Join(resolvedPath, remoteEntry.Name))
		if err != nil {
			return nil, fmt.Errorf("解析已删除条目相对路径: %w", err)
		}
		relativePath = filepath.ToSlash(relativePath)
		baseline, entryType, deletionStatus, deletedLocally, err := s.entries.DeletedEntrySyncBaseline(folderID, relativePath)
		if err != nil {
			return nil, err
		}
		if deletedLocally {
			kindMatches := (entryType == "directory") == remoteEntry.IsDirectory
			remoteUnchanged := baseline.RemoteEntryID == remoteEntry.ID &&
				baseline.RemoteRevision == remoteEntry.Revision &&
				(remoteEntry.IsDirectory || baseline.ContentHash == remoteEntry.ContentHash)
			if kindMatches && remoteUnchanged {
				if deletionStatus != "deleting" {
					if err := s.remote.DeleteEntry(context.Background(), remoteFolderID, remoteEntry.ID, remoteEntry.Revision); err != nil {
						return nil, err
					}
					if err := s.entries.SetDeletedEntrySyncStatus(folderID, relativePath, "deleting"); err != nil {
						return nil, err
					}
				}
				continue
			}
		}
		modifiedAt := ""
		if !remoteEntry.ModifiedAt.IsZero() {
			modifiedAt = remoteEntry.ModifiedAt.Format(time.RFC3339Nano)
		}
		entries = append(entries, DirectoryEntry{
			Name:        remoteEntry.Name,
			Path:        filepath.Join(resolvedPath, remoteEntry.Name),
			IsDirectory: remoteEntry.IsDirectory,
			Local:       false,
			Size:        remoteEntry.Size,
			ModifiedAt:  modifiedAt,
			SyncStatus: func() string {
				if deletedLocally {
					return "conflict"
				}
				return "download"
			}(),
		})
		addedRemoteNames[remoteEntry.Name] = struct{}{}
	}
	for _, deletedEntry := range deletedEntries {
		if _, stillRemote := remoteByName[deletedEntry.name]; stillRemote {
			continue
		}
		if err := s.entries.AcknowledgeEntryDeletion(
			folderID,
			deletedEntry.relativePath,
			deletedEntry.entryType == "directory",
		); err != nil {
			return nil, err
		}
	}
	return entries, nil
}

func (s *FolderService) localEntryHash(
	folderID int64,
	relativePath string,
	entry DirectoryEntry,
	baseline entrySyncBaseline,
	hasBaseline bool,
) (string, error) {
	if hasBaseline && entry.Size == baseline.SyncedSize && entry.ModifiedAt == baseline.SyncedModifiedAt {
		return baseline.ContentHash, nil
	}
	contentHash, err := hashFile(entry.Path)
	if err != nil {
		return "", err
	}
	if err := s.entries.UpdateEntryHash(folderID, relativePath, contentHash); err != nil {
		return "", err
	}
	return contentHash, nil
}

// GetFileDetails returns current filesystem metadata and indexed sync state.
func (s *FolderService) GetFileDetails(rootPath, path string) (*FileDetails, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	registeredRoot, folderID, resolvedRoot, resolvedPath, info, err := s.resolveEntry(rootPath, path)
	if err != nil {
		return nil, err
	}
	if err := s.refreshEntryParent(folderID, resolvedRoot, resolvedPath); err != nil {
		return nil, err
	}
	relativePath, err := filepath.Rel(resolvedRoot, resolvedPath)
	if err != nil {
		return nil, fmt.Errorf("解析文件相对路径: %w", err)
	}
	indexed, err := s.entries.EntryDetails(folderID, filepath.ToSlash(relativePath))
	if err != nil {
		return nil, err
	}

	contentHash := indexed.contentHash
	if info.Mode().IsRegular() && contentHash == "" {
		contentHash, err = hashFile(resolvedPath)
		if err != nil {
			return nil, err
		}
		if err := s.entries.UpdateEntryHash(folderID, filepath.ToSlash(relativePath), contentHash); err != nil {
			return nil, err
		}
	}

	entryType := "file"
	if info.Mode()&os.ModeSymlink != 0 {
		entryType = "symlink"
	} else if info.IsDir() {
		entryType = "directory"
	}
	size := info.Size()
	if entryType == "directory" {
		size, err = s.entries.DirectorySize(folderID, filepath.ToSlash(relativePath))
		if err != nil {
			return nil, err
		}
	}
	createdAt := ""
	if created, ok := fileCreationTime(info); ok {
		createdAt = created.Format(time.RFC3339Nano)
	}
	return &FileDetails{
		Name:        info.Name(),
		Path:        filepath.Join(registeredRoot.Path, filepath.FromSlash(filepath.ToSlash(relativePath))),
		EntryType:   entryType,
		Size:        size,
		ContentHash: contentHash,
		SyncStatus:  indexed.syncStatus,
		CreatedAt:   createdAt,
		ModifiedAt:  info.ModTime().Format(time.RFC3339Nano),
		IndexedAt:   indexed.indexedAt,
		Permissions: info.Mode().Perm().String(),
	}, nil
}

func (s *FolderService) registerTransferTask(taskID string) (context.Context, func(), error) {
	if taskID == "" {
		return nil, nil, errors.New("传输任务标识不能为空")
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.transferTasksMu.Lock()
	defer s.transferTasksMu.Unlock()
	if s.transferTasks == nil {
		s.transferTasks = make(map[string]context.CancelFunc)
	}
	if _, exists := s.transferTasks[taskID]; exists {
		cancel()
		return nil, nil, errors.New("传输任务已存在")
	}
	s.transferTasks[taskID] = cancel
	release := func() {
		s.transferTasksMu.Lock()
		delete(s.transferTasks, taskID)
		s.transferTasksMu.Unlock()
		cancel()
	}
	return ctx, release, nil
}

// PauseTransfer cancels the in-flight request for a transfer task. Resumable
// upload buffers and download staging files are kept, so the next attempt
// continues from the last acknowledged offset instead of starting over.
func (s *FolderService) PauseTransfer(taskID string) error {
	if taskID == "" {
		return errors.New("传输任务标识不能为空")
	}
	s.transferTasksMu.Lock()
	cancel := s.transferTasks[taskID]
	s.transferTasksMu.Unlock()
	if cancel == nil {
		return errors.New("传输任务已结束")
	}
	cancel()
	return nil
}

// UploadEntry uploads one file or directory tree below its registered server root.
func (s *FolderService) UploadEntry(rootPath, path string) (*UploadResult, error) {
	return s.uploadEntry(context.Background(), rootPath, path)
}

// UploadEntryWithTask uploads an entry using a task identifier that can be paused.
func (s *FolderService) UploadEntryWithTask(taskID, rootPath, path string) (*UploadResult, error) {
	ctx, release, err := s.registerTransferTask(taskID)
	if err != nil {
		return nil, err
	}
	defer release()
	return s.uploadEntry(ctx, rootPath, path)
}

func (s *FolderService) uploadEntry(ctx context.Context, rootPath, path string) (result *UploadResult, returnErr error) {
	record := newTransferRecord("upload", rootPath, path)
	defer s.finishTransferRecord(&record, &result, &returnErr)

	s.mu.Lock()
	registeredFolder, folderID, resolvedRoot, resolvedPath, info, err := s.resolveEntry(rootPath, path)
	remote := s.remote
	var baselines map[string]entrySyncBaseline
	var baselineErr error
	if err == nil {
		baselines, baselineErr = s.entries.UploadBaselines(folderID)
	}
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	applyTransferRecordEntry(&record, resolvedRoot, resolvedPath, info)
	if baselineErr != nil {
		return nil, baselineErr
	}
	if remote == nil {
		return nil, errors.New("未配置 SyncNest Server")
	}
	if registeredFolder.RemoteFolderID == "" {
		return nil, errors.New("该根目录缺少服务器目录标识，请移除后重新添加")
	}
	relativePath, err := filepath.Rel(resolvedRoot, resolvedPath)
	if err != nil {
		return nil, fmt.Errorf("解析上传路径: %w", err)
	}
	if isSyncNestInternalRelativePath(relativePath) {
		return nil, errors.New("不能上传 SyncNest 内部目录")
	}
	relativeParentPath := ""
	if relativePath != "." {
		relativeParentPath = filepath.ToSlash(filepath.Dir(relativePath))
		if relativeParentPath == "." {
			relativeParentPath = ""
		}
	}

	result, err = remote.UploadEntry(
		ctx,
		registeredFolder.RemoteFolderID,
		relativeParentPath,
		resolvedPath,
		s.syncHiddenFiles.Load(),
		baselines,
		func(relativePath string, transferred, total int64, bytesPerSecond float64) {
			s.emitTransferProgress("upload", rootPath, relativePath, transferred, total, bytesPerSecond)
		},
		s.uploadBandwidth,
	)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, synced := range result.Synced {
		localPath := filepath.Join(resolvedRoot, filepath.FromSlash(synced.RelativePath))
		info, err := os.Stat(localPath)
		if err != nil {
			return nil, fmt.Errorf("读取已上传文件: %w", err)
		}
		if err := s.entries.UpdateEntryHash(folderID, synced.RelativePath, synced.Remote.ContentHash); err != nil {
			return nil, err
		}
		if err := s.entries.SaveEntrySyncBaseline(
			folderID,
			synced.RelativePath,
			synced.Remote.ID,
			synced.Remote.Revision,
			synced.Remote.ContentHash,
			info.Size(),
			info.ModTime().Format(time.RFC3339Nano),
		); err != nil {
			return nil, err
		}
	}
	return result, nil
}

// DownloadEntry downloads a server file or directory tree into its mounted root.
// An existing file is replaced only when its local content still matches the
// last synchronized baseline and the remote file has changed.
func (s *FolderService) DownloadEntry(rootPath, path string) (*DownloadResult, error) {
	return s.downloadEntry(context.Background(), rootPath, path)
}

// DownloadEntryWithTask downloads an entry using a task identifier that can be
// paused. The staging area outlives the request so a resume continues from the
// bytes already written, even after the client is restarted.
func (s *FolderService) DownloadEntryWithTask(taskID, rootPath, path string) (*DownloadResult, error) {
	ctx, release, err := s.registerTransferTask(taskID)
	if err != nil {
		return nil, err
	}
	defer release()
	return s.downloadEntry(ctx, rootPath, path)
}

func (s *FolderService) downloadEntry(ctx context.Context, rootPath, path string) (result *DownloadResult, returnErr error) {
	record := newTransferRecord("download", rootPath, path)
	defer s.finishTransferRecord(&record, &result, &returnErr)

	s.mu.Lock()
	registeredFolder, folderID, err := s.folders.FindFolder(filepath.Clean(rootPath))
	remote := s.remote
	s.mu.Unlock()
	if errors.Is(err, os.ErrNotExist) {
		return nil, errors.New("该文件夹尚未添加")
	}
	if err != nil {
		return nil, err
	}
	if remote == nil {
		return nil, errors.New("未配置 SyncNest Server")
	}
	if registeredFolder.RemoteFolderID == "" {
		return nil, errors.New("该根目录缺少服务器目录标识，请移除后重新添加")
	}
	resolvedRoot, err := filepath.EvalSymlinks(registeredFolder.Path)
	if err != nil {
		return nil, fmt.Errorf("读取根文件夹: %w", err)
	}
	targetPath, relativePath, err := resolveDownloadTarget(registeredFolder.Path, resolvedRoot, path)
	if err != nil {
		return nil, err
	}
	record.RootPath = registeredFolder.Path
	record.Path = targetPath
	record.RelativePath = relativePath
	record.Name = pathpkg.Base(relativePath)
	_, targetErr := os.Lstat(targetPath)
	targetExists := targetErr == nil
	if targetErr != nil && !errors.Is(targetErr, os.ErrNotExist) {
		return nil, fmt.Errorf("检查下载目标: %w", targetErr)
	}

	root, err := buildDownloadNode(
		ctx,
		remote,
		registeredFolder.RemoteFolderID,
		relativePath,
		s.syncHiddenFiles.Load(),
	)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		return nil, err
	}
	record.Name = root.Remote.Name
	record.IsDirectory = root.Remote.IsDirectory
	if !root.Remote.IsDirectory {
		record.Size = root.Remote.Size
	}
	if targetExists {
		s.mu.Lock()
		validationErr := s.validateDownloadReplacement(folderID, targetPath, relativePath, root.Remote)
		s.mu.Unlock()
		if validationErr != nil {
			return nil, validationErr
		}
	}
	createdParents, err := ensureDownloadParents(resolvedRoot, filepath.Dir(targetPath))
	if err != nil {
		return nil, err
	}
	committed := false
	defer func() {
		if committed {
			return
		}
		for _, createdParent := range slices.Backward(createdParents) {
			_ = os.Remove(createdParent)
		}
	}()

	internalDirectory, err := ensureSyncNestInternalDirectory(filepath.Dir(targetPath))
	if err != nil {
		return nil, err
	}
	stagingDirectory := downloadStagingDirectory(internalDirectory, relativePath)
	if err := os.MkdirAll(stagingDirectory, 0o700); err != nil {
		return nil, fmt.Errorf("创建下载临时目录: %w", err)
	}
	stagedPath := filepath.Join(stagingDirectory, root.Remote.Name)
	result = &DownloadResult{}
	if err := s.writeDownloadNode(ctx, remote, registeredFolder.RemoteFolderID, rootPath, root, stagedPath, result); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if targetExists {
		if err := s.validateDownloadReplacement(folderID, targetPath, relativePath, root.Remote); err != nil {
			return nil, err
		}
		backupPath := filepath.Join(stagingDirectory, ".local-backup")
		if err := os.Rename(targetPath, backupPath); err != nil {
			return nil, fmt.Errorf("备份本地文件: %w", err)
		}
		if err := os.Rename(stagedPath, targetPath); err != nil {
			if restoreErr := os.Rename(backupPath, targetPath); restoreErr != nil {
				return nil, fmt.Errorf("保存下载项目: %w（恢复本地文件失败: %v）", err, restoreErr)
			}
			return nil, fmt.Errorf("保存下载项目: %w", err)
		}
	} else {
		if _, err := os.Lstat(targetPath); err == nil {
			return nil, errors.New("下载期间本地出现了同名项目")
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("检查下载目标: %w", err)
		}
		if err := os.Rename(stagedPath, targetPath); err != nil {
			return nil, fmt.Errorf("保存下载项目: %w", err)
		}
	}
	committed = true
	// The staged tree (including any local backup) is now either published or
	// no longer needed, so the resumable staging area can be released.
	_ = os.RemoveAll(stagingDirectory)
	_ = os.Remove(filepath.Dir(stagingDirectory))

	if err := s.saveDownloadBaselines(folderID, resolvedRoot, root); err != nil {
		return nil, err
	}
	if err := s.entries.EnsureIndexedDirectories(folderID, root.RelativePath); err != nil {
		return nil, err
	}
	_ = s.folders.SetIndexedAt(folderID, time.Now().UTC().Format(time.RFC3339Nano))
	return result, nil
}

func (s *FolderService) validateDownloadReplacement(
	folderID int64,
	targetPath, relativePath string,
	remote remoteDirectoryEntry,
) error {
	targetInfo, err := os.Lstat(targetPath)
	if err != nil {
		return fmt.Errorf("检查本地文件: %w", err)
	}
	if !targetInfo.Mode().IsRegular() || remote.IsDirectory {
		return errors.New("本地已存在同名项目")
	}
	baseline, found, err := s.entries.EntrySyncBaseline(folderID, relativePath)
	if err != nil {
		return err
	}
	if !found || baseline.ContentHash == "" || remote.ContentHash == "" {
		return errors.New("本地文件与服务端文件存在冲突")
	}
	contentHash, err := hashFile(targetPath)
	if err != nil {
		return fmt.Errorf("校验本地文件: %w", err)
	}
	localChanged := contentHash != baseline.ContentHash
	remoteChanged := remote.ID != baseline.RemoteEntryID ||
		remote.Revision != baseline.RemoteRevision ||
		remote.ContentHash != baseline.ContentHash
	if localChanged || !remoteChanged {
		return errors.New("本地文件与服务端文件存在冲突")
	}
	return nil
}

func resolveDownloadTarget(registeredRoot, resolvedRoot, requestedPath string) (string, string, error) {
	registeredAbs, err := filepath.Abs(registeredRoot)
	if err != nil {
		return "", "", fmt.Errorf("解析根目录: %w", err)
	}
	requestedAbs, err := filepath.Abs(requestedPath)
	if err != nil {
		return "", "", fmt.Errorf("解析下载路径: %w", err)
	}
	requestedAbs = filepath.Clean(requestedAbs)
	var relativePath string
	switch {
	case pathWithinRoot(registeredAbs, requestedAbs):
		relativePath, err = filepath.Rel(registeredAbs, requestedAbs)
	case pathWithinRoot(resolvedRoot, requestedAbs):
		relativePath, err = filepath.Rel(resolvedRoot, requestedAbs)
	default:
		return "", "", errors.New("不能下载到已添加文件夹之外")
	}
	if err != nil || relativePath == "." || relativePath == "" || filepath.IsAbs(relativePath) {
		return "", "", errors.New("下载路径无效")
	}
	targetPath := filepath.Join(resolvedRoot, relativePath)
	if !pathWithinRoot(resolvedRoot, targetPath) {
		return "", "", errors.New("不能下载到已添加文件夹之外")
	}
	if isSyncNestInternalRelativePath(relativePath) {
		return "", "", errors.New("不能下载到 SyncNest 内部目录")
	}

	ancestor := filepath.Dir(targetPath)
	for {
		resolvedAncestor, resolveErr := filepath.EvalSymlinks(ancestor)
		if resolveErr == nil {
			if !pathWithinRoot(resolvedRoot, resolvedAncestor) {
				return "", "", errors.New("不能下载到已添加文件夹之外")
			}
			break
		}
		if !errors.Is(resolveErr, os.ErrNotExist) {
			return "", "", fmt.Errorf("检查下载目录: %w", resolveErr)
		}
		parent := filepath.Dir(ancestor)
		if parent == ancestor {
			return "", "", errors.New("下载目录无效")
		}
		ancestor = parent
	}
	return targetPath, filepath.ToSlash(relativePath), nil
}

func buildDownloadNode(ctx context.Context, remote folderRegistrar, folderID, relativePath string, includeHidden bool) (*downloadNode, error) {
	parentPath := pathpkg.Dir(relativePath)
	if parentPath == "." {
		parentPath = ""
	}
	name := pathpkg.Base(relativePath)
	entries, err := remote.ListDirectory(ctx, folderID, parentPath)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if entry.Name == name {
			return buildDownloadNodeFromEntry(ctx, remote, folderID, relativePath, entry, includeHidden)
		}
	}
	return nil, errors.New("服务器上的项目已不存在")
}

func buildDownloadNodeFromEntry(ctx context.Context, remote folderRegistrar, folderID, relativePath string, entry remoteDirectoryEntry, includeHidden bool) (*downloadNode, error) {
	if entry.Name == "" || entry.Name == "." || entry.Name == ".." || filepath.Base(entry.Name) != entry.Name {
		return nil, errors.New("SyncNest Server 返回了无效的目录条目")
	}
	node := &downloadNode{RelativePath: relativePath, Remote: entry}
	if !entry.IsDirectory {
		if entry.ContentHash == "" || entry.Size < 0 {
			return nil, errors.New("SyncNest Server 返回了无效的文件信息")
		}
		return node, nil
	}
	children, err := remote.ListDirectory(ctx, folderID, relativePath)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]struct{}, len(children))
	for _, child := range children {
		if child.Name == "" || child.Name == "." || child.Name == ".." || filepath.Base(child.Name) != child.Name {
			return nil, errors.New("SyncNest Server 返回了无效的目录条目")
		}
		if _, exists := seen[child.Name]; exists {
			return nil, errors.New("SyncNest Server 返回了重复的目录条目")
		}
		seen[child.Name] = struct{}{}
		if isSyncNestInternalName(child.Name) {
			continue
		}
		if !includeHidden && isHiddenName(child.Name) {
			continue
		}
		childPath := pathpkg.Join(relativePath, child.Name)
		childNode, err := buildDownloadNodeFromEntry(ctx, remote, folderID, childPath, child, includeHidden)
		if err != nil {
			return nil, err
		}
		node.children = append(node.children, childNode)
	}
	return node, nil
}

// downloadStagingDirectory returns the persistent staging area for one
// download target. It is keyed by the target's relative path rather than the
// per-attempt task ID so a paused transfer can resume after a client restart.
func downloadStagingDirectory(internalDirectory, relativePath string) string {
	digest := sha256.Sum256([]byte(filepath.ToSlash(relativePath)))
	return filepath.Join(internalDirectory, "downloads", fmt.Sprintf("%x", digest[:16]))
}

func ensureDownloadParents(rootPath, parentPath string) ([]string, error) {
	relativePath, err := filepath.Rel(rootPath, parentPath)
	if err != nil || relativePath == ".." || strings.HasPrefix(relativePath, ".."+string(filepath.Separator)) {
		return nil, errors.New("下载目录无效")
	}
	created := make([]string, 0)
	current := rootPath
	if relativePath == "." {
		return created, nil
	}
	for _, name := range strings.Split(relativePath, string(filepath.Separator)) {
		current = filepath.Join(current, name)
		info, statErr := os.Lstat(current)
		if statErr == nil {
			if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
				return created, errors.New("下载路径的父项目不是本地文件夹")
			}
			continue
		}
		if !errors.Is(statErr, os.ErrNotExist) {
			return created, fmt.Errorf("检查下载目录: %w", statErr)
		}
		if err := os.Mkdir(current, 0o755); err != nil {
			return created, fmt.Errorf("创建下载目录: %w", err)
		}
		created = append(created, current)
	}
	return created, nil
}

func (s *FolderService) writeDownloadNode(ctx context.Context, remote folderRegistrar, folderID, rootPath string, node *downloadNode, destination string, result *DownloadResult) error {
	if node.Remote.IsDirectory {
		if info, err := os.Lstat(destination); err == nil {
			if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("下载文件夹 %q 与本地项目冲突", node.Remote.Name)
			}
		} else if errors.Is(err, os.ErrNotExist) {
			if err := os.Mkdir(destination, 0o755); err != nil {
				return fmt.Errorf("创建下载文件夹 %q: %w", node.Remote.Name, err)
			}
		} else {
			return fmt.Errorf("检查下载文件夹 %q: %w", node.Remote.Name, err)
		}
		result.Folders++
		for _, child := range node.children {
			if err := s.writeDownloadNode(ctx, remote, folderID, rootPath, child, filepath.Join(destination, child.Remote.Name), result); err != nil {
				return err
			}
		}
		if !node.Remote.ModifiedAt.IsZero() {
			if err := os.Chtimes(destination, node.Remote.ModifiedAt, node.Remote.ModifiedAt); err != nil {
				return fmt.Errorf("设置下载文件夹时间: %w", err)
			}
		}
		return nil
	}

	downloaded, err := s.downloadNodeFile(ctx, remote, folderID, rootPath, node, destination)
	if err != nil {
		return err
	}
	if downloaded.ID != node.Remote.ID || downloaded.Revision != node.Remote.Revision || downloaded.Name != node.Remote.Name || downloaded.Size != node.Remote.Size || downloaded.ContentHash != node.Remote.ContentHash {
		return errors.New("下载期间服务器文件已发生变化，请刷新后重试")
	}
	if !downloaded.ModifiedAt.IsZero() {
		if err := os.Chtimes(destination, downloaded.ModifiedAt, downloaded.ModifiedAt); err != nil {
			return fmt.Errorf("设置下载文件时间: %w", err)
		}
	}
	result.Files++
	result.Bytes += downloaded.Size
	return nil
}

// downloadNodeFile writes one remote file into its staging path, resuming from
// the bytes already present when the file was paused. A stale or corrupt prefix
// is retried once from the beginning so a remote revision change cannot leave a
// mix of versions on disk.
func (s *FolderService) downloadNodeFile(ctx context.Context, remote folderRegistrar, folderID, rootPath string, node *downloadNode, stagingPath string) (remoteDirectoryEntry, error) {
	offset := int64(0)
	if info, err := os.Stat(stagingPath); err == nil {
		if !info.Mode().IsRegular() {
			return remoteDirectoryEntry{}, fmt.Errorf("下载文件 %q 的临时路径不是普通文件", node.Remote.Name)
		}
		offset = info.Size()
	} else if !errors.Is(err, os.ErrNotExist) {
		return remoteDirectoryEntry{}, fmt.Errorf("检查下载断点 %q: %w", node.Remote.Name, err)
	}
	if offset > node.Remote.Size {
		if err := os.Remove(stagingPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return remoteDirectoryEntry{}, fmt.Errorf("清理过期下载断点 %q: %w", node.Remote.Name, err)
		}
		offset = 0
	}

	downloaded, err := s.downloadToStaging(ctx, remote, folderID, rootPath, node, stagingPath, offset)
	if errors.Is(err, errDownloadRestart) && offset > 0 {
		downloaded, err = s.downloadToStaging(ctx, remote, folderID, rootPath, node, stagingPath, 0)
	}
	if err != nil {
		return remoteDirectoryEntry{}, err
	}

	checksum, err := hashFile(stagingPath)
	if err != nil {
		return remoteDirectoryEntry{}, fmt.Errorf("校验下载文件 %q: %w", node.Remote.Name, err)
	}
	if checksum != downloaded.ContentHash {
		if offset == 0 {
			return remoteDirectoryEntry{}, fmt.Errorf("下载文件 %q 校验和不匹配", node.Remote.Name)
		}
		// The stored prefix belonged to an older revision or was corrupt.
		downloaded, err = s.downloadToStaging(ctx, remote, folderID, rootPath, node, stagingPath, 0)
		if err != nil {
			return remoteDirectoryEntry{}, err
		}
		if checksum, err = hashFile(stagingPath); err != nil {
			return remoteDirectoryEntry{}, fmt.Errorf("校验下载文件 %q: %w", node.Remote.Name, err)
		}
		if checksum != downloaded.ContentHash {
			return remoteDirectoryEntry{}, fmt.Errorf("下载文件 %q 校验和不匹配", node.Remote.Name)
		}
	}
	return downloaded, nil
}

func (s *FolderService) downloadToStaging(ctx context.Context, remote folderRegistrar, folderID, rootPath string, node *downloadNode, stagingPath string, offset int64) (remoteDirectoryEntry, error) {
	file, err := os.OpenFile(stagingPath, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return remoteDirectoryEntry{}, fmt.Errorf("创建下载文件 %q: %w", node.Remote.Name, err)
	}
	// Drop any bytes past the resume point so the file is a clean prefix.
	if err := file.Truncate(offset); err != nil {
		_ = file.Close()
		return remoteDirectoryEntry{}, fmt.Errorf("准备下载断点 %q: %w", node.Remote.Name, err)
	}
	if _, err := file.Seek(offset, io.SeekStart); err != nil {
		_ = file.Close()
		return remoteDirectoryEntry{}, fmt.Errorf("定位下载断点 %q: %w", node.Remote.Name, err)
	}
	downloaded, downloadErr := remote.DownloadFile(ctx, folderID, node.RelativePath, file, offset, func(relativePath string, transferred, total int64, bytesPerSecond float64) {
		s.emitTransferProgress("download", rootPath, relativePath, transferred, total, bytesPerSecond)
	}, s.downloadBandwidth)
	closeErr := file.Close()
	if downloadErr != nil {
		return remoteDirectoryEntry{}, downloadErr
	}
	if closeErr != nil {
		return remoteDirectoryEntry{}, fmt.Errorf("保存下载文件 %q: %w", node.Remote.Name, closeErr)
	}
	return downloaded, nil
}

func (s *FolderService) emitTransferProgress(direction, rootPath, relativePath string, transferred, total int64, bytesPerSecond float64) {
	if s.app == nil {
		return
	}
	s.app.Event.Emit(transferProgressEvent, map[string]any{
		"direction":      direction,
		"rootPath":       rootPath,
		"path":           filepath.Join(rootPath, filepath.FromSlash(relativePath)),
		"transferred":    transferred,
		"total":          total,
		"bytesPerSecond": bytesPerSecond,
	})
}

// saveDownloadBaselines records the synchronized baseline for every node the
// download materialized. It only touches the downloaded subtree instead of
// rescanning the whole registered folder.
func (s *FolderService) saveDownloadBaselines(folderID int64, resolvedRoot string, node *downloadNode) error {
	localPath := filepath.Join(resolvedRoot, filepath.FromSlash(node.RelativePath))
	info, err := os.Stat(localPath)
	if err != nil {
		return fmt.Errorf("读取已下载项目: %w", err)
	}
	entryType := "file"
	if node.Remote.IsDirectory {
		entryType = "directory"
	}
	if err := s.entries.SaveDownloadedEntry(
		folderID,
		node.RelativePath,
		entryType,
		node.Remote.ContentHash,
		node.Remote.ID,
		node.Remote.Revision,
		info.Size(),
		info.ModTime().Format(time.RFC3339Nano),
	); err != nil {
		return err
	}
	for _, child := range node.children {
		if err := s.saveDownloadBaselines(folderID, resolvedRoot, child); err != nil {
			return err
		}
	}
	return nil
}

// DeleteEntry permanently deletes a file or child directory inside a registered folder.
func (s *FolderService) DeleteEntry(rootPath, path string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	_, folderID, resolvedRoot, resolvedPath, _, err := s.resolveEntry(rootPath, path)
	if err != nil {
		return err
	}
	if resolvedPath == resolvedRoot {
		return errors.New("不能删除已添加的根目录")
	}
	if err := os.RemoveAll(resolvedPath); err != nil {
		return fmt.Errorf("删除文件: %w", err)
	}
	if err := s.refreshEntryParent(folderID, resolvedRoot, resolvedPath); err != nil {
		return err
	}
	return nil
}

// RenameEntry renames a file or child directory on disk and refreshes its index.
func (s *FolderService) RenameEntry(rootPath, path, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("名称不能为空")
	}
	if name == "." || name == ".." || strings.ContainsAny(name, `/\\`) || strings.ContainsRune(name, 0) {
		return errors.New("名称不能包含路径分隔符")
	}
	if len([]rune(name)) > 255 {
		return errors.New("名称不能超过 255 个字符")
	}

	_, folderID, resolvedRoot, resolvedPath, sourceInfo, err := s.resolveEntry(rootPath, path)
	if err != nil {
		return err
	}
	if resolvedPath == resolvedRoot {
		return errors.New("不能重命名已添加的根目录")
	}
	if filepath.Base(resolvedPath) == name {
		return nil
	}

	targetPath := filepath.Join(filepath.Dir(resolvedPath), name)
	if targetInfo, err := os.Lstat(targetPath); err == nil {
		if !os.SameFile(sourceInfo, targetInfo) {
			return fmt.Errorf("同名项目 %q 已存在", name)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("检查新名称: %w", err)
	}

	if err := os.Rename(resolvedPath, targetPath); err != nil {
		return fmt.Errorf("重命名项目: %w", err)
	}
	refreshIndex := func() error {
		if err := s.refreshParents(folderID, resolvedRoot, filepath.Dir(resolvedPath), filepath.Dir(targetPath)); err != nil {
			return err
		}
		return s.refreshSubtrees(folderID, resolvedRoot, []string{targetPath})
	}
	if err := refreshIndex(); err != nil {
		if rollbackErr := os.Rename(targetPath, resolvedPath); rollbackErr != nil {
			return fmt.Errorf("更新索引失败: %v; 回滚名称失败: %w", err, rollbackErr)
		}
		_ = refreshIndex()
		return fmt.Errorf("更新索引失败，名称已回滚: %w", err)
	}
	return nil
}

// MoveEntry moves a file or child directory into another directory in the same registered root.
func (s *FolderService) MoveEntry(rootPath, sourcePath, destinationDirectoryPath string) (*MoveEntryResult, error) {
	return s.MoveEntries(rootPath, []string{sourcePath}, destinationDirectoryPath)
}

// MoveEntries moves files or child directories as one prevalidated operation.
func (s *FolderService) MoveEntries(rootPath string, sourcePaths []string, destinationDirectoryPath string) (*MoveEntryResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	folderID, resolvedRoot, moves, conflict, err := s.prepareEntryTransfer(rootPath, sourcePaths, destinationDirectoryPath)
	if err != nil {
		return nil, err
	}
	if conflict != nil {
		return conflict, nil
	}

	moved := make([]entryTransfer, 0, len(moves))
	rollback := func() error {
		var rollbackErrors []string
		for index := len(moved) - 1; index >= 0; index-- {
			item := moved[index]
			if err := os.Rename(item.target, item.source); err != nil {
				rollbackErrors = append(rollbackErrors, err.Error())
			}
		}
		if len(rollbackErrors) > 0 {
			return errors.New(strings.Join(rollbackErrors, "; "))
		}
		return nil
	}
	for _, item := range moves {
		if err := os.Rename(item.source, item.target); err != nil {
			if rollbackErr := rollback(); rollbackErr != nil {
				return nil, fmt.Errorf("移动文件: %v; 回滚失败: %w", err, rollbackErr)
			}
			return nil, fmt.Errorf("移动文件: %w", err)
		}
		moved = append(moved, item)
	}
	parents := make([]string, 0, len(moves))
	targets := make([]string, 0, len(moves))
	for _, item := range moves {
		parents = append(parents, filepath.Dir(item.source), filepath.Dir(item.target))
		targets = append(targets, item.target)
	}
	refreshIndex := func() error {
		if err := s.refreshParents(folderID, resolvedRoot, parents...); err != nil {
			return err
		}
		return s.refreshSubtrees(folderID, resolvedRoot, targets)
	}
	if err := refreshIndex(); err != nil {
		if rollbackErr := rollback(); rollbackErr != nil {
			return nil, fmt.Errorf("更新索引失败: %v; 回滚失败: %w", err, rollbackErr)
		}
		_ = refreshIndex()
		return nil, fmt.Errorf("更新索引失败，移动已回滚: %w", err)
	}
	return &MoveEntryResult{Moved: true}, nil
}

// CopyEntries copies files or child directories as one prevalidated operation.
func (s *FolderService) CopyEntries(rootPath string, sourcePaths []string, destinationDirectoryPath string, overwrite bool) (*MoveEntryResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	folderID, resolvedRoot, copies, conflict, err := s.prepareEntryTransfer(rootPath, sourcePaths, destinationDirectoryPath)
	if err != nil {
		return nil, err
	}
	if conflict != nil && !overwrite {
		return conflict, nil
	}
	if overwrite {
		if conflict != nil && !conflict.Overwritable {
			return nil, errors.New("只能覆盖同名普通文件")
		}
		return s.overwriteEntries(folderID, resolvedRoot, copies, copyEntry, "复制")
	}

	return s.copyEntries(folderID, resolvedRoot, copies, copyEntry, "复制")
}

// ImportEntries copies externally selected files or directories into a registered directory.
func (s *FolderService) ImportEntries(rootPath string, sourcePaths []string, destinationDirectoryPath string, overwrite bool) (*MoveEntryResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	folderID, resolvedRoot, imports, conflict, err := s.prepareEntryImport(rootPath, sourcePaths, destinationDirectoryPath)
	if err != nil {
		return nil, err
	}
	if conflict != nil && !overwrite {
		return conflict, nil
	}
	if overwrite {
		if conflict != nil && !conflict.Overwritable {
			return nil, errors.New("只能覆盖同名普通文件")
		}
		return s.overwriteEntries(folderID, resolvedRoot, imports, copyImportedEntry, "导入")
	}

	return s.copyEntries(folderID, resolvedRoot, imports, copyImportedEntry, "导入")
}

func (s *FolderService) copyEntries(
	folderID int64,
	resolvedRoot string,
	transfers []entryTransfer,
	copyFile func(string, string) error,
	operation string,
) (*MoveEntryResult, error) {
	copied := make([]entryTransfer, 0, len(transfers))
	cleanup := func() {
		for index := len(copied) - 1; index >= 0; index-- {
			_ = os.RemoveAll(copied[index].target)
		}
	}
	for _, item := range transfers {
		if err := copyFile(item.source, item.target); err != nil {
			_ = os.RemoveAll(item.target)
			cleanup()
			return nil, fmt.Errorf("%s文件: %w", operation, err)
		}
		copied = append(copied, item)
	}
	targets := make([]string, 0, len(copied))
	for _, item := range copied {
		targets = append(targets, item.target)
	}
	if err := s.refreshSubtrees(folderID, resolvedRoot, targets); err != nil {
		cleanup()
		_ = s.refreshSubtrees(folderID, resolvedRoot, targets)
		return nil, fmt.Errorf("更新索引失败，%s内容已清理: %w", operation, err)
	}
	return &MoveEntryResult{Moved: true}, nil
}

type overwrittenEntry struct {
	target    string
	backup    string
	hadBackup bool
}

func (s *FolderService) overwriteEntries(
	folderID int64,
	resolvedRoot string,
	transfers []entryTransfer,
	copyFile func(string, string) error,
	operation string,
) (*MoveEntryResult, error) {
	if len(transfers) == 0 {
		return nil, errors.New("请选择要操作的文件")
	}
	destinationPath := filepath.Dir(transfers[0].target)
	for _, item := range transfers {
		sourceInfo, err := os.Lstat(item.source)
		if err != nil {
			return nil, fmt.Errorf("读取源文件: %w", err)
		}
		if !sourceInfo.Mode().IsRegular() || filepath.Dir(item.target) != destinationPath {
			return nil, errors.New("只能覆盖同名普通文件")
		}
		if targetInfo, err := os.Lstat(item.target); err == nil {
			if !targetInfo.Mode().IsRegular() {
				return nil, errors.New("只能覆盖同名普通文件")
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("检查目标文件: %w", err)
		}
	}

	workPath, err := os.MkdirTemp(destinationPath, ".syncnest-overwrite-")
	if err != nil {
		return nil, fmt.Errorf("准备覆盖文件: %w", err)
	}
	defer os.RemoveAll(workPath)

	stagedPaths := make([]string, len(transfers))
	for index, item := range transfers {
		stagedPaths[index] = filepath.Join(workPath, fmt.Sprintf("new-%d", index))
		if err := copyFile(item.source, stagedPaths[index]); err != nil {
			return nil, fmt.Errorf("准备%s文件: %w", operation, err)
		}
	}

	installed := make([]overwrittenEntry, 0, len(transfers))
	rollback := func() error {
		var rollbackErrors []string
		for index := len(installed) - 1; index >= 0; index-- {
			item := installed[index]
			if err := os.Remove(item.target); err != nil && !errors.Is(err, os.ErrNotExist) {
				rollbackErrors = append(rollbackErrors, err.Error())
				continue
			}
			if item.hadBackup {
				if err := os.Rename(item.backup, item.target); err != nil {
					rollbackErrors = append(rollbackErrors, err.Error())
				}
			}
		}
		if len(rollbackErrors) > 0 {
			return errors.New(strings.Join(rollbackErrors, "; "))
		}
		return nil
	}

	for index, item := range transfers {
		installedItem := overwrittenEntry{
			target: item.target,
			backup: filepath.Join(workPath, fmt.Sprintf("old-%d", index)),
		}
		if targetInfo, err := os.Lstat(item.target); err == nil {
			if !targetInfo.Mode().IsRegular() {
				if rollbackErr := rollback(); rollbackErr != nil {
					return nil, fmt.Errorf("目标项目已发生变化; 回滚失败: %w", rollbackErr)
				}
				return nil, errors.New("目标项目已发生变化，请重新复制")
			}
			if err := os.Rename(item.target, installedItem.backup); err != nil {
				if rollbackErr := rollback(); rollbackErr != nil {
					return nil, fmt.Errorf("备份旧文件: %v; 回滚失败: %w", err, rollbackErr)
				}
				return nil, fmt.Errorf("备份旧文件: %w", err)
			}
			installedItem.hadBackup = true
		} else if !errors.Is(err, os.ErrNotExist) {
			if rollbackErr := rollback(); rollbackErr != nil {
				return nil, fmt.Errorf("检查目标文件: %v; 回滚失败: %w", err, rollbackErr)
			}
			return nil, fmt.Errorf("检查目标文件: %w", err)
		}

		installed = append(installed, installedItem)
		if err := os.Rename(stagedPaths[index], item.target); err != nil {
			if rollbackErr := rollback(); rollbackErr != nil {
				return nil, fmt.Errorf("替换文件: %v; 回滚失败: %w", err, rollbackErr)
			}
			return nil, fmt.Errorf("替换文件: %w", err)
		}
	}

	refreshDestination := func() error {
		items, err := os.ReadDir(destinationPath)
		if err != nil {
			return err
		}
		workName := filepath.Base(workPath)
		visibleItems := make([]os.DirEntry, 0, len(items)-1)
		for _, item := range items {
			if item.Name() != workName {
				visibleItems = append(visibleItems, item)
			}
		}
		return s.refreshDirectory(folderID, resolvedRoot, destinationPath, visibleItems)
	}
	if err := refreshDestination(); err != nil {
		if rollbackErr := rollback(); rollbackErr != nil {
			return nil, fmt.Errorf("更新索引失败: %v; 回滚失败: %w", err, rollbackErr)
		}
		_ = refreshDestination()
		return nil, fmt.Errorf("更新索引失败，覆盖已回滚: %w", err)
	}
	return &MoveEntryResult{Moved: true}, nil
}

// DropEntries moves entries already inside the registered root and imports
// entries originating elsewhere on the local filesystem.
func (s *FolderService) DropEntries(rootPath string, sourcePaths []string, destinationDirectoryPath string, overwrite bool) (*MoveEntryResult, error) {
	if len(sourcePaths) == 0 {
		return nil, errors.New("拖放内容中没有文件")
	}

	s.mu.Lock()
	internal := true
	for _, sourcePath := range sourcePaths {
		_, _, resolvedRoot, resolvedPath, _, err := s.resolveEntry(rootPath, sourcePath)
		if err != nil || resolvedPath == resolvedRoot {
			internal = false
			break
		}
	}
	s.mu.Unlock()

	if internal {
		if overwrite {
			return nil, errors.New("移动文件时不能覆盖同名项目")
		}
		return s.MoveEntries(rootPath, sourcePaths, destinationDirectoryPath)
	}
	return s.ImportEntries(rootPath, sourcePaths, destinationDirectoryPath, overwrite)
}

func (s *FolderService) prepareEntryImport(rootPath string, sourcePaths []string, destinationDirectoryPath string) (int64, string, []entryTransfer, *MoveEntryResult, error) {
	if len(sourcePaths) == 0 {
		return 0, "", nil, nil, errors.New("剪贴板或拖放内容中没有文件")
	}
	_, folderID, resolvedRoot, resolvedDestination, destinationInfo, err := s.resolveEntry(rootPath, destinationDirectoryPath)
	if err != nil {
		return 0, "", nil, nil, err
	}
	if !destinationInfo.IsDir() {
		return 0, "", nil, nil, errors.New("目标位置不是文件夹")
	}

	transfers := make([]entryTransfer, 0, len(sourcePaths))
	seenSources := make(map[string]struct{}, len(sourcePaths))
	seenTargets := make(map[string]struct{}, len(sourcePaths))
	conflictSet := make(map[string]struct{})
	conflicts := make([]string, 0)
	overwritable := true
	addConflict := func(name string) {
		if _, exists := conflictSet[name]; exists {
			return
		}
		conflictSet[name] = struct{}{}
		conflicts = append(conflicts, name)
	}

	for _, sourcePath := range sourcePaths {
		absoluteSource, err := filepath.Abs(sourcePath)
		if err != nil {
			return 0, "", nil, nil, fmt.Errorf("解析导入路径: %w", err)
		}
		absoluteSource = filepath.Clean(absoluteSource)
		resolvedParent, err := filepath.EvalSymlinks(filepath.Dir(absoluteSource))
		if err != nil {
			return 0, "", nil, nil, fmt.Errorf("读取导入文件目录: %w", err)
		}
		resolvedSource := filepath.Join(resolvedParent, filepath.Base(absoluteSource))
		info, err := os.Lstat(resolvedSource)
		if err != nil {
			return 0, "", nil, nil, fmt.Errorf("读取导入文件: %w", err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return 0, "", nil, nil, fmt.Errorf("不支持导入符号链接 %q", info.Name())
		}
		if !info.Mode().IsRegular() {
			overwritable = false
		}
		if info.IsDir() && pathWithinRoot(resolvedSource, resolvedDestination) {
			return 0, "", nil, nil, errors.New("不能将文件夹导入自身或其子目录")
		}
		if err := validateImportEntry(resolvedSource); err != nil {
			return 0, "", nil, nil, err
		}
		if _, exists := seenSources[resolvedSource]; exists {
			continue
		}
		seenSources[resolvedSource] = struct{}{}

		targetPath := filepath.Join(resolvedDestination, filepath.Base(absoluteSource))
		if _, exists := seenTargets[targetPath]; exists {
			addConflict(filepath.Base(targetPath))
			overwritable = false
		}
		seenTargets[targetPath] = struct{}{}
		if targetInfo, err := os.Lstat(targetPath); err == nil {
			addConflict(filepath.Base(targetPath))
			if !targetInfo.Mode().IsRegular() {
				overwritable = false
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return 0, "", nil, nil, fmt.Errorf("检查目标位置: %w", err)
		}
		transfers = append(transfers, entryTransfer{source: resolvedSource, target: targetPath})
	}

	if len(conflicts) > 0 {
		sort.Strings(conflicts)
		return folderID, resolvedRoot, transfers, &MoveEntryResult{
			Conflict:      true,
			Overwritable:  overwritable,
			ExistingName:  conflicts[0],
			ExistingNames: conflicts,
		}, nil
	}
	return folderID, resolvedRoot, transfers, nil, nil
}

func validateImportEntry(sourcePath string) error {
	return filepath.WalkDir(sourcePath, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return fmt.Errorf("读取导入内容: %w", walkErr)
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("不支持导入符号链接 %q", entry.Name())
		}
		info, err := entry.Info()
		if err != nil {
			return fmt.Errorf("读取导入内容: %w", err)
		}
		if !info.IsDir() && !info.Mode().IsRegular() {
			return fmt.Errorf("不支持导入特殊文件 %q", entry.Name())
		}
		return nil
	})
}

// SetClipboardFiles exposes registered local entries to the operating system
// as files, allowing them to be pasted into Finder or another file manager.
func (s *FolderService) SetClipboardFiles(rootPath string, paths []string) error {
	resolvedPaths, err := s.resolveExportPaths(rootPath, paths)
	if err != nil {
		return err
	}

	return s.writeClipboardFiles(resolvedPaths)
}

func (s *FolderService) StartFileDrag(rootPath string, paths []string) error {
	resolvedPaths, err := s.resolveExportPaths(rootPath, paths)
	if err != nil {
		return err
	}
	return s.startFileDrag(resolvedPaths)
}

func (s *FolderService) resolveExportPaths(rootPath string, paths []string) ([]string, error) {
	if len(paths) == 0 {
		return nil, errors.New("请选择要操作的项目")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	resolved := make([]string, 0, len(paths))
	seen := make(map[string]struct{}, len(paths))
	for _, path := range paths {
		_, _, resolvedRoot, resolvedPath, info, err := s.resolveEntry(rootPath, path)
		if err != nil {
			return nil, err
		}
		if resolvedPath == resolvedRoot {
			return nil, errors.New("不能操作已添加的根目录")
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("不支持操作符号链接 %q", info.Name())
		}
		if _, exists := seen[resolvedPath]; exists {
			continue
		}
		seen[resolvedPath] = struct{}{}
		resolved = append(resolved, resolvedPath)
	}
	return resolved, nil
}

func (s *FolderService) prepareEntryTransfer(rootPath string, sourcePaths []string, destinationDirectoryPath string) (int64, string, []entryTransfer, *MoveEntryResult, error) {
	if len(sourcePaths) == 0 {
		return 0, "", nil, nil, errors.New("请选择要操作的项目")
	}
	_, folderID, resolvedRoot, resolvedDestination, destinationInfo, err := s.resolveEntry(rootPath, destinationDirectoryPath)
	if err != nil {
		return 0, "", nil, nil, err
	}
	if !destinationInfo.IsDir() {
		return 0, "", nil, nil, errors.New("目标位置不是文件夹")
	}

	transfers := make([]entryTransfer, 0, len(sourcePaths))
	seenSources := make(map[string]struct{}, len(sourcePaths))
	seenTargets := make(map[string]struct{}, len(sourcePaths))
	conflictSet := make(map[string]struct{})
	conflicts := make([]string, 0)
	overwritable := true
	addConflict := func(name string) {
		if _, exists := conflictSet[name]; exists {
			return
		}
		conflictSet[name] = struct{}{}
		conflicts = append(conflicts, name)
	}

	for _, sourcePath := range sourcePaths {
		_, sourceFolderID, sourceRoot, resolvedSource, sourceInfo, err := s.resolveEntry(rootPath, sourcePath)
		if err != nil {
			return 0, "", nil, nil, err
		}
		if sourceFolderID != folderID || sourceRoot != resolvedRoot {
			return 0, "", nil, nil, errors.New("不能操作其他已添加目录中的项目")
		}
		if resolvedSource == resolvedRoot {
			return 0, "", nil, nil, errors.New("不能操作已添加的根目录")
		}
		if sourceInfo.IsDir() && pathWithinRoot(resolvedSource, resolvedDestination) {
			return 0, "", nil, nil, errors.New("不能将文件夹放入自身或其子目录")
		}
		if !sourceInfo.Mode().IsRegular() {
			overwritable = false
		}
		if _, exists := seenSources[resolvedSource]; exists {
			continue
		}
		seenSources[resolvedSource] = struct{}{}

		targetPath := filepath.Join(resolvedDestination, filepath.Base(resolvedSource))
		if _, exists := seenTargets[targetPath]; exists {
			addConflict(filepath.Base(targetPath))
			overwritable = false
		}
		seenTargets[targetPath] = struct{}{}
		if targetInfo, err := os.Lstat(targetPath); err == nil {
			addConflict(filepath.Base(targetPath))
			if !targetInfo.Mode().IsRegular() {
				overwritable = false
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return 0, "", nil, nil, fmt.Errorf("检查目标位置: %w", err)
		}
		transfers = append(transfers, entryTransfer{source: resolvedSource, target: targetPath})
	}

	if len(conflicts) > 0 {
		sort.Strings(conflicts)
		return folderID, resolvedRoot, transfers, &MoveEntryResult{
			Conflict:      true,
			Overwritable:  overwritable,
			ExistingName:  conflicts[0],
			ExistingNames: conflicts,
		}, nil
	}
	return folderID, resolvedRoot, transfers, nil, nil
}

func copyEntry(sourcePath, targetPath string) error {
	return copyEntryWithSymlinks(sourcePath, targetPath, true)
}

func copyImportedEntry(sourcePath, targetPath string) error {
	return copyEntryWithSymlinks(sourcePath, targetPath, false)
}

func copyEntryWithSymlinks(sourcePath, targetPath string, preserveSymlinks bool) error {
	info, err := os.Lstat(sourcePath)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		if !preserveSymlinks {
			return fmt.Errorf("不支持导入符号链接 %q", info.Name())
		}
		linkTarget, err := os.Readlink(sourcePath)
		if err != nil {
			return err
		}
		return os.Symlink(linkTarget, targetPath)
	}
	if info.IsDir() {
		if err := os.Mkdir(targetPath, info.Mode().Perm()); err != nil {
			return err
		}
		entries, err := os.ReadDir(sourcePath)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if err := copyEntryWithSymlinks(filepath.Join(sourcePath, entry.Name()), filepath.Join(targetPath, entry.Name()), preserveSymlinks); err != nil {
				return err
			}
		}
		return os.Chtimes(targetPath, info.ModTime(), info.ModTime())
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("不支持复制特殊文件 %q", info.Name())
	}

	source, err := os.Open(sourcePath)
	if err != nil {
		return err
	}
	defer source.Close()
	target, err := os.OpenFile(targetPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, info.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(target, source); err != nil {
		target.Close()
		return err
	}
	if err := target.Close(); err != nil {
		return err
	}
	return os.Chtimes(targetPath, info.ModTime(), info.ModTime())
}

func (s *FolderService) resolveEntry(rootPath, path string) (Folder, int64, string, string, os.FileInfo, error) {
	registeredFolder, folderID, err := s.folders.FindFolder(filepath.Clean(rootPath))
	if errors.Is(err, os.ErrNotExist) {
		return Folder{}, 0, "", "", nil, errors.New("该文件夹尚未添加")
	}
	if err != nil {
		return Folder{}, 0, "", "", nil, err
	}
	resolvedRoot, err := filepath.EvalSymlinks(registeredFolder.Path)
	if err != nil {
		return Folder{}, 0, "", "", nil, fmt.Errorf("读取根文件夹: %w", err)
	}
	absolutePath, err := filepath.Abs(path)
	if err != nil {
		return Folder{}, 0, "", "", nil, fmt.Errorf("解析文件路径: %w", err)
	}
	absolutePath = filepath.Clean(absolutePath)
	if absolutePath == filepath.Clean(registeredFolder.Path) || absolutePath == filepath.Clean(resolvedRoot) {
		info, err := os.Lstat(resolvedRoot)
		if err != nil {
			return Folder{}, 0, "", "", nil, fmt.Errorf("读取文件: %w", err)
		}
		return registeredFolder, folderID, resolvedRoot, resolvedRoot, info, nil
	}
	resolvedParent, err := filepath.EvalSymlinks(filepath.Dir(absolutePath))
	if err != nil {
		return Folder{}, 0, "", "", nil, fmt.Errorf("读取文件目录: %w", err)
	}
	if !pathWithinRoot(resolvedRoot, resolvedParent) {
		return Folder{}, 0, "", "", nil, errors.New("不能操作已添加文件夹之外的路径")
	}
	resolvedPath := filepath.Join(resolvedParent, filepath.Base(absolutePath))
	info, err := os.Lstat(resolvedPath)
	if err != nil {
		return Folder{}, 0, "", "", nil, fmt.Errorf("读取文件: %w", err)
	}
	return registeredFolder, folderID, resolvedRoot, resolvedPath, info, nil
}

func (s *FolderService) refreshEntryParent(folderID int64, resolvedRoot, resolvedPath string) error {
	parentPath := filepath.Dir(resolvedPath)
	items, err := os.ReadDir(parentPath)
	if err != nil {
		return fmt.Errorf("读取文件目录: %w", err)
	}
	return s.refreshDirectory(folderID, resolvedRoot, parentPath, items)
}

func hashFile(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("读取文件哈希: %w", err)
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", fmt.Errorf("计算文件哈希: %w", err)
	}
	return fmt.Sprintf("%x", hash.Sum(nil)), nil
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

// MountFolder associates an existing server folder with a local directory on this device.
func (s *FolderService) MountFolder(remoteFolderID string) (*Folder, error) {
	path, err := s.app.Dialog.OpenFile().
		SetTitle("关联同步文件夹").
		SetMessage("选择用于同步该文件夹的本地目录").
		SetButtonText("关联").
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
	return s.mountFolder(remoteFolderID, path)
}

func (s *FolderService) mountFolder(remoteFolderID, path string) (*Folder, error) {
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
	if existing, _, err := s.folders.FindFolder(absPath); err == nil && existing.RemoteFolderID != remoteFolderID {
		return nil, errors.New("该本地文件夹已关联到其他同步文件夹")
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}

	folder, folderID, err := s.folders.MountFolder(remoteFolderID, absPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil, errors.New("同步文件夹不存在")
	}
	if err != nil {
		return nil, err
	}
	if err := s.replaceFolderIndex(folderID, resolvedPath); err != nil {
		_ = s.detachFolder(folderID)
		return nil, err
	}
	if s.watcher != nil {
		_ = s.watcher.addRoot(folderID, folder.Path, resolvedPath)
	}
	folder.Available = true
	return &folder, nil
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

	if folder, folderID, err := s.folders.FindFolder(absPath); err == nil {
		if err := s.replaceFolderIndex(folderID, resolvedPath); err != nil {
			return nil, err
		}
		if s.watcher != nil {
			_ = s.watcher.addRoot(folderID, folder.Path, resolvedPath)
		}
		folder.Available = true
		return &folder, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}

	folder := Folder{
		Name:    filepath.Base(absPath),
		Path:    absPath,
		AddedAt: time.Now().Format(time.RFC3339),
	}
	if s.remote != nil {
		remoteFolder, err := s.remote.AddFolder(context.Background(), folder.Name, info.ModTime())
		if err != nil {
			return nil, err
		}
		folder.RemoteFolderID = remoteFolder.ID
		folder.RemoteRevision = remoteFolder.Revision
		folder.RemoteModifiedAt = remoteFolder.ModifiedAt.Format(time.RFC3339Nano)
	}
	folderID, err := s.folders.UpsertFolder(folder)
	if err != nil {
		return nil, err
	}
	if err := s.replaceFolderIndex(folderID, resolvedPath); err != nil {
		if rollbackErr := s.folders.DeleteFolder(folderID); rollbackErr != nil {
			return nil, fmt.Errorf("%v; %w", err, rollbackErr)
		}
		return nil, err
	}
	if s.watcher != nil {
		_ = s.watcher.addRoot(folderID, folder.Path, resolvedPath)
	}
	folder.Available = true
	return &folder, nil
}

func pathWithinRoot(root, path string) bool {
	relative, err := filepath.Rel(filepath.Clean(root), filepath.Clean(path))
	if err != nil {
		return false
	}
	return relative == "." || (relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)))
}
