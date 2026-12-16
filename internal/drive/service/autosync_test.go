package service

import (
	"crypto/sha256"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAutoSyncCycleReportsWaitingForServer(t *testing.T) {
	tempDir := t.TempDir()
	service := newTestFolderService(t, tempDir)

	status, err := service.SyncNow()
	if err != nil {
		t.Fatalf("sync now: %v", err)
	}
	if status.State != syncStateIdle || status.Message != "等待服务器" {
		t.Fatalf("status = %#v, want idle 等待服务器", status)
	}
	if stored := service.GetSyncStatus(); stored.Message != "等待服务器" {
		t.Fatalf("stored status = %#v, want 等待服务器", stored)
	}
}

func TestAutoSyncCycleReportsWaitingForMountedFolders(t *testing.T) {
	tempDir := t.TempDir()
	service := newTestFolderService(t, tempDir)
	service.remote = &recordingFolderRegistrar{remoteID: "remote-root"}

	status, err := service.SyncNow()
	if err != nil {
		t.Fatalf("sync now: %v", err)
	}
	if status.State != syncStateIdle || status.Message != "等待关联文件夹" {
		t.Fatalf("status = %#v, want idle 等待关联文件夹", status)
	}
}

func TestAutoSyncCycleTreatsLoggedOutServerAsWaiting(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	if err := os.Mkdir(rootPath, 0o755); err != nil {
		t.Fatal(err)
	}
	remote := &recordingFolderRegistrar{remoteID: "remote-root"}
	service := newTestFolderService(t, tempDir)
	service.remote = remote
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	// Simulate a desktop that lost its session after the folder was mounted.
	remote.err = errNotAuthenticated

	status, err := service.SyncNow()
	if err != nil {
		t.Fatalf("sync now: %v", err)
	}
	if status.State != syncStateIdle || status.Message != "等待服务器" || status.Error != "" {
		t.Fatalf("status = %#v, want idle 等待服务器 without error", status)
	}
}

func TestAutoSyncCycleDownloadsRemoteCreatedFile(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	if err := os.Mkdir(rootPath, 0o755); err != nil {
		t.Fatal(err)
	}
	contents := []byte("remote file contents")
	remote := &recordingFolderRegistrar{
		remoteID: "remote-root",
		directoryEntriesByPath: map[string][]remoteDirectoryEntry{
			"": {{
				ID: "entry-9", Name: "new.txt", Revision: 1,
				Size: int64(len(contents)), ContentHash: fmt.Sprintf("%x", sha256.Sum256(contents)),
			}},
		},
		downloadContents: map[string][]byte{"new.txt": contents},
		entryChanges: []remoteEntryChange{{
			Sequence: 5, EntryID: "entry-9", RelativePath: "new.txt",
			Kind: "created", EntryKind: "file", Revision: 1,
		}},
	}
	service := newTestFolderService(t, tempDir)
	service.remote = remote
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}

	status, err := service.SyncNow()
	if err != nil {
		t.Fatalf("sync now: %v", err)
	}
	if status.State != syncStateIdle {
		t.Fatalf("status state = %q (message %q, error %q), want idle", status.State, status.Message, status.Error)
	}
	if status.Changed == 0 {
		t.Fatalf("status changed = 0, want at least one applied change")
	}
	downloads := remote.downloads
	if len(downloads) != 1 || downloads[0] != "new.txt" {
		t.Fatalf("downloads = %#v, want [new.txt]", downloads)
	}
	got, err := os.ReadFile(filepath.Join(rootPath, "new.txt"))
	if err != nil {
		t.Fatalf("read downloaded file: %v", err)
	}
	if string(got) != string(contents) {
		t.Fatalf("downloaded contents = %q, want %q", got, contents)
	}
	if cursor := storedRemoteChangeCursor(t, service, "remote-root"); cursor != 5 {
		t.Fatalf("remote change cursor = %d, want 5", cursor)
	}
	var syncStatus, contentHash string
	if err := testStoreDB(t, service).QueryRow(
		`SELECT sync_status, content_hash FROM file_entries
		 WHERE relative_path = 'new.txt' AND deleted_at IS NULL`,
	).Scan(&syncStatus, &contentHash); err != nil {
		t.Fatalf("read entry baseline: %v", err)
	}
	if syncStatus != "synced" {
		t.Fatalf("entry sync status = %q, want synced", syncStatus)
	}
	if want := fmt.Sprintf("%x", sha256.Sum256(contents)); contentHash != want {
		t.Fatalf("entry content hash = %q, want %q", contentHash, want)
	}
}

func TestAutoSyncCycleUploadsPendingLocalFile(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	filePath := filepath.Join(rootPath, "draft.txt")
	contents := []byte("local draft")
	if err := os.Mkdir(rootPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filePath, contents, 0o600); err != nil {
		t.Fatal(err)
	}
	remote := &recordingFolderRegistrar{
		remoteID: "remote-root",
		uploadResult: &UploadResult{
			Files: 1,
			Bytes: int64(len(contents)),
			Synced: []syncedUploadEntry{{
				RelativePath: "draft.txt",
				Remote: remoteDirectoryEntry{
					ID: "remote-draft", Name: "draft.txt", Revision: 1,
					ContentHash: fmt.Sprintf("%x", sha256.Sum256(contents)),
				},
			}},
		},
	}
	service := newTestFolderService(t, tempDir)
	service.remote = remote
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}

	status, err := service.SyncNow()
	if err != nil {
		t.Fatalf("sync now: %v", err)
	}
	if status.State != syncStateIdle {
		t.Fatalf("status state = %q (message %q, error %q), want idle", status.State, status.Message, status.Error)
	}
	resolvedFilePath, err := filepath.EvalSymlinks(filePath)
	if err != nil {
		t.Fatalf("resolve file path: %v", err)
	}
	if len(remote.uploads) != 1 || remote.uploads[0] != resolvedFilePath {
		t.Fatalf("uploads = %#v, want [%s]", remote.uploads, resolvedFilePath)
	}
	if status.Changed == 0 {
		t.Fatalf("status changed = 0, want at least one uploaded entry")
	}
	var syncStatus string
	if err := testStoreDB(t, service).QueryRow(
		`SELECT sync_status FROM file_entries WHERE relative_path = 'draft.txt' AND deleted_at IS NULL`,
	).Scan(&syncStatus); err != nil {
		t.Fatalf("read entry status: %v", err)
	}
	if syncStatus != "synced" {
		t.Fatalf("entry sync status = %q after upload, want synced", syncStatus)
	}
}

func TestAutoSyncCycleReportsDeletedRemoteFile(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	filePath := filepath.Join(rootPath, "notes.txt")
	contents := []byte("same content")
	if err := os.Mkdir(rootPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filePath, contents, 0o600); err != nil {
		t.Fatal(err)
	}
	remote := &recordingFolderRegistrar{
		remoteID: "remote-root",
		directoryEntries: []remoteDirectoryEntry{{
			ID: "entry-1", Name: "notes.txt", Revision: 3,
			ContentHash: fmt.Sprintf("%x", sha256.Sum256(contents)),
		}},
	}
	service := newTestFolderService(t, tempDir)
	service.remote = remote
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	if _, err := service.ListDirectory(rootPath, rootPath); err != nil {
		t.Fatalf("establish baseline: %v", err)
	}

	remote.directoryEntries = nil
	remote.entryChanges = []remoteEntryChange{{
		Sequence: 8, EntryID: "entry-1", RelativePath: "notes.txt",
		Kind: "deleted", EntryKind: "file", Revision: 3,
	}}
	status, err := service.SyncNow()
	if err != nil {
		t.Fatalf("sync now: %v", err)
	}
	if status.State != syncStateIdle {
		t.Fatalf("status state = %q (message %q, error %q), want idle", status.State, status.Message, status.Error)
	}
	if _, err := os.Stat(filePath); !os.IsNotExist(err) {
		t.Fatalf("deleted file stat error = %v, want not exist", err)
	}
	if cursor := storedRemoteChangeCursor(t, service, "remote-root"); cursor != 8 {
		t.Fatalf("remote change cursor = %d, want 8", cursor)
	}
}

func TestAutoSyncCycleAppliesRemoteMove(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	oldPath := filepath.Join(rootPath, "old.txt")
	contents := []byte("same content")
	if err := os.Mkdir(rootPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(oldPath, contents, 0o600); err != nil {
		t.Fatal(err)
	}
	remote := &recordingFolderRegistrar{
		remoteID: "remote-root",
		directoryEntries: []remoteDirectoryEntry{{
			ID: "entry-1", Name: "old.txt", Revision: 3,
			ContentHash: fmt.Sprintf("%x", sha256.Sum256(contents)),
		}},
	}
	service := newTestFolderService(t, tempDir)
	service.remote = remote
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	if _, err := service.ListDirectory(rootPath, rootPath); err != nil {
		t.Fatalf("establish baseline: %v", err)
	}

	remote.directoryEntries = nil
	remote.entryChanges = []remoteEntryChange{{
		Sequence: 9, EntryID: "entry-1", RelativePath: "folder/renamed.txt",
		PreviousRelativePath: "old.txt", Kind: "moved", EntryKind: "file", Revision: 4,
	}}
	status, err := service.SyncNow()
	if err != nil {
		t.Fatalf("sync now: %v", err)
	}
	if status.State != syncStateIdle || status.Changed == 0 {
		t.Fatalf("status = %#v, want idle with applied change", status)
	}
	if _, err := os.Stat(oldPath); !os.IsNotExist(err) {
		t.Fatalf("old path stat error = %v, want not exist", err)
	}
	moved, err := os.ReadFile(filepath.Join(rootPath, "folder", "renamed.txt"))
	if err != nil {
		t.Fatalf("read moved file: %v", err)
	}
	if string(moved) != string(contents) {
		t.Fatalf("moved contents = %q, want %q", moved, contents)
	}
	var revision uint64
	if err := testStoreDB(t, service).QueryRow(
		`SELECT remote_revision FROM file_entries
		 WHERE relative_path = 'folder/renamed.txt' AND deleted_at IS NULL`,
	).Scan(&revision); err != nil {
		t.Fatalf("read moved entry: %v", err)
	}
	if revision != 4 {
		t.Fatalf("moved entry revision = %d, want 4", revision)
	}
	if cursor := storedRemoteChangeCursor(t, service, "remote-root"); cursor != 9 {
		t.Fatalf("remote change cursor = %d, want 9", cursor)
	}
}

func TestAutoSyncStatusDisabledAfterDisable(t *testing.T) {
	tempDir := t.TempDir()
	service := newTestFolderService(t, tempDir)

	service.SetAutoSyncEnabled(true)
	if enabled := service.autoSyncEnabled.Load(); !enabled {
		t.Fatal("auto sync enabled flag = false after SetAutoSyncEnabled(true)")
	}
	service.SetAutoSyncEnabled(false)
	if enabled := service.autoSyncEnabled.Load(); enabled {
		t.Fatal("auto sync enabled flag = true after SetAutoSyncEnabled(false)")
	}
	status := service.GetSyncStatus()
	if status.State != syncStateDisabled || status.Message != "已关闭" {
		t.Fatalf("status = %#v, want disabled 已关闭", status)
	}
}

func TestInitializeRemoteChangeCursorsSeedsMountedFolders(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	if err := os.Mkdir(rootPath, 0o755); err != nil {
		t.Fatal(err)
	}
	remote := &recordingFolderRegistrar{remoteID: "remote-root", latestCursor: 42}
	service := newTestFolderService(t, tempDir)
	service.remote = remote
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	service.initializeRemoteChangeCursors(t.Context())
	if cursor := storedRemoteChangeCursor(t, service, "remote-root"); cursor != 42 {
		t.Fatalf("remote change cursor = %d, want 42", cursor)
	}
}

func storedRemoteChangeCursor(t *testing.T, service *FolderService, remoteFolderID string) uint64 {
	t.Helper()
	var cursor sql.NullInt64
	if err := testStoreDB(t, service).QueryRow(
		`SELECT remote_change_cursor FROM folders WHERE remote_folder_id = ?`, remoteFolderID,
	).Scan(&cursor); err != nil {
		t.Fatalf("read remote change cursor: %v", err)
	}
	return uint64(cursor.Int64)
}

func TestFolderWatcherIndexesNestedDirectorySubtree(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	if err := os.Mkdir(rootPath, 0o755); err != nil {
		t.Fatal(err)
	}
	service := newTestFolderService(t, tempDir)
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	watcher, err := newFolderWatcher(service)
	if err != nil {
		t.Fatalf("start watcher: %v", err)
	}
	service.watcher = watcher
	t.Cleanup(watcher.close)

	nestedDir := filepath.Join(rootPath, "Project", "src")
	if err := os.MkdirAll(nestedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nestedDir, "main.go"), []byte("package main"), 0o600); err != nil {
		t.Fatal(err)
	}
	waitForIndex(t, func() bool {
		var count int
		err := testStoreDB(t, service).QueryRow(
			`SELECT COUNT(*) FROM file_entries
			 WHERE relative_path = ? AND deleted_at IS NULL`,
			strings.Join([]string{"Project", "src", "main.go"}, "/"),
		).Scan(&count)
		return err == nil && count == 1
	})
}

func TestAutoSyncCycleSkipsHiddenFilesWhenDisabled(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	if err := os.Mkdir(rootPath, 0o755); err != nil {
		t.Fatal(err)
	}
	// A hidden file directly under the root and one inside a hidden subtree
	// must both be skipped when hidden sync is off.
	if err := os.WriteFile(filepath.Join(rootPath, ".env"), []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(rootPath, ".cache"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rootPath, ".cache", "blob.bin"), []byte("cache"), 0o600); err != nil {
		t.Fatal(err)
	}
	remote := &recordingFolderRegistrar{remoteID: "remote-root"}
	service := newTestFolderService(t, tempDir)
	service.remote = remote
	service.SetSyncHiddenFiles(false)
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}

	status, err := service.SyncNow()
	if err != nil {
		t.Fatalf("sync now: %v", err)
	}
	if status.State != syncStateIdle {
		t.Fatalf("status state = %q (message %q, error %q), want idle", status.State, status.Message, status.Error)
	}
	if len(remote.uploads) != 0 {
		t.Fatalf("uploads = %#v, want none for hidden entries", remote.uploads)
	}
}

func TestAutoSyncCycleUploadsHiddenFilesWhenEnabled(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	if err := os.Mkdir(rootPath, 0o755); err != nil {
		t.Fatal(err)
	}
	hiddenPath := filepath.Join(rootPath, ".env")
	contents := []byte("secret")
	if err := os.WriteFile(hiddenPath, contents, 0o600); err != nil {
		t.Fatal(err)
	}
	remote := &recordingFolderRegistrar{
		remoteID: "remote-root",
		uploadResult: &UploadResult{
			Files: 1,
			Bytes: int64(len(contents)),
			Synced: []syncedUploadEntry{{
				RelativePath: ".env",
				Remote: remoteDirectoryEntry{
					ID: "remote-env", Name: ".env", Revision: 1,
					ContentHash: fmt.Sprintf("%x", sha256.Sum256(contents)),
				},
			}},
		},
	}
	service := newTestFolderService(t, tempDir)
	service.remote = remote
	service.SetSyncHiddenFiles(true)
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}

	if _, err := service.SyncNow(); err != nil {
		t.Fatalf("sync now: %v", err)
	}
	resolvedHiddenPath, err := filepath.EvalSymlinks(hiddenPath)
	if err != nil {
		t.Fatalf("resolve hidden path: %v", err)
	}
	if len(remote.uploads) != 1 || remote.uploads[0] != resolvedHiddenPath {
		t.Fatalf("uploads = %#v, want [%s]", remote.uploads, resolvedHiddenPath)
	}
}
