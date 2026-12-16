package service

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	pathpkg "path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func testStoreDB(t *testing.T, service *FolderService) *sql.DB {
	t.Helper()
	store := service.folders.DB()
	if store == nil {
		t.Fatal("folder DAO does not expose its test database")
	}
	return store
}

type folderRegistration struct {
	name       string
	modifiedAt time.Time
}

type recordingFolderRegistrar struct {
	registrations          []folderRegistration
	deletions              []string
	deletionRevisions      []uint64
	entryDeletions         []string
	entryDeletionFolders   []string
	entryDeletionRevisions []uint64
	renames                []remoteFolder
	remoteFolders          []remoteFolder
	uploads                []string
	uploadParents          []string
	uploadPaths            []string
	uploadResult           *UploadResult
	remoteID               string
	err                    error
	directoryEntries       []remoteDirectoryEntry
	directoryEntriesByPath map[string][]remoteDirectoryEntry
	entryChanges           []remoteEntryChange
	changeCursors          []uint64
	directoryFolderID      string
	directoryPath          string
	downloadContents       map[string][]byte
	downloads              []string
	downloadOffsets        []int64
	putVariants            []blobVariant
	putVariantEntryIDs     []string
	putVariantRevisions    []uint64
	putVariantErr          error
	getVariant             blobVariant
	getVariantErr          error
	getVariantFolderID     string
	getVariantPath         string
	getVariantName         string
	latestCursor           uint64
	moveEntryIDs           []string
	moveParentIDs          []string
	moveNames              []string
	moveRevisions          []uint64
	moveErr                error
}

type concurrentDownloadRegistrar struct {
	*recordingFolderRegistrar
	started chan string
	release chan struct{}
}

type blockingDirectoryRegistrar struct {
	*recordingFolderRegistrar
	started chan struct{}
	release chan struct{}
}

func (r *blockingDirectoryRegistrar) ListDirectory(_ context.Context, _ string, _ string) ([]remoteDirectoryEntry, error) {
	close(r.started)
	<-r.release
	return nil, r.err
}

func (r *concurrentDownloadRegistrar) ListDirectory(_ context.Context, _ string, relativePath string) ([]remoteDirectoryEntry, error) {
	return slices.Clone(r.directoryEntriesByPath[relativePath]), r.err
}

func (r *concurrentDownloadRegistrar) DownloadFile(_ context.Context, _ string, relativePath string, destination io.Writer, offset int64, progress transferProgress, _ *bandwidthLimiter) (remoteDirectoryEntry, error) {
	r.started <- relativePath
	<-r.release
	content, ok := r.downloadContents[relativePath]
	if !ok {
		return remoteDirectoryEntry{}, errors.New("missing test download")
	}
	if offset < 0 || offset > int64(len(content)) {
		return remoteDirectoryEntry{}, fmt.Errorf("invalid test download offset %d", offset)
	}
	if _, err := destination.Write(content[offset:]); err != nil {
		return remoteDirectoryEntry{}, err
	}
	if progress != nil {
		progress(relativePath, int64(len(content)), int64(len(content)), float64(len(content)-int(offset)))
	}
	for _, entry := range r.directoryEntriesByPath[""] {
		if entry.Name == relativePath {
			return entry, nil
		}
	}
	return remoteDirectoryEntry{}, errors.New("missing test metadata")
}

func (r *recordingFolderRegistrar) DownloadFile(_ context.Context, _ string, relativePath string, destination io.Writer, offset int64, progress transferProgress, _ *bandwidthLimiter) (remoteDirectoryEntry, error) {
	r.downloads = append(r.downloads, relativePath)
	r.downloadOffsets = append(r.downloadOffsets, offset)
	if r.err != nil {
		return remoteDirectoryEntry{}, r.err
	}
	content, ok := r.downloadContents[relativePath]
	if !ok {
		return remoteDirectoryEntry{}, errors.New("missing test download")
	}
	if offset < 0 || offset > int64(len(content)) {
		return remoteDirectoryEntry{}, fmt.Errorf("invalid test download offset %d", offset)
	}
	if _, err := destination.Write(content[offset:]); err != nil {
		return remoteDirectoryEntry{}, err
	}
	if progress != nil {
		progress(relativePath, int64(len(content)), int64(len(content)), float64(len(content)-int(offset)))
	}
	parentPath := pathpkg.Dir(relativePath)
	if parentPath == "." {
		parentPath = ""
	}
	for _, entry := range r.directoryEntriesByPath[parentPath] {
		if entry.Name == pathpkg.Base(relativePath) {
			return entry, nil
		}
	}
	return remoteDirectoryEntry{}, errors.New("missing test metadata")
}

func (r *recordingFolderRegistrar) PutBlobVariant(_ context.Context, entryID string, revision uint64, variant blobVariant) error {
	r.putVariantEntryIDs = append(r.putVariantEntryIDs, entryID)
	r.putVariantRevisions = append(r.putVariantRevisions, revision)
	r.putVariants = append(r.putVariants, variant)
	if r.putVariantErr != nil {
		return r.putVariantErr
	}
	return r.err
}

func (r *recordingFolderRegistrar) GetBlobVariant(_ context.Context, folderID, relativePath, variantName string) (blobVariant, error) {
	r.getVariantFolderID = folderID
	r.getVariantPath = relativePath
	r.getVariantName = variantName
	if r.getVariantErr != nil {
		return blobVariant{}, r.getVariantErr
	}
	if r.err != nil {
		return blobVariant{}, r.err
	}
	return r.getVariant, nil
}

func (r *recordingFolderRegistrar) DeleteFolder(_ context.Context, folderID string, expectedRevision uint64) error {
	r.deletions = append(r.deletions, folderID)
	r.deletionRevisions = append(r.deletionRevisions, expectedRevision)
	return r.err
}

func (r *recordingFolderRegistrar) DeleteEntry(_ context.Context, folderID, entryID string, expectedRevision uint64) error {
	r.entryDeletionFolders = append(r.entryDeletionFolders, folderID)
	r.entryDeletions = append(r.entryDeletions, entryID)
	r.entryDeletionRevisions = append(r.entryDeletionRevisions, expectedRevision)
	return r.err
}

func (r *recordingFolderRegistrar) AddFolder(_ context.Context, name string, modifiedAt time.Time) (remoteFolder, error) {
	r.registrations = append(r.registrations, folderRegistration{name: name, modifiedAt: modifiedAt})
	if r.err != nil {
		return remoteFolder{}, r.err
	}
	remoteID := "remote-root"
	if r.remoteID != "" {
		remoteID = r.remoteID
	}
	folder := remoteFolder{ID: remoteID, Name: name, Revision: 1, ModifiedAt: modifiedAt}
	r.remoteFolders = append(r.remoteFolders, folder)
	return folder, nil
}

func (r *recordingFolderRegistrar) ListFolders(context.Context) ([]remoteFolder, error) {
	if r.err != nil {
		return nil, r.err
	}
	return append([]remoteFolder(nil), r.remoteFolders...), nil
}

func (r *recordingFolderRegistrar) RenameFolder(_ context.Context, folderID, name string, expectedRevision uint64) (remoteFolder, error) {
	if r.err != nil {
		return remoteFolder{}, r.err
	}
	folder := remoteFolder{ID: folderID, Name: name, Revision: expectedRevision + 1, ModifiedAt: time.Now()}
	r.renames = append(r.renames, folder)
	for index := range r.remoteFolders {
		if r.remoteFolders[index].ID == folderID {
			r.remoteFolders[index] = folder
		}
	}
	return folder, nil
}

func (r *recordingFolderRegistrar) ListDirectory(_ context.Context, folderID, relativePath string) ([]remoteDirectoryEntry, error) {
	r.directoryFolderID = folderID
	r.directoryPath = relativePath
	if r.err != nil {
		return nil, r.err
	}
	if r.directoryEntriesByPath != nil {
		return append([]remoteDirectoryEntry(nil), r.directoryEntriesByPath[relativePath]...), nil
	}
	return r.directoryEntries, nil
}

func (r *recordingFolderRegistrar) ListEntryChanges(_ context.Context, _ string, afterSequence uint64) (remoteEntryChangesPage, error) {
	r.changeCursors = append(r.changeCursors, afterSequence)
	if r.err != nil {
		return remoteEntryChangesPage{}, r.err
	}
	page := remoteEntryChangesPage{NextSequence: afterSequence}
	for _, change := range r.entryChanges {
		if change.Sequence <= afterSequence {
			continue
		}
		page.Changes = append(page.Changes, change)
		page.NextSequence = change.Sequence
	}
	return page, nil
}

func (r *recordingFolderRegistrar) LatestEntryChangeCursor(_ context.Context, _ string) (uint64, error) {
	if r.err != nil {
		return 0, r.err
	}
	return r.latestCursor, nil
}

func (r *recordingFolderRegistrar) MoveEntry(_ context.Context, folderID, entryID string, expectedRevision uint64, parentID, name string) (remoteDirectoryEntry, error) {
	r.moveEntryIDs = append(r.moveEntryIDs, entryID)
	r.moveParentIDs = append(r.moveParentIDs, parentID)
	r.moveNames = append(r.moveNames, name)
	r.moveRevisions = append(r.moveRevisions, expectedRevision)
	if r.moveErr != nil {
		return remoteDirectoryEntry{}, r.moveErr
	}
	if r.err != nil {
		return remoteDirectoryEntry{}, r.err
	}
	parentPath := parentID
	if parentPath == "" {
		parentPath = ""
	}
	for index, entry := range r.directoryEntriesByPath[parentPath] {
		if entry.ID == entryID {
			entry.Name = name
			entry.Revision = expectedRevision + 1
			r.directoryEntriesByPath[parentPath][index] = entry
			return entry, nil
		}
	}
	for index, entry := range r.directoryEntries {
		if entry.ID == entryID {
			entry.Name = name
			entry.Revision = expectedRevision + 1
			r.directoryEntries[index] = entry
			return entry, nil
		}
	}
	return remoteDirectoryEntry{ID: entryID, Name: name, Revision: expectedRevision + 1}, nil
}

func TestListDirectoryAppliesRemoteDeletionToUnchangedLocalFile(t *testing.T) {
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
	if _, err := service.applyRemoteEntryChanges(rootPath); err != nil {
		t.Fatalf("apply remote deletion: %v", err)
	}
	listing, err := service.ListDirectory(rootPath, rootPath)
	if err != nil {
		t.Fatalf("list after remote deletion: %v", err)
	}
	if len(listing.Entries) != 0 {
		t.Fatalf("listing entries = %#v, want empty", listing.Entries)
	}
	if _, err := os.Stat(filePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("deleted file stat error = %v, want not exist", err)
	}
	var cursor uint64
	if err := testStoreDB(t, service).QueryRow(
		`SELECT remote_change_cursor FROM folders WHERE remote_folder_id = 'remote-root'`,
	).Scan(&cursor); err != nil {
		t.Fatal(err)
	}
	if cursor != 8 {
		t.Fatalf("remote change cursor = %d, want 8", cursor)
	}
	changeRequests := len(remote.changeCursors)
	if _, err := service.ListDirectory(rootPath, rootPath); err != nil {
		t.Fatalf("list after deletion: %v", err)
	}
	if len(remote.changeCursors) != changeRequests {
		t.Fatalf("ListDirectory requested the change log again")
	}
}

func TestListDirectoryKeepsLocallyModifiedFileOnRemoteDeletion(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	filePath := filepath.Join(rootPath, "notes.txt")
	original := []byte("original")
	if err := os.Mkdir(rootPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filePath, original, 0o600); err != nil {
		t.Fatal(err)
	}
	remote := &recordingFolderRegistrar{
		remoteID: "remote-root",
		directoryEntries: []remoteDirectoryEntry{{
			ID: "entry-1", Name: "notes.txt", Revision: 2,
			ContentHash: fmt.Sprintf("%x", sha256.Sum256(original)),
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
	if err := os.WriteFile(filePath, []byte("local edit"), 0o600); err != nil {
		t.Fatal(err)
	}
	remote.directoryEntries = nil
	remote.entryChanges = []remoteEntryChange{{
		Sequence: 9, EntryID: "entry-1", RelativePath: "notes.txt",
		Kind: "deleted", EntryKind: "file", Revision: 2,
	}}

	if _, err := service.applyRemoteEntryChanges(rootPath); err != nil {
		t.Fatalf("apply remote deletion: %v", err)
	}
	listing, err := service.ListDirectory(rootPath, rootPath)
	if err != nil {
		t.Fatalf("list deletion conflict: %v", err)
	}
	if len(listing.Entries) != 1 || listing.Entries[0].SyncStatus != "conflict" {
		t.Fatalf("listing entries = %#v, want conflict", listing.Entries)
	}
	content, err := os.ReadFile(filePath)
	if err != nil || string(content) != "local edit" {
		t.Fatalf("local file = %q, %v", content, err)
	}
}

func TestListDirectoryIgnoresTombstoneForRecreatedPath(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	filePath := filepath.Join(rootPath, "notes.txt")
	contents := []byte("new generation")
	if err := os.Mkdir(rootPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filePath, contents, 0o600); err != nil {
		t.Fatal(err)
	}
	remote := &recordingFolderRegistrar{
		remoteID: "remote-root",
		directoryEntries: []remoteDirectoryEntry{{
			ID: "entry-new", Name: "notes.txt", Revision: 1,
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
	remote.entryChanges = []remoteEntryChange{{
		Sequence: 10, EntryID: "entry-old", RelativePath: "notes.txt",
		Kind: "deleted", EntryKind: "file", Revision: 4,
	}}

	if _, err := service.applyRemoteEntryChanges(rootPath); err != nil {
		t.Fatalf("apply remote tombstone: %v", err)
	}
	listing, err := service.ListDirectory(rootPath, rootPath)
	if err != nil {
		t.Fatalf("list recreated path: %v", err)
	}
	if len(listing.Entries) != 1 || listing.Entries[0].SyncStatus != "synced" {
		t.Fatalf("listing entries = %#v, want synced", listing.Entries)
	}
	if content, err := os.ReadFile(filePath); err != nil || string(content) != string(contents) {
		t.Fatalf("recreated file = %q, %v", content, err)
	}
}

func TestListDirectoryIncludesRemoteOnlyEntriesAndBrowsableDirectories(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	if err := os.Mkdir(rootPath, 0o755); err != nil {
		t.Fatal(err)
	}
	remote := &recordingFolderRegistrar{
		remoteID: "remote-root",
		directoryEntriesByPath: map[string][]remoteDirectoryEntry{
			"": {
				{ID: "directory-1", Name: "Cloud", Revision: 1, IsDirectory: true},
				{ID: "file-1", Name: "remote.txt", Revision: 1, Size: 12, ModifiedAt: time.Date(2026, 12, 4, 1, 2, 3, 0, time.UTC)},
			},
			"Cloud": {
				{ID: "file-2", Name: "nested.txt", Revision: 1, Size: 6},
			},
		},
	}
	service := newTestFolderService(t, tempDir)
	service.remote = remote
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}

	listing, err := service.ListDirectory(rootPath, rootPath)
	if err != nil {
		t.Fatalf("list root: %v", err)
	}
	if len(listing.Entries) != 2 {
		t.Fatalf("root entry count = %d, want 2", len(listing.Entries))
	}
	if !listing.Local {
		t.Fatal("mounted root should be available locally")
	}
	if entry := listing.Entries[0]; entry.Name != "Cloud" || !entry.IsDirectory || entry.Local || entry.SyncStatus != "download" {
		t.Fatalf("remote directory = %#v", entry)
	}
	if entry := listing.Entries[1]; entry.Name != "remote.txt" || entry.Local || entry.Size != 12 || entry.SyncStatus != "download" {
		t.Fatalf("remote file = %#v", entry)
	}

	remoteDirectoryPath := filepath.Join(rootPath, "Cloud")
	listing, err = service.ListDirectory(rootPath, remoteDirectoryPath)
	if err != nil {
		t.Fatalf("list remote-only directory: %v", err)
	}
	if remote.directoryPath != "Cloud" {
		t.Fatalf("remote directory path = %q, want Cloud", remote.directoryPath)
	}
	if listing.Local {
		t.Fatal("remote-only directory should not be available locally")
	}
	if len(listing.Entries) != 1 || listing.Entries[0].Name != "nested.txt" || listing.Entries[0].Local {
		t.Fatalf("nested remote entries = %#v", listing.Entries)
	}
	if _, err := os.Stat(remoteDirectoryPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("remote browsing created local directory: %v", err)
	}
}

func TestSyncStatusesUseHashAndRevisionInsteadOfTimestamps(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	if err := os.Mkdir(rootPath, 0o755); err != nil {
		t.Fatal(err)
	}
	filePath := filepath.Join(rootPath, "notes.txt")
	localContent := []byte("same content")
	if err := os.WriteFile(filePath, localContent, 0o600); err != nil {
		t.Fatal(err)
	}
	localHash := sha256.Sum256(localContent)
	remote := &recordingFolderRegistrar{
		remoteID: "remote-root",
		directoryEntries: []remoteDirectoryEntry{{
			ID:          "entry-1",
			Name:        "notes.txt",
			Revision:    1,
			ContentHash: fmt.Sprintf("%x", localHash),
			ModifiedAt:  time.Date(1999, 1, 1, 0, 0, 0, 0, time.UTC),
		}},
	}
	service := newTestFolderService(t, tempDir)
	service.remote = remote
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}

	listing, err := service.ListDirectory(rootPath, rootPath)
	if err != nil {
		t.Fatalf("establish baseline: %v", err)
	}
	if listing.Entries[0].SyncStatus != "synced" {
		t.Fatalf("initial status = %q, want synced", listing.Entries[0].SyncStatus)
	}

	remote.directoryEntries[0].Revision = 2
	remote.directoryEntries[0].ContentHash = fmt.Sprintf("%x", sha256.Sum256([]byte("remote change")))
	listing, err = service.ListDirectory(rootPath, rootPath)
	if err != nil {
		t.Fatalf("detect remote change: %v", err)
	}
	if listing.Entries[0].SyncStatus != "download" {
		t.Fatalf("remote change status = %q, want download", listing.Entries[0].SyncStatus)
	}

	if err := os.WriteFile(filePath, []byte("local change"), 0o600); err != nil {
		t.Fatal(err)
	}
	listing, err = service.ListDirectory(rootPath, rootPath)
	if err != nil {
		t.Fatalf("detect conflict: %v", err)
	}
	if listing.Entries[0].SyncStatus != "conflict" {
		t.Fatalf("two-sided change status = %q, want conflict", listing.Entries[0].SyncStatus)
	}
}

func TestListDirectoryPropagatesLocalDeletionToUnchangedRemoteEntry(t *testing.T) {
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
	contentHash := fmt.Sprintf("%x", sha256.Sum256(contents))
	remote := &recordingFolderRegistrar{
		remoteID: "remote-root",
		directoryEntries: []remoteDirectoryEntry{{
			ID: "entry-1", Name: "notes.txt", Revision: 3, ContentHash: contentHash,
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
	if err := service.DeleteEntry(rootPath, filePath); err != nil {
		t.Fatalf("delete local entry: %v", err)
	}

	listing, err := service.ListDirectory(rootPath, rootPath)
	if err != nil {
		t.Fatalf("synchronize deletion: %v", err)
	}
	if len(listing.Entries) != 0 {
		t.Fatalf("listing entries = %#v, want deleted entry omitted", listing.Entries)
	}
	if len(remote.entryDeletions) != 1 || remote.entryDeletionFolders[0] != "remote-root" ||
		remote.entryDeletions[0] != "entry-1" || remote.entryDeletionRevisions[0] != 3 {
		t.Fatalf("remote deletions = folders %#v entries %#v revisions %#v", remote.entryDeletionFolders, remote.entryDeletions, remote.entryDeletionRevisions)
	}
	var tombstones int
	if err := testStoreDB(t, service).QueryRow(
		`SELECT COUNT(*) FROM file_entries WHERE relative_path = 'notes.txt' AND deleted_at IS NOT NULL`,
	).Scan(&tombstones); err != nil {
		t.Fatal(err)
	}
	if tombstones != 1 {
		t.Fatalf("remaining deletion tombstones = %d, want 1 until remote absence is confirmed", tombstones)
	}

	listing, err = service.ListDirectory(rootPath, rootPath)
	if err != nil {
		t.Fatalf("list stale remote deletion: %v", err)
	}
	if len(listing.Entries) != 0 {
		t.Fatalf("listing stale remote entries = %#v, want deleted entry suppressed", listing.Entries)
	}
	if len(remote.entryDeletions) != 1 {
		t.Fatalf("remote deletions = %#v, want deletion submitted once", remote.entryDeletions)
	}

	remote.directoryEntries = nil
	listing, err = service.ListDirectory(rootPath, rootPath)
	if err != nil {
		t.Fatalf("confirm remote deletion: %v", err)
	}
	if len(listing.Entries) != 0 {
		t.Fatalf("listing entries after confirmation = %#v, want empty", listing.Entries)
	}
	if err := testStoreDB(t, service).QueryRow(
		`SELECT COUNT(*) FROM file_entries WHERE relative_path = 'notes.txt' AND deleted_at IS NOT NULL`,
	).Scan(&tombstones); err != nil {
		t.Fatal(err)
	}
	if tombstones != 0 {
		t.Fatalf("remaining deletion tombstones after confirmation = %d, want 0", tombstones)
	}
}

func TestListDirectoryKeepsDeletionConflictWhenRemoteEntryChanged(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	filePath := filepath.Join(rootPath, "notes.txt")
	contents := []byte("original")
	if err := os.Mkdir(rootPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filePath, contents, 0o600); err != nil {
		t.Fatal(err)
	}
	remote := &recordingFolderRegistrar{
		remoteID: "remote-root",
		directoryEntries: []remoteDirectoryEntry{{
			ID: "entry-1", Name: "notes.txt", Revision: 1,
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
	if err := service.DeleteEntry(rootPath, filePath); err != nil {
		t.Fatalf("delete local entry: %v", err)
	}
	remote.directoryEntries[0].Revision = 2
	remote.directoryEntries[0].ContentHash = fmt.Sprintf("%x", sha256.Sum256([]byte("remote update")))

	listing, err := service.ListDirectory(rootPath, rootPath)
	if err != nil {
		t.Fatalf("list conflict: %v", err)
	}
	if len(listing.Entries) != 1 || listing.Entries[0].SyncStatus != "conflict" {
		t.Fatalf("listing entries = %#v, want deletion conflict", listing.Entries)
	}
	if len(remote.entryDeletions) != 0 {
		t.Fatalf("remote deletions = %#v, want none", remote.entryDeletions)
	}
}

func TestDirectoryRevisionChangeKeepsDirectoryBrowsable(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	directoryPath := filepath.Join(rootPath, "Documents")
	if err := os.MkdirAll(directoryPath, 0o755); err != nil {
		t.Fatal(err)
	}
	remote := &recordingFolderRegistrar{
		remoteID: "remote-root",
		directoryEntries: []remoteDirectoryEntry{{
			ID: "remote-directory", Name: "Documents", IsDirectory: true, Revision: 1,
		}},
	}
	service := newTestFolderService(t, tempDir)
	service.remote = remote
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}

	if _, err := service.ListDirectory(rootPath, rootPath); err != nil {
		t.Fatalf("establish directory baseline: %v", err)
	}
	remote.directoryEntries[0].Revision = 2
	listing, err := service.ListDirectory(rootPath, rootPath)
	if err != nil {
		t.Fatalf("list changed remote directory: %v", err)
	}
	if listing.Entries[0].SyncStatus != "synced" {
		t.Fatalf("directory status = %q, want synced", listing.Entries[0].SyncStatus)
	}
}

func TestDownloadEntryReplacesUnchangedLocalFileWithRemoteUpdate(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	filePath := filepath.Join(rootPath, "notes.txt")
	oldContent := []byte("old content")
	newContent := []byte("new content")
	if err := os.Mkdir(rootPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filePath, oldContent, 0o600); err != nil {
		t.Fatal(err)
	}
	oldHash := fmt.Sprintf("%x", sha256.Sum256(oldContent))
	newHash := fmt.Sprintf("%x", sha256.Sum256(newContent))
	remote := &recordingFolderRegistrar{
		remoteID: "remote-root",
		directoryEntriesByPath: map[string][]remoteDirectoryEntry{
			"": {{ID: "remote-file", Name: "notes.txt", Size: int64(len(oldContent)), Revision: 1, ContentHash: oldHash}},
		},
		downloadContents: map[string][]byte{"notes.txt": newContent},
	}
	service := newTestFolderService(t, tempDir)
	service.remote = remote
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	if _, err := service.ListDirectory(rootPath, rootPath); err != nil {
		t.Fatalf("establish baseline: %v", err)
	}
	remote.directoryEntriesByPath[""][0].Size = int64(len(newContent))
	remote.directoryEntriesByPath[""][0].Revision = 2
	remote.directoryEntriesByPath[""][0].ContentHash = newHash

	result, err := service.DownloadEntry(rootPath, filePath)
	if err != nil {
		t.Fatalf("download remote update: %v", err)
	}
	contents, err := os.ReadFile(filePath)
	if err != nil {
		t.Fatal(err)
	}
	if string(contents) != string(newContent) {
		t.Fatalf("downloaded contents = %q, want %q", contents, newContent)
	}
	if result.Files != 1 || result.Bytes != int64(len(newContent)) {
		t.Fatalf("download result = %#v", result)
	}
	listing, err := service.ListDirectory(rootPath, rootPath)
	if err != nil {
		t.Fatal(err)
	}
	if listing.Entries[0].SyncStatus != "synced" {
		t.Fatalf("downloaded file status = %q, want synced", listing.Entries[0].SyncStatus)
	}
}

func TestDownloadEntrySkipsHiddenDirectoryEntries(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	if err := os.Mkdir(rootPath, 0o755); err != nil {
		t.Fatal(err)
	}
	visibleContent := []byte("visible")
	hiddenContent := []byte("hidden")
	remote := &recordingFolderRegistrar{
		remoteID: "remote-root",
		directoryEntriesByPath: map[string][]remoteDirectoryEntry{
			"": {{ID: "remote-package", Name: "Package", Revision: 1, IsDirectory: true}},
			"Package": {
				{ID: "visible-file", Name: "visible.txt", Size: int64(len(visibleContent)), Revision: 1, ContentHash: fmt.Sprintf("%x", sha256.Sum256(visibleContent))},
				{ID: "hidden-file", Name: ".env", Size: int64(len(hiddenContent)), Revision: 1, ContentHash: fmt.Sprintf("%x", sha256.Sum256(hiddenContent))},
				{ID: "hidden-directory", Name: ".cache", Revision: 1, IsDirectory: true},
			},
			"Package/.cache": {{ID: "cached-file", Name: "cached.txt", Size: int64(len(hiddenContent)), Revision: 1, ContentHash: fmt.Sprintf("%x", sha256.Sum256(hiddenContent))}},
		},
		downloadContents: map[string][]byte{
			"Package/visible.txt":       visibleContent,
			"Package/.env":              hiddenContent,
			"Package/.cache/cached.txt": hiddenContent,
		},
	}
	service := newTestFolderService(t, tempDir)
	service.remote = remote
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	service.SetSyncHiddenFiles(false)

	result, err := service.DownloadEntry(rootPath, filepath.Join(rootPath, "Package"))
	if err != nil {
		t.Fatalf("download directory: %v", err)
	}
	if result.Files != 1 || result.Folders != 1 {
		t.Fatalf("download result = %#v", result)
	}
	if contents, err := os.ReadFile(filepath.Join(rootPath, "Package", "visible.txt")); err != nil || string(contents) != string(visibleContent) {
		t.Fatalf("visible file contents = %q, error = %v", contents, err)
	}
	for _, hiddenPath := range []string{
		filepath.Join(rootPath, "Package", ".env"),
		filepath.Join(rootPath, "Package", ".cache"),
	} {
		if _, err := os.Stat(hiddenPath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("hidden path %q exists or returned unexpected error: %v", hiddenPath, err)
		}
	}
}

func TestDownloadEntrySkipsSyncNestDirectoryWhenHiddenFilesEnabled(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	if err := os.Mkdir(rootPath, 0o755); err != nil {
		t.Fatal(err)
	}
	visibleContent := []byte("visible")
	hiddenContent := []byte("hidden")
	internalContent := []byte("internal")
	remote := &recordingFolderRegistrar{
		remoteID: "remote-root",
		directoryEntriesByPath: map[string][]remoteDirectoryEntry{
			"":          {{ID: "remote-downloads", Name: "Downloads", Revision: 1, IsDirectory: true}},
			"Downloads": {{ID: "remote-package", Name: "Package", Revision: 1, IsDirectory: true}},
			"Downloads/Package": {
				{ID: "visible-file", Name: "visible.txt", Size: int64(len(visibleContent)), Revision: 1, ContentHash: fmt.Sprintf("%x", sha256.Sum256(visibleContent))},
				{ID: "hidden-file", Name: ".env", Size: int64(len(hiddenContent)), Revision: 1, ContentHash: fmt.Sprintf("%x", sha256.Sum256(hiddenContent))},
				{ID: "internal-directory", Name: syncNestInternalDirectoryName, Revision: 1, IsDirectory: true},
			},
			"Downloads/Package/.syncnest": {{ID: "internal-file", Name: "state.bin", Size: int64(len(internalContent)), Revision: 1, ContentHash: fmt.Sprintf("%x", sha256.Sum256(internalContent))}},
		},
		downloadContents: map[string][]byte{
			"Downloads/Package/visible.txt":         visibleContent,
			"Downloads/Package/.env":                hiddenContent,
			"Downloads/Package/.syncnest/state.bin": internalContent,
		},
	}
	service := newTestFolderService(t, tempDir)
	service.remote = remote
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	service.SetSyncHiddenFiles(true)

	result, err := service.DownloadEntry(rootPath, filepath.Join(rootPath, "Downloads", "Package"))
	if err != nil {
		t.Fatalf("download directory: %v", err)
	}
	if result.Files != 2 || result.Folders != 1 {
		t.Fatalf("download result = %#v", result)
	}
	if contents, err := os.ReadFile(filepath.Join(rootPath, "Downloads", "Package", ".env")); err != nil || string(contents) != string(hiddenContent) {
		t.Fatalf("hidden file contents = %q, error = %v", contents, err)
	}
	if _, err := os.Stat(filepath.Join(rootPath, "Downloads", "Package", syncNestInternalDirectoryName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("remote internal directory exists or returned unexpected error: %v", err)
	}
	internalItems, err := os.ReadDir(filepath.Join(rootPath, "Downloads", syncNestInternalDirectoryName))
	if err != nil {
		t.Fatalf("read internal staging directory: %v", err)
	}
	if len(internalItems) != 0 {
		t.Fatalf("internal staging directory contains %d item(s), want empty", len(internalItems))
	}
	if _, err := os.Stat(filepath.Join(rootPath, syncNestInternalDirectoryName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("root internal directory exists or returned unexpected error: %v", err)
	}
	listing, err := service.ListDirectory(rootPath, filepath.Join(rootPath, "Downloads"))
	if err != nil {
		t.Fatalf("list root directory: %v", err)
	}
	for _, entry := range listing.Entries {
		if entry.Name == syncNestInternalDirectoryName {
			t.Fatalf("internal directory appeared in listing: %#v", listing.Entries)
		}
	}
}

func TestDownloadEntryPreservesLocallyChangedFile(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	filePath := filepath.Join(rootPath, "notes.txt")
	oldContent := []byte("old content")
	localContent := []byte("local content")
	remoteContent := []byte("remote content")
	if err := os.Mkdir(rootPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filePath, oldContent, 0o600); err != nil {
		t.Fatal(err)
	}
	oldHash := fmt.Sprintf("%x", sha256.Sum256(oldContent))
	remote := &recordingFolderRegistrar{
		remoteID: "remote-root",
		directoryEntriesByPath: map[string][]remoteDirectoryEntry{
			"": {{ID: "remote-file", Name: "notes.txt", Size: int64(len(oldContent)), Revision: 1, ContentHash: oldHash}},
		},
		downloadContents: map[string][]byte{"notes.txt": remoteContent},
	}
	service := newTestFolderService(t, tempDir)
	service.remote = remote
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	if _, err := service.ListDirectory(rootPath, rootPath); err != nil {
		t.Fatalf("establish baseline: %v", err)
	}
	remote.directoryEntriesByPath[""][0].Size = int64(len(remoteContent))
	remote.directoryEntriesByPath[""][0].Revision = 2
	remote.directoryEntriesByPath[""][0].ContentHash = fmt.Sprintf("%x", sha256.Sum256(remoteContent))
	if err := os.WriteFile(filePath, localContent, 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := service.DownloadEntry(rootPath, filePath); err == nil || err.Error() != "本地文件与服务端文件存在冲突" {
		t.Fatalf("download conflict error = %v", err)
	}
	contents, err := os.ReadFile(filePath)
	if err != nil {
		t.Fatal(err)
	}
	if string(contents) != string(localContent) {
		t.Fatalf("local contents = %q, want %q", contents, localContent)
	}
	if len(remote.downloads) != 0 {
		t.Fatalf("remote downloads = %#v, want none", remote.downloads)
	}
}

func TestDownloadEntriesRunConcurrently(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	if err := os.Mkdir(rootPath, 0o755); err != nil {
		t.Fatal(err)
	}
	firstContent := []byte("first")
	secondContent := []byte("second")
	remote := &concurrentDownloadRegistrar{
		recordingFolderRegistrar: &recordingFolderRegistrar{
			remoteID: "remote-root",
			directoryEntriesByPath: map[string][]remoteDirectoryEntry{
				"": {
					{ID: "first-file", Name: "first.txt", Size: int64(len(firstContent)), Revision: 1, ContentHash: fmt.Sprintf("%x", sha256.Sum256(firstContent))},
					{ID: "second-file", Name: "second.txt", Size: int64(len(secondContent)), Revision: 1, ContentHash: fmt.Sprintf("%x", sha256.Sum256(secondContent))},
				},
			},
			downloadContents: map[string][]byte{"first.txt": firstContent, "second.txt": secondContent},
		},
		started: make(chan string, 2),
		release: make(chan struct{}),
	}
	released := false
	defer func() {
		if !released {
			close(remote.release)
		}
	}()
	service := newTestFolderService(t, tempDir)
	service.remote = remote
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}

	errors := make(chan error, 2)
	for _, name := range []string{"first.txt", "second.txt"} {
		go func() {
			_, err := service.DownloadEntry(rootPath, filepath.Join(rootPath, name))
			errors <- err
		}()
	}
	for range 2 {
		select {
		case <-remote.started:
		case <-time.After(2 * time.Second):
			t.Fatal("downloads did not reach the remote reader concurrently")
		}
	}
	close(remote.release)
	released = true
	for range 2 {
		if err := <-errors; err != nil {
			t.Fatalf("download entry: %v", err)
		}
	}
}

func (r *recordingFolderRegistrar) UploadEntry(_ context.Context, parentID, relativeParentPath, path string, _ bool, _ map[string]entrySyncBaseline, _ transferProgress, _ *bandwidthLimiter) (*UploadResult, error) {
	r.uploads = append(r.uploads, path)
	r.uploadParents = append(r.uploadParents, parentID)
	r.uploadPaths = append(r.uploadPaths, relativeParentPath)
	if r.err != nil {
		return nil, r.err
	}
	if r.uploadResult != nil {
		return r.uploadResult, nil
	}
	return &UploadResult{}, nil
}

// pausableDownloadRegistrar writes a prefix of the content and reports a pause
// on the first attempt, then delegates to recordingFolderRegistrar so a resumed
// call continues from the offset derived from the staging file size.
type pausableDownloadRegistrar struct {
	*recordingFolderRegistrar
	firstCallDone bool
}

func (r *pausableDownloadRegistrar) DownloadFile(_ context.Context, _ string, relativePath string, destination io.Writer, offset int64, progress transferProgress, _ *bandwidthLimiter) (remoteDirectoryEntry, error) {
	r.downloadOffsets = append(r.downloadOffsets, offset)
	content, ok := r.downloadContents[relativePath]
	if !ok {
		return remoteDirectoryEntry{}, errors.New("missing test download")
	}
	if !r.firstCallDone {
		r.firstCallDone = true
		if offset != 0 {
			return remoteDirectoryEntry{}, fmt.Errorf("first download offset = %d, want 0", offset)
		}
		if _, err := destination.Write(content[:len(content)/2]); err != nil {
			return remoteDirectoryEntry{}, err
		}
		return remoteDirectoryEntry{}, context.Canceled
	}
	if offset < 0 || offset > int64(len(content)) {
		return remoteDirectoryEntry{}, fmt.Errorf("invalid test download offset %d", offset)
	}
	if _, err := destination.Write(content[offset:]); err != nil {
		return remoteDirectoryEntry{}, err
	}
	if progress != nil {
		progress(relativePath, int64(len(content)), int64(len(content)), float64(len(content)-int(offset)))
	}
	parentPath := pathpkg.Dir(relativePath)
	if parentPath == "." {
		parentPath = ""
	}
	for _, entry := range r.directoryEntriesByPath[parentPath] {
		if entry.Name == pathpkg.Base(relativePath) {
			return entry, nil
		}
	}
	return remoteDirectoryEntry{}, errors.New("missing test metadata")
}

func TestDownloadEntryResumesStagedFileAfterPause(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	targetPath := filepath.Join(rootPath, "remote.txt")
	contents := []byte("remote notes that resume from a staged prefix")
	if err := os.Mkdir(rootPath, 0o755); err != nil {
		t.Fatal(err)
	}
	base := &recordingFolderRegistrar{
		remoteID: "remote-root",
		directoryEntriesByPath: map[string][]remoteDirectoryEntry{
			"": {{ID: "remote-file", Name: "remote.txt", Size: int64(len(contents)), Revision: 1, ContentHash: fmt.Sprintf("%x", sha256.Sum256(contents))}},
		},
		downloadContents: map[string][]byte{"remote.txt": contents},
	}
	service := newTestFolderService(t, tempDir)
	service.remote = &pausableDownloadRegistrar{recordingFolderRegistrar: base}
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}

	if _, err := service.DownloadEntry(rootPath, targetPath); !errors.Is(err, context.Canceled) {
		t.Fatalf("paused download error = %v", err)
	}
	if len(base.downloadOffsets) != 1 || base.downloadOffsets[0] != 0 {
		t.Fatalf("first download offsets = %#v", base.downloadOffsets)
	}

	result, err := service.DownloadEntry(rootPath, targetPath)
	if err != nil {
		t.Fatalf("resumed download: %v", err)
	}
	if result.Files != 1 || result.Bytes != int64(len(contents)) {
		t.Fatalf("download result = %#v", result)
	}
	if len(base.downloadOffsets) != 2 {
		t.Fatalf("download offsets = %#v", base.downloadOffsets)
	}
	if want := int64(len(contents) / 2); base.downloadOffsets[1] != want {
		t.Fatalf("resume offset = %d, want %d", base.downloadOffsets[1], want)
	}
	got, err := os.ReadFile(targetPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(contents) {
		t.Fatalf("downloaded content = %q", got)
	}
}

func newTestFolderService(t *testing.T, tempDir string) *FolderService {
	t.Helper()
	service, err := newFolderService(
		nil,
		filepath.Join(tempDir, "syncnest.db"),
		filepath.Join(tempDir, "folders.json"),
	)
	if err != nil {
		t.Fatalf("create folder service: %v", err)
	}
	t.Cleanup(func() {
		if err := testStoreDB(t, service).Close(); err != nil {
			t.Errorf("close database: %v", err)
		}
	})
	return service
}

func TestOpenInFileManagerOpensRegisteredFolder(t *testing.T) {
	tempDir := t.TempDir()
	folderPath := filepath.Join(tempDir, "Documents")
	if err := os.Mkdir(folderPath, 0o755); err != nil {
		t.Fatalf("create folder: %v", err)
	}
	service := newTestFolderService(t, tempDir)
	if _, err := service.addFolder(folderPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}

	var openedPath string
	var selected bool
	service.openFileManager = func(path string, selectFile bool) error {
		openedPath = path
		selected = selectFile
		return nil
	}

	if err := service.OpenInFileManager(folderPath, folderPath); err != nil {
		t.Fatalf("open folder in file manager: %v", err)
	}
	expectedPath, err := filepath.EvalSymlinks(folderPath)
	if err != nil {
		t.Fatalf("resolve folder path: %v", err)
	}
	if openedPath != expectedPath || selected {
		t.Fatalf("open file manager called with path %q, selected %t", openedPath, selected)
	}
}

func TestOpenInFileManagerSelectsRegisteredFile(t *testing.T) {
	tempDir := t.TempDir()
	folderPath := filepath.Join(tempDir, "Documents")
	filePath := filepath.Join(folderPath, "notes.txt")
	if err := os.Mkdir(folderPath, 0o755); err != nil {
		t.Fatalf("create folder: %v", err)
	}
	if err := os.WriteFile(filePath, []byte("notes"), 0o644); err != nil {
		t.Fatalf("create file: %v", err)
	}
	service := newTestFolderService(t, tempDir)
	if _, err := service.addFolder(folderPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}

	var openedPath string
	var selected bool
	service.openFileManager = func(path string, selectFile bool) error {
		openedPath = path
		selected = selectFile
		return nil
	}

	if err := service.OpenInFileManager(folderPath, filePath); err != nil {
		t.Fatalf("open file in file manager: %v", err)
	}
	expectedPath, err := filepath.EvalSymlinks(filePath)
	if err != nil {
		t.Fatalf("resolve file path: %v", err)
	}
	if openedPath != expectedPath || !selected {
		t.Fatalf("open file manager called with path %q, selected %t", openedPath, selected)
	}
}

func TestOpenInFileManagerRejectsPathOutsideRegisteredFolder(t *testing.T) {
	tempDir := t.TempDir()
	folderPath := filepath.Join(tempDir, "Documents")
	outsidePath := filepath.Join(tempDir, "outside.txt")
	if err := os.Mkdir(folderPath, 0o755); err != nil {
		t.Fatalf("create folder: %v", err)
	}
	if err := os.WriteFile(outsidePath, []byte("outside"), 0o644); err != nil {
		t.Fatalf("create outside file: %v", err)
	}
	service := newTestFolderService(t, tempDir)
	if _, err := service.addFolder(folderPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	called := false
	service.openFileManager = func(string, bool) error {
		called = true
		return nil
	}

	err := service.OpenInFileManager(folderPath, outsidePath)
	if err == nil {
		t.Fatal("expected path outside the registered folder to be rejected")
	}
	if called {
		t.Fatal("file manager was opened for a path outside the registered folder")
	}
}

func TestOpenInFileManagerRejectsSymlinkOutsideRegisteredFolder(t *testing.T) {
	tempDir := t.TempDir()
	folderPath := filepath.Join(tempDir, "Documents")
	outsidePath := filepath.Join(tempDir, "Outside")
	symlinkPath := filepath.Join(folderPath, "outside-link")
	if err := os.Mkdir(folderPath, 0o755); err != nil {
		t.Fatalf("create folder: %v", err)
	}
	if err := os.Mkdir(outsidePath, 0o755); err != nil {
		t.Fatalf("create outside folder: %v", err)
	}
	if err := os.Symlink(outsidePath, symlinkPath); err != nil {
		t.Skipf("create symlink: %v", err)
	}
	service := newTestFolderService(t, tempDir)
	if _, err := service.addFolder(folderPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	called := false
	service.openFileManager = func(string, bool) error {
		called = true
		return nil
	}

	err := service.OpenInFileManager(folderPath, symlinkPath)
	if err == nil {
		t.Fatal("expected symlink outside the registered folder to be rejected")
	}
	if called {
		t.Fatal("file manager was opened for a symlink outside the registered folder")
	}
}

func TestSetClipboardFilesRejectsInvalidSelections(t *testing.T) {
	tempDir := t.TempDir()
	folderPath := filepath.Join(tempDir, "Documents")
	outsidePath := filepath.Join(tempDir, "outside.txt")
	symlinkPath := filepath.Join(folderPath, "outside-link")
	if err := os.Mkdir(folderPath, 0o755); err != nil {
		t.Fatalf("create folder: %v", err)
	}
	if err := os.WriteFile(outsidePath, []byte("outside"), 0o644); err != nil {
		t.Fatalf("create outside file: %v", err)
	}
	if err := os.Symlink(outsidePath, symlinkPath); err != nil {
		t.Skipf("create symlink: %v", err)
	}
	service := newTestFolderService(t, tempDir)
	if _, err := service.addFolder(folderPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}

	tests := []struct {
		name  string
		paths []string
	}{
		{name: "empty selection"},
		{name: "registered root", paths: []string{folderPath}},
		{name: "outside registered root", paths: []string{outsidePath}},
		{name: "symlink", paths: []string{symlinkPath}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if err := service.SetClipboardFiles(folderPath, test.paths); err == nil {
				t.Fatal("expected invalid clipboard selection to be rejected")
			}
		})
	}
}

func TestDropEntriesMovesRegisteredSources(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	destinationPath := filepath.Join(rootPath, "Destination")
	sourcePath := filepath.Join(rootPath, "notes.txt")
	if err := os.MkdirAll(destinationPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sourcePath, []byte("notes"), 0o600); err != nil {
		t.Fatal(err)
	}
	service := newTestFolderService(t, tempDir)
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}

	result, err := service.DropEntries(rootPath, []string{sourcePath}, destinationPath, false)
	if err != nil {
		t.Fatalf("drop registered entry: %v", err)
	}
	if !result.Moved || result.Conflict {
		t.Fatalf("drop result = %#v, want moved", result)
	}
	if _, err := os.Stat(sourcePath); !os.IsNotExist(err) {
		t.Fatalf("source still exists after move: %v", err)
	}
	if contents, err := os.ReadFile(filepath.Join(destinationPath, "notes.txt")); err != nil || string(contents) != "notes" {
		t.Fatalf("moved contents = %q, err = %v", contents, err)
	}
}

func TestDropEntriesImportsExternalSources(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	destinationPath := filepath.Join(rootPath, "Destination")
	sourcePath := filepath.Join(tempDir, "notes.txt")
	if err := os.MkdirAll(destinationPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sourcePath, []byte("notes"), 0o600); err != nil {
		t.Fatal(err)
	}
	service := newTestFolderService(t, tempDir)
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}

	result, err := service.DropEntries(rootPath, []string{sourcePath}, destinationPath, false)
	if err != nil {
		t.Fatalf("drop external entry: %v", err)
	}
	if !result.Moved || result.Conflict {
		t.Fatalf("drop result = %#v, want imported", result)
	}
	if contents, err := os.ReadFile(sourcePath); err != nil || string(contents) != "notes" {
		t.Fatalf("external source contents = %q, err = %v", contents, err)
	}
	if contents, err := os.ReadFile(filepath.Join(destinationPath, "notes.txt")); err != nil || string(contents) != "notes" {
		t.Fatalf("imported contents = %q, err = %v", contents, err)
	}
}

func TestAddFolderPersistsAndDeduplicates(t *testing.T) {
	tempDir := t.TempDir()
	folderPath := filepath.Join(tempDir, "Documents")
	if err := os.Mkdir(folderPath, 0o755); err != nil {
		t.Fatal(err)
	}

	service := newTestFolderService(t, tempDir)
	first, err := service.addFolder(folderPath)
	if err != nil {
		t.Fatalf("add folder: %v", err)
	}
	second, err := service.addFolder(folderPath)
	if err != nil {
		t.Fatalf("add duplicate folder: %v", err)
	}

	if first.Path != second.Path {
		t.Fatalf("duplicate returned another path: %q != %q", first.Path, second.Path)
	}
	folders, err := service.ListFolders()
	if err != nil {
		t.Fatalf("list folders: %v", err)
	}
	if len(folders) != 1 {
		t.Fatalf("got %d folders, want 1", len(folders))
	}
	if folders[0].Name != "Documents" {
		t.Fatalf("got name %q, want Documents", folders[0].Name)
	}
}

func TestAddFolderRegistersWithServerBeforePersisting(t *testing.T) {
	tempDir := t.TempDir()
	folderPath := filepath.Join(tempDir, "Projects")
	if err := os.Mkdir(folderPath, 0o755); err != nil {
		t.Fatal(err)
	}
	modifiedAt := time.Date(2026, 12, 2, 9, 30, 0, 0, time.Local)
	if err := os.Chtimes(folderPath, modifiedAt, modifiedAt); err != nil {
		t.Fatal(err)
	}

	service := newTestFolderService(t, tempDir)
	remote := &recordingFolderRegistrar{remoteID: "remote-projects"}
	service.remote = remote

	folder, err := service.addFolder(folderPath)
	if err != nil {
		t.Fatalf("add folder: %v", err)
	}
	if folder.Name != "Projects" {
		t.Fatalf("folder name = %q, want Projects", folder.Name)
	}
	if len(remote.registrations) != 1 {
		t.Fatalf("server registrations = %d, want 1", len(remote.registrations))
	}
	registration := remote.registrations[0]
	if registration.name != "Projects" || !registration.modifiedAt.Equal(modifiedAt) {
		t.Fatalf("server registration = %#v", registration)
	}
	if folder.RemoteFolderID != "remote-projects" {
		t.Fatalf("remote folder ID = %q, want remote-projects", folder.RemoteFolderID)
	}
	persisted, _, err := service.folders.FindFolder(folderPath)
	if err != nil {
		t.Fatalf("read persisted folder: %v", err)
	}
	if persisted.RemoteFolderID != "remote-projects" {
		t.Fatalf("persisted remote folder ID = %q, want remote-projects", persisted.RemoteFolderID)
	}
}

func TestAddFolderServerFailureDoesNotPersistLocally(t *testing.T) {
	tempDir := t.TempDir()
	folderPath := filepath.Join(tempDir, "Projects")
	if err := os.Mkdir(folderPath, 0o755); err != nil {
		t.Fatal(err)
	}

	service := newTestFolderService(t, tempDir)
	service.remote = &recordingFolderRegistrar{err: errors.New("server rejected folder")}
	if _, err := service.addFolder(folderPath); err == nil {
		t.Fatal("expected the server failure to be returned")
	}
	folders, err := service.ListFolders()
	if err != nil {
		t.Fatalf("list folders: %v", err)
	}
	if len(folders) != 0 {
		t.Fatalf("persisted folders = %d, want 0", len(folders))
	}
}

func TestRefreshFoldersAddsMountsRenamesAndRemovesRemoteFolders(t *testing.T) {
	tempDir := t.TempDir()
	localPath := filepath.Join(tempDir, "Projects")
	if err := os.Mkdir(localPath, 0o755); err != nil {
		t.Fatal(err)
	}
	filePath := filepath.Join(localPath, "notes.txt")
	if err := os.WriteFile(filePath, []byte("notes"), 0o600); err != nil {
		t.Fatal(err)
	}
	modifiedAt := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	remote := &recordingFolderRegistrar{remoteFolders: []remoteFolder{{
		ID: "remote-projects", Name: "Projects", Revision: 1, ModifiedAt: modifiedAt,
	}}}
	service := newTestFolderService(t, tempDir)
	service.remote = remote

	folders, err := service.RefreshFolders()
	if err != nil {
		t.Fatalf("refresh folders: %v", err)
	}
	if len(folders) != 1 || folders[0].IsMounted() || folders[0].RemoteFolderID != "remote-projects" {
		t.Fatalf("remote folders = %#v", folders)
	}
	mounted, err := service.mountFolder("remote-projects", localPath)
	if err != nil {
		t.Fatalf("mount folder: %v", err)
	}
	if !mounted.IsMounted() || mounted.Path != localPath {
		t.Fatalf("mounted folder = %#v", mounted)
	}

	remote.remoteFolders[0].Name = "Work"
	remote.remoteFolders[0].Revision = 2
	folders, err = service.RefreshFolders()
	if err != nil {
		t.Fatalf("refresh renamed folder: %v", err)
	}
	if len(folders) != 1 || folders[0].Name != "Work" || folders[0].RemoteRevision != 2 || folders[0].Path != localPath {
		t.Fatalf("renamed folders = %#v", folders)
	}

	remote.remoteFolders = nil
	folders, err = service.RefreshFolders()
	if err != nil {
		t.Fatalf("refresh deleted folder: %v", err)
	}
	if len(folders) != 0 {
		t.Fatalf("folders after remote deletion = %#v", folders)
	}
	if content, err := os.ReadFile(filePath); err != nil || string(content) != "notes" {
		t.Fatalf("local file after remote deletion = %q, %v", content, err)
	}
}

func TestRemoveFolderDetachesDeviceWithoutDeletingRemoteFolder(t *testing.T) {
	tempDir := t.TempDir()
	folderPath := filepath.Join(tempDir, "Documents")
	if err := os.Mkdir(folderPath, 0o755); err != nil {
		t.Fatal(err)
	}
	remote := &recordingFolderRegistrar{remoteID: "remote-documents"}
	service := newTestFolderService(t, tempDir)
	service.remote = remote
	if _, err := service.addFolder(folderPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}

	if err := service.RemoveFolder(folderPath); err != nil {
		t.Fatalf("remove folder: %v", err)
	}
	folders, err := service.ListFolders()
	if err != nil {
		t.Fatalf("list folders: %v", err)
	}
	if len(folders) != 1 || folders[0].IsMounted() || folders[0].Path != "" {
		t.Fatalf("detached folders = %#v", folders)
	}
	if len(remote.deletions) != 0 {
		t.Fatalf("server deletions = %#v", remote.deletions)
	}
}

func TestAddFolderDoesNotRegisterExistingFolderAgain(t *testing.T) {
	tempDir := t.TempDir()
	folderPath := filepath.Join(tempDir, "Projects")
	if err := os.Mkdir(folderPath, 0o755); err != nil {
		t.Fatal(err)
	}

	service := newTestFolderService(t, tempDir)
	if _, err := service.addFolder(folderPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	remote := &recordingFolderRegistrar{}
	service.remote = remote
	if _, err := service.addFolder(folderPath); err != nil {
		t.Fatalf("add existing folder: %v", err)
	}
	if len(remote.registrations) != 0 {
		t.Fatalf("server registrations = %d, want 0", len(remote.registrations))
	}
}

func TestAddFolderRejectsFile(t *testing.T) {
	tempDir := t.TempDir()
	filePath := filepath.Join(tempDir, "notes.txt")
	if err := os.WriteFile(filePath, []byte("notes"), 0o600); err != nil {
		t.Fatal(err)
	}

	service := newTestFolderService(t, tempDir)
	if _, err := service.addFolder(filePath); err == nil {
		t.Fatal("expected a file path to be rejected")
	}
}

func TestRenameFolderUpdatesSharedNameWithoutRenamingDirectory(t *testing.T) {
	tempDir := t.TempDir()
	folderPath := filepath.Join(tempDir, "Documents")
	if err := os.Mkdir(folderPath, 0o755); err != nil {
		t.Fatal(err)
	}

	service := newTestFolderService(t, tempDir)
	remote := &recordingFolderRegistrar{remoteID: "remote-documents"}
	service.remote = remote
	folder, err := service.addFolder(folderPath)
	if err != nil {
		t.Fatalf("add folder: %v", err)
	}
	renamed, err := service.RenameFolder(folder.RemoteFolderID, "  工作资料  ")
	if err != nil {
		t.Fatalf("rename folder alias: %v", err)
	}
	if renamed.Name != "工作资料" || renamed.Path != folderPath {
		t.Fatalf("renamed folder = %#v", renamed)
	}
	if _, err := os.Stat(folderPath); err != nil {
		t.Fatalf("original directory changed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(tempDir, "工作资料")); !os.IsNotExist(err) {
		t.Fatalf("directory was renamed on disk: %v", err)
	}

	if _, err := service.addFolder(folderPath); err != nil {
		t.Fatalf("re-add folder: %v", err)
	}
	folders, err := service.ListFolders()
	if err != nil {
		t.Fatalf("list folders: %v", err)
	}
	if len(folders) != 1 || folders[0].Name != "工作资料" {
		t.Fatalf("folder alias was not preserved: %#v", folders)
	}
}

func TestRenameFolderRejectsEmptyAlias(t *testing.T) {
	tempDir := t.TempDir()
	folderPath := filepath.Join(tempDir, "Documents")
	if err := os.Mkdir(folderPath, 0o755); err != nil {
		t.Fatal(err)
	}
	service := newTestFolderService(t, tempDir)
	remote := &recordingFolderRegistrar{remoteID: "remote-documents"}
	service.remote = remote
	folder, err := service.addFolder(folderPath)
	if err != nil {
		t.Fatalf("add folder: %v", err)
	}
	if _, err := service.RenameFolder(folder.RemoteFolderID, "   "); err == nil {
		t.Fatal("expected an empty alias to be rejected")
	}
}

func TestUploadEntryValidatesRegisteredRootAndCallsServer(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	parentPath := filepath.Join(rootPath, "Documents")
	filePath := filepath.Join(parentPath, "notes.txt")
	if err := os.MkdirAll(parentPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filePath, []byte("notes"), 0o600); err != nil {
		t.Fatal(err)
	}

	service := newTestFolderService(t, tempDir)
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	notesHash := sha256.Sum256([]byte("notes"))
	remote := &recordingFolderRegistrar{uploadResult: &UploadResult{
		Files: 1,
		Bytes: 5,
		Synced: []syncedUploadEntry{{
			RelativePath: "Documents/notes.txt",
			Remote: remoteDirectoryEntry{
				ID: "remote-file", Revision: 2, ContentHash: fmt.Sprintf("%x", notesHash),
			},
		}},
	}}
	service.remote = remote
	if _, err := testStoreDB(t, service).Exec(`UPDATE folders SET remote_folder_id = 'remote-workspace' WHERE path = ?`, rootPath); err != nil {
		t.Fatal(err)
	}

	result, err := service.UploadEntry(rootPath, filePath)
	if err != nil {
		t.Fatalf("upload entry: %v", err)
	}
	resolvedFilePath, err := filepath.EvalSymlinks(filePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(remote.uploads) != 1 || remote.uploads[0] != resolvedFilePath {
		t.Fatalf("server uploads = %#v, want %q", remote.uploads, resolvedFilePath)
	}
	if len(remote.uploadParents) != 1 || remote.uploadParents[0] != "remote-workspace" {
		t.Fatalf("upload parent IDs = %#v, want remote-workspace", remote.uploadParents)
	}
	if len(remote.uploadPaths) != 1 || remote.uploadPaths[0] != "Documents" {
		t.Fatalf("upload relative parent paths = %#v, want Documents", remote.uploadPaths)
	}
	if result.Files != 1 || result.Bytes != 5 {
		t.Fatalf("upload result = %#v", result)
	}
	_, folderID, err := service.folders.FindFolder(rootPath)
	if err != nil {
		t.Fatal(err)
	}
	baseline, found, err := service.entries.EntrySyncBaseline(folderID, "Documents/notes.txt")
	if err != nil {
		t.Fatal(err)
	}
	if !found || baseline.RemoteEntryID != "remote-file" || baseline.RemoteRevision != 2 || baseline.ContentHash != fmt.Sprintf("%x", notesHash) {
		t.Fatalf("saved baseline = %#v, found = %v", baseline, found)
	}
}

func TestUploadEntryRejectsSyncNestInternalDirectory(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	internalPath := filepath.Join(rootPath, syncNestInternalDirectoryName)
	filePath := filepath.Join(internalPath, "partial.bin")
	if err := os.MkdirAll(internalPath, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filePath, []byte("partial"), 0o600); err != nil {
		t.Fatal(err)
	}

	service := newTestFolderService(t, tempDir)
	remote := &recordingFolderRegistrar{remoteID: "remote-workspace"}
	service.remote = remote
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	if _, err := service.UploadEntry(rootPath, filePath); err == nil || !strings.Contains(err.Error(), "内部目录") {
		t.Fatalf("internal-directory upload error = %v", err)
	}
	if len(remote.uploads) != 0 {
		t.Fatalf("server uploads = %#v, want none", remote.uploads)
	}
}

func TestUploadEntryRejectsPathOutsideRegisteredRoot(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	outsidePath := filepath.Join(tempDir, "outside.txt")
	if err := os.Mkdir(rootPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outsidePath, []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}

	service := newTestFolderService(t, tempDir)
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	remote := &recordingFolderRegistrar{}
	service.remote = remote

	if _, err := service.UploadEntry(rootPath, outsidePath); err == nil {
		t.Fatal("expected upload outside the registered root to fail")
	}
	if len(remote.uploads) != 0 {
		t.Fatalf("server uploads = %#v, want none", remote.uploads)
	}
}

func TestUploadEntryRejectsRootWithoutRemoteFolderID(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	filePath := filepath.Join(rootPath, "notes.txt")
	if err := os.Mkdir(rootPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filePath, []byte("notes"), 0o600); err != nil {
		t.Fatal(err)
	}

	service := newTestFolderService(t, tempDir)
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	remote := &recordingFolderRegistrar{}
	service.remote = remote

	if _, err := service.UploadEntry(rootPath, filePath); err == nil || err.Error() != "该根目录缺少服务器目录标识，请移除后重新添加" {
		t.Fatalf("upload without remote root error = %v", err)
	}
	if len(remote.uploads) != 0 {
		t.Fatalf("server uploads = %#v, want none", remote.uploads)
	}
}

func TestUploadEntryKeepsMultipleRootsIndependent(t *testing.T) {
	tempDir := t.TempDir()
	firstRoot := filepath.Join(tempDir, "First")
	secondRoot := filepath.Join(tempDir, "Second")
	firstFile := filepath.Join(firstRoot, "first.txt")
	secondFile := filepath.Join(secondRoot, "second.txt")
	for _, rootPath := range []string{firstRoot, secondRoot} {
		if err := os.Mkdir(rootPath, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(firstFile, []byte("first"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secondFile, []byte("second"), 0o600); err != nil {
		t.Fatal(err)
	}

	service := newTestFolderService(t, tempDir)
	remote := &recordingFolderRegistrar{remoteID: "remote-first"}
	service.remote = remote
	if _, err := service.addFolder(firstRoot); err != nil {
		t.Fatalf("add first root: %v", err)
	}
	remote.remoteID = "remote-second"
	if _, err := service.addFolder(secondRoot); err != nil {
		t.Fatalf("add second root: %v", err)
	}

	if _, err := service.UploadEntry(firstRoot, firstFile); err != nil {
		t.Fatalf("upload first root entry: %v", err)
	}
	if _, err := service.UploadEntry(secondRoot, secondFile); err != nil {
		t.Fatalf("upload second root entry: %v", err)
	}
	wantParents := []string{"remote-first", "remote-second"}
	if len(remote.uploadParents) != len(wantParents) {
		t.Fatalf("upload parent IDs = %#v", remote.uploadParents)
	}
	for index, want := range wantParents {
		if remote.uploadParents[index] != want {
			t.Fatalf("upload parent %d = %q, want %q", index, remote.uploadParents[index], want)
		}
	}
}

func TestRenameEntryRenamesDirectoryTreeAndRefreshesIndex(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	directoryPath := filepath.Join(rootPath, "Documents")
	nestedPath := filepath.Join(directoryPath, "notes.txt")
	if err := os.MkdirAll(directoryPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(nestedPath, []byte("notes"), 0o600); err != nil {
		t.Fatal(err)
	}

	service := newTestFolderService(t, tempDir)
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	if err := service.RenameEntry(rootPath, directoryPath, "Archive"); err != nil {
		t.Fatalf("rename entry: %v", err)
	}

	renamedNestedPath := filepath.Join(rootPath, "Archive", "notes.txt")
	if contents, err := os.ReadFile(renamedNestedPath); err != nil || string(contents) != "notes" {
		t.Fatalf("renamed nested file contents = %q, err = %v", contents, err)
	}
	if _, err := os.Stat(directoryPath); !os.IsNotExist(err) {
		t.Fatalf("old directory still exists: %v", err)
	}

	var activeNewPaths int
	if err := testStoreDB(t, service).QueryRow(
		`SELECT COUNT(*) FROM file_entries
		 WHERE relative_path IN ('Archive', 'Archive/notes.txt')
		   AND deleted_at IS NULL`,
	).Scan(&activeNewPaths); err != nil {
		t.Fatal(err)
	}
	if activeNewPaths != 2 {
		t.Fatalf("active renamed entries = %d, want 2", activeNewPaths)
	}
	var activeOldPaths int
	if err := testStoreDB(t, service).QueryRow(
		`SELECT COUNT(*) FROM file_entries
		 WHERE relative_path IN ('Documents', 'Documents/notes.txt')
		   AND deleted_at IS NULL`,
	).Scan(&activeOldPaths); err != nil {
		t.Fatal(err)
	}
	if activeOldPaths != 0 {
		t.Fatalf("active old entries = %d, want 0", activeOldPaths)
	}
}

func TestRenameEntryRejectsExistingNameWithoutChangingFiles(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	firstPath := filepath.Join(rootPath, "first.txt")
	secondPath := filepath.Join(rootPath, "second.txt")
	if err := os.MkdirAll(rootPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(firstPath, []byte("first"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secondPath, []byte("second"), 0o600); err != nil {
		t.Fatal(err)
	}

	service := newTestFolderService(t, tempDir)
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	if err := service.RenameEntry(rootPath, firstPath, "second.txt"); err == nil {
		t.Fatal("expected an existing name conflict")
	}
	for path, expected := range map[string]string{firstPath: "first", secondPath: "second"} {
		contents, err := os.ReadFile(path)
		if err != nil || string(contents) != expected {
			t.Fatalf("file %q contents = %q, err = %v", path, contents, err)
		}
	}
}

func TestRenameEntryRejectsInvalidName(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	filePath := filepath.Join(rootPath, "notes.txt")
	if err := os.MkdirAll(rootPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filePath, []byte("notes"), 0o600); err != nil {
		t.Fatal(err)
	}

	service := newTestFolderService(t, tempDir)
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	for _, name := range []string{"", "..", "nested/name.txt", `nested\name.txt`} {
		if err := service.RenameEntry(rootPath, filePath, name); err == nil {
			t.Fatalf("expected name %q to be rejected", name)
		}
	}
}

func TestRemoveFolderDeletesRecordAndIndexButPreservesFiles(t *testing.T) {
	tempDir := t.TempDir()
	folderPath := filepath.Join(tempDir, "Documents")
	filePath := filepath.Join(folderPath, "notes.txt")
	if err := os.Mkdir(folderPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filePath, []byte("notes"), 0o600); err != nil {
		t.Fatal(err)
	}

	service := newTestFolderService(t, tempDir)
	if _, err := service.addFolder(folderPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	if err := service.RemoveFolder(folderPath); err != nil {
		t.Fatalf("remove folder: %v", err)
	}

	folders, err := service.ListFolders()
	if err != nil {
		t.Fatalf("list folders: %v", err)
	}
	if len(folders) != 0 {
		t.Fatalf("got %d folders after removal, want 0", len(folders))
	}
	var indexedEntries int
	if err := testStoreDB(t, service).QueryRow(`SELECT COUNT(*) FROM file_entries`).Scan(&indexedEntries); err != nil {
		t.Fatal(err)
	}
	if indexedEntries != 0 {
		t.Fatalf("got %d indexed entries after removal, want 0", indexedEntries)
	}
	if _, err := os.Stat(filePath); err != nil {
		t.Fatalf("source file was removed: %v", err)
	}
}

func TestDeleteFolderDeletesServerFolderAndLocalRecord(t *testing.T) {
	tempDir := t.TempDir()
	folderPath := filepath.Join(tempDir, "Documents")
	if err := os.Mkdir(folderPath, 0o755); err != nil {
		t.Fatal(err)
	}

	service := newTestFolderService(t, tempDir)
	remote := &recordingFolderRegistrar{remoteID: "remote-documents"}
	service.remote = remote
	if _, err := service.addFolder(folderPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	if err := service.DeleteFolder("remote-documents", 1); err != nil {
		t.Fatalf("delete folder: %v", err)
	}
	if len(remote.deletions) != 1 || remote.deletions[0] != "remote-documents" {
		t.Fatalf("server deletions = %#v", remote.deletions)
	}
}

func TestDeleteFolderServerFailurePreservesLocalRecord(t *testing.T) {
	tempDir := t.TempDir()
	folderPath := filepath.Join(tempDir, "Documents")
	if err := os.Mkdir(folderPath, 0o755); err != nil {
		t.Fatal(err)
	}

	service := newTestFolderService(t, tempDir)
	remote := &recordingFolderRegistrar{remoteID: "remote-documents"}
	service.remote = remote
	if _, err := service.addFolder(folderPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	remote.err = errors.New("server rejected deletion")
	if err := service.DeleteFolder("remote-documents", 1); err == nil {
		t.Fatal("expected the server failure to be returned")
	}
	folders, err := service.ListFolders()
	if err != nil {
		t.Fatalf("list folders: %v", err)
	}
	if len(folders) != 1 || folders[0].Path != folderPath {
		t.Fatalf("folders after failed removal = %#v", folders)
	}
}

func TestRemoveFolderRejectsUnknownPath(t *testing.T) {
	service := newTestFolderService(t, t.TempDir())
	if err := service.RemoveFolder(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("expected an unknown folder to be rejected")
	}
}

func TestRemoveFolderStopsWatchingDirectory(t *testing.T) {
	tempDir := t.TempDir()
	folderPath := filepath.Join(tempDir, "Watched")
	if err := os.MkdirAll(filepath.Join(folderPath, "nested"), 0o755); err != nil {
		t.Fatal(err)
	}

	service := newTestFolderService(t, tempDir)
	if _, err := service.addFolder(folderPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	watcher, err := newFolderWatcher(service)
	if err != nil {
		t.Fatalf("start folder watcher: %v", err)
	}
	service.watcher = watcher
	t.Cleanup(watcher.close)

	if err := service.RemoveFolder(folderPath); err != nil {
		t.Fatalf("remove folder: %v", err)
	}
	watcher.mu.Lock()
	rootCount := len(watcher.roots)
	watcher.mu.Unlock()
	if rootCount != 0 {
		t.Fatalf("watcher has %d roots after removal, want 0", rootCount)
	}
	for _, watchedPath := range watcher.watcher.WatchList() {
		if pathWithinRoot(folderPath, watchedPath) {
			t.Fatalf("removed folder is still watched: %s", watchedPath)
		}
	}
}

func TestListDirectoryReturnsFoldersFirst(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	if err := os.Mkdir(rootPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(rootPath, "Sources"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rootPath, "README.md"), []byte("syncnest"), 0o600); err != nil {
		t.Fatal(err)
	}

	service := newTestFolderService(t, tempDir)
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	listing, err := service.ListDirectory(rootPath, rootPath)
	if err != nil {
		t.Fatalf("list directory: %v", err)
	}
	if len(listing.Entries) != 2 {
		t.Fatalf("got %d entries, want 2", len(listing.Entries))
	}
	if !listing.Entries[0].IsDirectory || listing.Entries[0].Name != "Sources" {
		t.Fatalf("first entry = %#v, want Sources directory", listing.Entries[0])
	}
	if listing.Entries[1].Name != "README.md" || listing.Entries[1].Size != 8 {
		t.Fatalf("second entry = %#v, want README.md", listing.Entries[1])
	}
}

func TestListDirectoryReportsRecursiveDirectorySize(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	directoryPath := filepath.Join(rootPath, "Data_100%")
	if err := os.MkdirAll(filepath.Join(directoryPath, "Nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directoryPath, "first.bin"), []byte("12345"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directoryPath, "Nested", "second.bin"), []byte("1234567"), 0o600); err != nil {
		t.Fatal(err)
	}

	service := newTestFolderService(t, tempDir)
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	listing, err := service.ListDirectory(rootPath, rootPath)
	if err != nil {
		t.Fatalf("list directory: %v", err)
	}
	if len(listing.Entries) != 1 {
		t.Fatalf("got %d entries, want 1", len(listing.Entries))
	}
	if got := listing.Entries[0].Size; got != 12 {
		t.Fatalf("recursive directory size = %d, want 12", got)
	}

	details, err := service.GetFileDetails(rootPath, directoryPath)
	if err != nil {
		t.Fatalf("get directory details: %v", err)
	}
	if details.Size != 12 {
		t.Fatalf("directory details size = %d, want 12", details.Size)
	}
}

func TestGetFileDetailsComputesAndPersistsHash(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	filePath := filepath.Join(rootPath, "hello.txt")
	contents := []byte("hello")
	if err := os.Mkdir(rootPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filePath, contents, 0o640); err != nil {
		t.Fatal(err)
	}

	service := newTestFolderService(t, tempDir)
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	details, err := service.GetFileDetails(rootPath, filePath)
	if err != nil {
		t.Fatalf("get file details: %v", err)
	}
	expectedHash := fmt.Sprintf("%x", sha256.Sum256(contents))
	if details.ContentHash != expectedHash {
		t.Fatalf("content hash = %q, want %q", details.ContentHash, expectedHash)
	}
	if details.Name != "hello.txt" || details.Size != int64(len(contents)) {
		t.Fatalf("file details = %#v", details)
	}
	if details.SyncStatus != "pending" {
		t.Fatalf("sync status = %q, want pending", details.SyncStatus)
	}
	if details.ModifiedAt == "" || details.IndexedAt == "" {
		t.Fatalf("missing timestamps in details: %#v", details)
	}

	var storedHash string
	if err := testStoreDB(t, service).QueryRow(
		`SELECT content_hash FROM file_entries WHERE relative_path = 'hello.txt'`,
	).Scan(&storedHash); err != nil {
		t.Fatal(err)
	}
	if storedHash != expectedHash {
		t.Fatalf("stored hash = %q, want %q", storedHash, expectedHash)
	}
}

func TestDeleteEntryRemovesDiskContentsAndMarksIndexDeleted(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	directoryPath := filepath.Join(rootPath, "Archive")
	filePath := filepath.Join(directoryPath, "notes.txt")
	if err := os.MkdirAll(directoryPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filePath, []byte("notes"), 0o600); err != nil {
		t.Fatal(err)
	}

	service := newTestFolderService(t, tempDir)
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	if err := service.DeleteEntry(rootPath, directoryPath); err != nil {
		t.Fatalf("delete entry: %v", err)
	}
	if _, err := os.Stat(directoryPath); !os.IsNotExist(err) {
		t.Fatalf("deleted directory still exists or stat failed unexpectedly: %v", err)
	}
	var activeEntries int
	if err := testStoreDB(t, service).QueryRow(
		`SELECT COUNT(*) FROM file_entries
		 WHERE (relative_path = 'Archive' OR relative_path LIKE 'Archive/%')
		   AND deleted_at IS NULL`,
	).Scan(&activeEntries); err != nil {
		t.Fatal(err)
	}
	if activeEntries != 0 {
		t.Fatalf("got %d active index entries after deletion, want 0", activeEntries)
	}
}

func TestDeleteEntryRejectsPathOutsideRegisteredRoot(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	outsidePath := filepath.Join(tempDir, "outside.txt")
	if err := os.Mkdir(rootPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outsidePath, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}

	service := newTestFolderService(t, tempDir)
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	if err := service.DeleteEntry(rootPath, outsidePath); err == nil {
		t.Fatal("expected deleting outside the registered root to fail")
	}
	if _, err := os.Stat(outsidePath); err != nil {
		t.Fatalf("outside file was changed: %v", err)
	}
}

func TestMoveEntryMovesFileAndRebuildsIndex(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	destinationPath := filepath.Join(rootPath, "Archive")
	sourcePath := filepath.Join(rootPath, "notes.txt")
	targetPath := filepath.Join(destinationPath, "notes.txt")
	if err := os.MkdirAll(destinationPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sourcePath, []byte("notes"), 0o600); err != nil {
		t.Fatal(err)
	}

	service := newTestFolderService(t, tempDir)
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	result, err := service.MoveEntry(rootPath, sourcePath, destinationPath)
	if err != nil {
		t.Fatalf("move entry: %v", err)
	}
	if !result.Moved || result.Conflict {
		t.Fatalf("move result = %#v, want moved", result)
	}
	if _, err := os.Stat(sourcePath); !os.IsNotExist(err) {
		t.Fatalf("source still exists or stat failed unexpectedly: %v", err)
	}
	if contents, err := os.ReadFile(targetPath); err != nil || string(contents) != "notes" {
		t.Fatalf("moved file contents = %q, err = %v", contents, err)
	}

	var activeOldPath, activeNewPath int
	if err := testStoreDB(t, service).QueryRow(
		`SELECT COUNT(*) FROM file_entries WHERE relative_path = 'notes.txt' AND deleted_at IS NULL`,
	).Scan(&activeOldPath); err != nil {
		t.Fatal(err)
	}
	if err := testStoreDB(t, service).QueryRow(
		`SELECT COUNT(*) FROM file_entries WHERE relative_path = 'Archive/notes.txt' AND deleted_at IS NULL`,
	).Scan(&activeNewPath); err != nil {
		t.Fatal(err)
	}
	if activeOldPath != 0 || activeNewPath != 1 {
		t.Fatalf("active old/new index counts = %d/%d, want 0/1", activeOldPath, activeNewPath)
	}
}

func TestMoveEntryRejectsDirectoryDescendantAndNameCollision(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	sourceDirectory := filepath.Join(rootPath, "Source")
	nestedDirectory := filepath.Join(sourceDirectory, "Nested")
	destinationDirectory := filepath.Join(rootPath, "Destination")
	if err := os.MkdirAll(nestedDirectory, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(destinationDirectory, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rootPath, "same.txt"), []byte("source"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(destinationDirectory, "same.txt"), []byte("destination"), 0o600); err != nil {
		t.Fatal(err)
	}

	service := newTestFolderService(t, tempDir)
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	if _, err := service.MoveEntry(rootPath, sourceDirectory, nestedDirectory); err == nil {
		t.Fatal("expected moving a directory into its descendant to fail")
	}
	result, err := service.MoveEntry(rootPath, filepath.Join(rootPath, "same.txt"), destinationDirectory)
	if err != nil {
		t.Fatalf("check move collision: %v", err)
	}
	if !result.Conflict || result.Moved || result.ExistingName != "same.txt" {
		t.Fatalf("move collision result = %#v", result)
	}
	if contents, err := os.ReadFile(filepath.Join(rootPath, "same.txt")); err != nil || string(contents) != "source" {
		t.Fatalf("source collision file changed: contents = %q, err = %v", contents, err)
	}
}

func TestMoveEntriesMovesAllSelectedItems(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	destinationPath := filepath.Join(rootPath, "Archive")
	firstPath := filepath.Join(rootPath, "first.txt")
	secondPath := filepath.Join(rootPath, "second.txt")
	if err := os.MkdirAll(destinationPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(firstPath, []byte("first"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secondPath, []byte("second"), 0o600); err != nil {
		t.Fatal(err)
	}

	service := newTestFolderService(t, tempDir)
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	result, err := service.MoveEntries(rootPath, []string{firstPath, secondPath}, destinationPath)
	if err != nil {
		t.Fatalf("move entries: %v", err)
	}
	if !result.Moved || result.Conflict {
		t.Fatalf("move result = %#v, want moved", result)
	}
	for _, name := range []string{"first.txt", "second.txt"} {
		if _, err := os.Stat(filepath.Join(destinationPath, name)); err != nil {
			t.Fatalf("moved item %q: %v", name, err)
		}
	}
}

func TestMoveEntriesConflictLeavesEverySourceInPlace(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	destinationPath := filepath.Join(rootPath, "Archive")
	firstPath := filepath.Join(rootPath, "first.txt")
	secondPath := filepath.Join(rootPath, "second.txt")
	if err := os.MkdirAll(destinationPath, 0o755); err != nil {
		t.Fatal(err)
	}
	for path, contents := range map[string]string{
		firstPath:  "first",
		secondPath: "second",
		filepath.Join(destinationPath, "second.txt"): "existing",
	} {
		if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	service := newTestFolderService(t, tempDir)
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	result, err := service.MoveEntries(rootPath, []string{firstPath, secondPath}, destinationPath)
	if err != nil {
		t.Fatalf("check batch conflict: %v", err)
	}
	if !result.Conflict || result.Moved || len(result.ExistingNames) != 1 || result.ExistingNames[0] != "second.txt" {
		t.Fatalf("move conflict result = %#v", result)
	}
	for _, path := range []string{firstPath, secondPath} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("source moved despite batch conflict: %s: %v", path, err)
		}
	}
	if _, err := os.Stat(filepath.Join(destinationPath, "first.txt")); !os.IsNotExist(err) {
		t.Fatalf("non-conflicting source moved despite batch conflict: %v", err)
	}
}

func TestCopyEntriesCopiesFilesAndDirectoryTrees(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	destinationPath := filepath.Join(rootPath, "Copies")
	filePath := filepath.Join(rootPath, "first.txt")
	directoryPath := filepath.Join(rootPath, "Documents")
	nestedPath := filepath.Join(directoryPath, "Nested", "notes.txt")
	if err := os.MkdirAll(filepath.Dir(nestedPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(destinationPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filePath, []byte("first"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(nestedPath, []byte("nested"), 0o600); err != nil {
		t.Fatal(err)
	}

	service := newTestFolderService(t, tempDir)
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	result, err := service.CopyEntries(rootPath, []string{filePath, directoryPath}, destinationPath, false)
	if err != nil {
		t.Fatalf("copy entries: %v", err)
	}
	if !result.Moved || result.Conflict {
		t.Fatalf("copy result = %#v, want copied", result)
	}
	for _, path := range []string{filePath, nestedPath} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("source missing after copy: %s: %v", path, err)
		}
	}
	if contents, err := os.ReadFile(filepath.Join(destinationPath, "first.txt")); err != nil || string(contents) != "first" {
		t.Fatalf("copied file contents = %q, err = %v", contents, err)
	}
	if contents, err := os.ReadFile(filepath.Join(destinationPath, "Documents", "Nested", "notes.txt")); err != nil || string(contents) != "nested" {
		t.Fatalf("copied nested file contents = %q, err = %v", contents, err)
	}
	var indexedCopies int
	if err := testStoreDB(t, service).QueryRow(
		`SELECT COUNT(*) FROM file_entries
		 WHERE relative_path IN ('Copies/first.txt', 'Copies/Documents/Nested/notes.txt')
		   AND deleted_at IS NULL`,
	).Scan(&indexedCopies); err != nil {
		t.Fatal(err)
	}
	if indexedCopies != 2 {
		t.Fatalf("indexed copied files = %d, want 2", indexedCopies)
	}
}

func TestCopyEntriesCopiesFilesAndDirectoriesToRegisteredRoot(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	sourceDirectory := filepath.Join(rootPath, "Source")
	filePath := filepath.Join(sourceDirectory, "notes.txt")
	directoryPath := filepath.Join(sourceDirectory, "Documents")
	nestedPath := filepath.Join(directoryPath, "nested.txt")
	if err := os.MkdirAll(directoryPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filePath, []byte("notes"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(nestedPath, []byte("nested"), 0o600); err != nil {
		t.Fatal(err)
	}

	service := newTestFolderService(t, tempDir)
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	result, err := service.CopyEntries(rootPath, []string{filePath, directoryPath}, rootPath, false)
	if err != nil {
		t.Fatalf("copy entries to registered root: %v", err)
	}
	if !result.Moved || result.Conflict {
		t.Fatalf("copy result = %#v, want copied", result)
	}
	for path, expected := range map[string]string{
		filepath.Join(rootPath, "notes.txt"):               "notes",
		filepath.Join(rootPath, "Documents", "nested.txt"): "nested",
		filePath:   "notes",
		nestedPath: "nested",
	} {
		contents, err := os.ReadFile(path)
		if err != nil || string(contents) != expected {
			t.Fatalf("file %q contents = %q, err = %v", path, contents, err)
		}
	}
}

func TestCopyEntriesRejectsDestinationAboveRegisteredRoot(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	filePath := filepath.Join(rootPath, "notes.txt")
	if err := os.MkdirAll(rootPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filePath, []byte("notes"), 0o600); err != nil {
		t.Fatal(err)
	}

	service := newTestFolderService(t, tempDir)
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	if _, err := service.CopyEntries(rootPath, []string{filePath}, tempDir, false); err == nil {
		t.Fatal("expected destination above registered root to be rejected")
	}
	if _, err := os.Stat(filepath.Join(tempDir, "notes.txt")); !os.IsNotExist(err) {
		t.Fatalf("file copied above registered root: %v", err)
	}
}

func TestCopyEntriesConflictCreatesNoCopies(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	destinationPath := filepath.Join(rootPath, "Copies")
	firstPath := filepath.Join(rootPath, "first.txt")
	secondPath := filepath.Join(rootPath, "second.txt")
	if err := os.MkdirAll(destinationPath, 0o755); err != nil {
		t.Fatal(err)
	}
	for path, contents := range map[string]string{
		firstPath:  "first",
		secondPath: "second",
		filepath.Join(destinationPath, "second.txt"): "existing",
	} {
		if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	service := newTestFolderService(t, tempDir)
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	result, err := service.CopyEntries(rootPath, []string{firstPath, secondPath}, destinationPath, false)
	if err != nil {
		t.Fatalf("check copy conflict: %v", err)
	}
	if !result.Conflict || result.Moved || len(result.ExistingNames) != 1 || result.ExistingNames[0] != "second.txt" {
		t.Fatalf("copy conflict result = %#v", result)
	}
	if !result.Overwritable {
		t.Fatalf("copy conflict should allow overwriting regular files: %#v", result)
	}
	if _, err := os.Stat(filepath.Join(destinationPath, "first.txt")); !os.IsNotExist(err) {
		t.Fatalf("non-conflicting item copied despite batch conflict: %v", err)
	}
}

func TestCopyEntriesOverwriteReplacesConflictingFiles(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	destinationPath := filepath.Join(rootPath, "Copies")
	firstPath := filepath.Join(rootPath, "first.txt")
	secondPath := filepath.Join(rootPath, "second.txt")
	if err := os.MkdirAll(destinationPath, 0o755); err != nil {
		t.Fatal(err)
	}
	for path, contents := range map[string]string{
		firstPath:  "new first",
		secondPath: "new second",
		filepath.Join(destinationPath, "second.txt"): "old second",
	} {
		if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	service := newTestFolderService(t, tempDir)
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	result, err := service.CopyEntries(rootPath, []string{firstPath, secondPath}, destinationPath, true)
	if err != nil {
		t.Fatalf("overwrite copy entries: %v", err)
	}
	if !result.Moved || result.Conflict {
		t.Fatalf("overwrite result = %#v, want copied", result)
	}
	for path, expected := range map[string]string{
		filepath.Join(destinationPath, "first.txt"):  "new first",
		filepath.Join(destinationPath, "second.txt"): "new second",
		firstPath:  "new first",
		secondPath: "new second",
	} {
		contents, err := os.ReadFile(path)
		if err != nil || string(contents) != expected {
			t.Fatalf("file %q contents = %q, err = %v", path, contents, err)
		}
	}
	items, err := os.ReadDir(destinationPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		if strings.HasPrefix(item.Name(), ".syncnest-overwrite-") {
			t.Fatalf("temporary overwrite directory was not removed: %q", item.Name())
		}
	}
	var indexedCopies int
	if err := testStoreDB(t, service).QueryRow(
		`SELECT COUNT(*) FROM file_entries
		 WHERE relative_path IN ('Copies/first.txt', 'Copies/second.txt')
		   AND deleted_at IS NULL`,
	).Scan(&indexedCopies); err != nil {
		t.Fatal(err)
	}
	if indexedCopies != 2 {
		t.Fatalf("indexed overwritten files = %d, want 2", indexedCopies)
	}
}

func TestCopyEntriesRejectsDirectoryOverwrite(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	sourcePath := filepath.Join(rootPath, "Source", "Documents")
	destinationPath := filepath.Join(rootPath, "Copies")
	targetPath := filepath.Join(destinationPath, "Documents")
	if err := os.MkdirAll(sourcePath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(targetPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(targetPath, "keep.txt"), []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}

	service := newTestFolderService(t, tempDir)
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	result, err := service.CopyEntries(rootPath, []string{sourcePath}, destinationPath, false)
	if err != nil {
		t.Fatalf("check directory conflict: %v", err)
	}
	if !result.Conflict || result.Overwritable {
		t.Fatalf("directory conflict result = %#v", result)
	}
	if _, err := service.CopyEntries(rootPath, []string{sourcePath}, destinationPath, true); err == nil {
		t.Fatal("expected directory overwrite to be rejected")
	}
	contents, err := os.ReadFile(filepath.Join(targetPath, "keep.txt"))
	if err != nil || string(contents) != "keep" {
		t.Fatalf("existing directory changed after rejected overwrite: contents = %q, err = %v", contents, err)
	}
}

func TestImportEntriesCopiesExternalFilesAndDirectoryTrees(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	destinationPath := filepath.Join(rootPath, "Imported")
	externalPath := filepath.Join(tempDir, "External")
	filePath := filepath.Join(externalPath, "notes.txt")
	directoryPath := filepath.Join(externalPath, "Documents")
	nestedPath := filepath.Join(directoryPath, "nested.txt")
	if err := os.MkdirAll(destinationPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(directoryPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filePath, []byte("notes"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(nestedPath, []byte("nested"), 0o600); err != nil {
		t.Fatal(err)
	}

	service := newTestFolderService(t, tempDir)
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	result, err := service.ImportEntries(rootPath, []string{filePath, directoryPath}, destinationPath, false)
	if err != nil {
		t.Fatalf("import entries: %v", err)
	}
	if !result.Moved || result.Conflict {
		t.Fatalf("import result = %#v, want imported", result)
	}
	for path, expected := range map[string]string{
		filepath.Join(destinationPath, "notes.txt"):               "notes",
		filepath.Join(destinationPath, "Documents", "nested.txt"): "nested",
		filePath:   "notes",
		nestedPath: "nested",
	} {
		contents, err := os.ReadFile(path)
		if err != nil || string(contents) != expected {
			t.Fatalf("file %q contents = %q, err = %v", path, contents, err)
		}
	}
	var indexedImports int
	if err := testStoreDB(t, service).QueryRow(
		`SELECT COUNT(*) FROM file_entries
		 WHERE relative_path IN ('Imported/notes.txt', 'Imported/Documents/nested.txt')
		   AND deleted_at IS NULL`,
	).Scan(&indexedImports); err != nil {
		t.Fatal(err)
	}
	if indexedImports != 2 {
		t.Fatalf("indexed imported files = %d, want 2", indexedImports)
	}
}

func TestImportEntriesConflictCreatesNoCopies(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	destinationPath := filepath.Join(rootPath, "Imported")
	externalPath := filepath.Join(tempDir, "External")
	firstPath := filepath.Join(externalPath, "first.txt")
	secondPath := filepath.Join(externalPath, "second.txt")
	if err := os.MkdirAll(destinationPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(externalPath, 0o755); err != nil {
		t.Fatal(err)
	}
	for path, contents := range map[string]string{
		firstPath:  "first",
		secondPath: "second",
		filepath.Join(destinationPath, "second.txt"): "existing",
	} {
		if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	service := newTestFolderService(t, tempDir)
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	result, err := service.ImportEntries(rootPath, []string{firstPath, secondPath}, destinationPath, false)
	if err != nil {
		t.Fatalf("check import conflict: %v", err)
	}
	if !result.Conflict || result.Moved || len(result.ExistingNames) != 1 || result.ExistingNames[0] != "second.txt" {
		t.Fatalf("import conflict result = %#v", result)
	}
	if !result.Overwritable {
		t.Fatalf("import conflict should allow overwriting regular files: %#v", result)
	}
	if _, err := os.Stat(filepath.Join(destinationPath, "first.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("non-conflicting item imported despite batch conflict: %v", err)
	}
	result, err = service.DropEntries(rootPath, []string{firstPath, secondPath}, destinationPath, true)
	if err != nil {
		t.Fatalf("overwrite imported files: %v", err)
	}
	if !result.Moved || result.Conflict {
		t.Fatalf("overwrite import result = %#v, want imported", result)
	}
	for path, expected := range map[string]string{
		filepath.Join(destinationPath, "first.txt"):  "first",
		filepath.Join(destinationPath, "second.txt"): "second",
	} {
		contents, err := os.ReadFile(path)
		if err != nil || string(contents) != expected {
			t.Fatalf("imported file %q contents = %q, err = %v", path, contents, err)
		}
	}
}

func TestImportEntriesRejectsSymlinksBeforeCopying(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	destinationPath := filepath.Join(rootPath, "Imported")
	externalPath := filepath.Join(tempDir, "External")
	filePath := filepath.Join(externalPath, "first.txt")
	directoryPath := filepath.Join(externalPath, "Documents")
	symlinkPath := filepath.Join(directoryPath, "linked.txt")
	if err := os.MkdirAll(destinationPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(directoryPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filePath, []byte("first"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filePath, symlinkPath); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	service := newTestFolderService(t, tempDir)
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	if _, err := service.ImportEntries(rootPath, []string{filePath, directoryPath}, destinationPath, false); err == nil {
		t.Fatal("expected import containing a symlink to be rejected")
	}
	if _, err := os.Stat(filepath.Join(destinationPath, "first.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("file imported before symlink validation failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(destinationPath, "Documents")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("directory imported despite symlink rejection: %v", err)
	}
}

func TestListDirectoryRejectsPathOutsideRegisteredRoot(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	outsidePath := filepath.Join(tempDir, "Outside")
	if err := os.Mkdir(rootPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(outsidePath, 0o755); err != nil {
		t.Fatal(err)
	}

	service := newTestFolderService(t, tempDir)
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	if _, err := service.ListDirectory(rootPath, outsidePath); err == nil {
		t.Fatal("expected a path outside the registered root to be rejected")
	}
}

func TestAddFolderIndexesContents(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	if err := os.MkdirAll(filepath.Join(rootPath, "Sources"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rootPath, "README.md"), []byte("syncnest"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rootPath, "Sources", "main.go"), []byte("package main"), 0o600); err != nil {
		t.Fatal(err)
	}

	service := newTestFolderService(t, tempDir)
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}

	rows, err := testStoreDB(t, service).Query(`
		SELECT relative_path, entry_type, size, sync_status
		FROM file_entries
		ORDER BY relative_path
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()

	type indexedFile struct {
		entryType string
		size      int64
		status    string
	}
	indexed := make(map[string]indexedFile)
	for rows.Next() {
		var path string
		var file indexedFile
		if err := rows.Scan(&path, &file.entryType, &file.size, &file.status); err != nil {
			t.Fatal(err)
		}
		indexed[path] = file
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}

	if len(indexed) != 3 {
		t.Fatalf("indexed %d entries, want 3", len(indexed))
	}
	if got := indexed["README.md"]; got.entryType != "file" || got.size != 8 || got.status != "pending" {
		t.Fatalf("README.md index = %#v", got)
	}
	if got := indexed["Sources"]; got.entryType != "directory" || got.size != 0 {
		t.Fatalf("Sources index = %#v", got)
	}
	if got := indexed["Sources/main.go"]; got.entryType != "file" || got.size != 12 {
		t.Fatalf("Sources/main.go index = %#v", got)
	}
}

func TestListDirectoryRefreshesIndex(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	oldDirectory := filepath.Join(rootPath, "Old")
	if err := os.MkdirAll(oldDirectory, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(oldDirectory, "nested.txt"), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}

	service := newTestFolderService(t, tempDir)
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	filePath := filepath.Join(rootPath, "new.txt")
	if err := os.WriteFile(filePath, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := service.ListDirectory(rootPath, rootPath); err != nil {
		t.Fatalf("refresh directory: %v", err)
	}

	var count int
	if err := testStoreDB(t, service).QueryRow(
		`SELECT COUNT(*) FROM file_entries WHERE relative_path = 'new.txt' AND deleted_at IS NULL`,
	).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("new file index count = %d, want 1", count)
	}

	if err := os.Remove(filePath); err != nil {
		t.Fatal(err)
	}
	if _, err := service.ListDirectory(rootPath, rootPath); err != nil {
		t.Fatalf("refresh directory after removal: %v", err)
	}
	if err := testStoreDB(t, service).QueryRow(
		`SELECT COUNT(*) FROM file_entries WHERE relative_path = 'new.txt' AND deleted_at IS NULL`,
	).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("removed file index count = %d, want 0", count)
	}
	var status string
	var deletedAt string
	if err := testStoreDB(t, service).QueryRow(
		`SELECT sync_status, deleted_at FROM file_entries WHERE relative_path = 'new.txt'`,
	).Scan(&status, &deletedAt); err != nil {
		t.Fatal(err)
	}
	if status != "deleted" || deletedAt == "" {
		t.Fatalf("removed file state = %q, deleted_at = %q", status, deletedAt)
	}

	if err := os.RemoveAll(oldDirectory); err != nil {
		t.Fatal(err)
	}
	if _, err := service.ListDirectory(rootPath, rootPath); err != nil {
		t.Fatalf("refresh directory after removing subtree: %v", err)
	}
	if err := testStoreDB(t, service).QueryRow(
		`SELECT COUNT(*) FROM file_entries
		 WHERE (relative_path = 'Old' OR relative_path LIKE 'Old/%')
		   AND sync_status = 'deleted' AND deleted_at IS NOT NULL`,
	).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Fatalf("deleted subtree count = %d, want 2", count)
	}
}

func TestListDirectoryDoesNotHoldServiceLockDuringRemoteRequest(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	if err := os.Mkdir(rootPath, 0o755); err != nil {
		t.Fatal(err)
	}

	remote := &blockingDirectoryRegistrar{
		recordingFolderRegistrar: &recordingFolderRegistrar{},
		started:                  make(chan struct{}),
		release:                  make(chan struct{}),
	}
	service := newTestFolderService(t, tempDir)
	service.remote = remote
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}

	listed := make(chan error, 1)
	go func() {
		_, err := service.ListDirectory(rootPath, rootPath)
		listed <- err
	}()
	select {
	case <-remote.started:
	case <-time.After(time.Second):
		t.Fatal("remote directory request did not start")
	}

	lockAcquired := make(chan struct{})
	go func() {
		service.mu.Lock()
		service.mu.Unlock()
		close(lockAcquired)
	}()
	select {
	case <-lockAcquired:
	case <-time.After(time.Second):
		t.Fatal("service lock remained held during remote directory request")
	}

	close(remote.release)
	select {
	case err := <-listed:
		if err != nil {
			t.Fatalf("list directory: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("directory request did not finish")
	}
}

func TestFoldersJSONMigratesToSQLite(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	if err := os.Mkdir(rootPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rootPath, "legacy.txt"), []byte("legacy"), 0o600); err != nil {
		t.Fatal(err)
	}

	folders := []Folder{{
		Name:    "Workspace",
		Path:    rootPath,
		AddedAt: "2026-11-22T10:00:00Z",
	}}
	data, err := json.Marshal(folders)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tempDir, "folders.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}

	service := newTestFolderService(t, tempDir)
	got, err := service.ListFolders()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Path != rootPath {
		t.Fatalf("migrated folders = %#v", got)
	}

	var count int
	if err := testStoreDB(t, service).QueryRow(
		`SELECT COUNT(*) FROM file_entries WHERE relative_path = 'legacy.txt'`,
	).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("legacy file index count = %d, want 1", count)
	}
}

func TestFolderWatcherTracksFileChanges(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	if err := os.Mkdir(rootPath, 0o755); err != nil {
		t.Fatal(err)
	}

	service := newTestFolderService(t, tempDir)
	changes := make(chan string, 4)
	service.folderChanged = func(rootPath string) {
		changes <- rootPath
	}
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	watcher, err := newFolderWatcher(service)
	if err != nil {
		t.Fatalf("start watcher: %v", err)
	}
	service.watcher = watcher
	t.Cleanup(watcher.close)

	filePath := filepath.Join(rootPath, "watched.txt")
	if err := os.WriteFile(filePath, []byte("first"), 0o600); err != nil {
		t.Fatal(err)
	}
	waitForIndex(t, func() bool {
		var count int
		err := testStoreDB(t, service).QueryRow(
			`SELECT COUNT(*) FROM file_entries
			 WHERE relative_path = 'watched.txt' AND deleted_at IS NULL`,
		).Scan(&count)
		return err == nil && count == 1
	})
	select {
	case changedRoot := <-changes:
		if changedRoot != rootPath {
			t.Fatalf("changed root = %q, want %q", changedRoot, rootPath)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for folder change notification")
	}

	if _, err := testStoreDB(t, service).Exec(
		`UPDATE file_entries SET sync_status = 'synced' WHERE relative_path = 'watched.txt'`,
	); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filePath, []byte("second version"), 0o600); err != nil {
		t.Fatal(err)
	}
	waitForIndex(t, func() bool {
		var status string
		var size int64
		err := testStoreDB(t, service).QueryRow(
			`SELECT sync_status, size FROM file_entries WHERE relative_path = 'watched.txt'`,
		).Scan(&status, &size)
		return err == nil && status == "pending" && size == 14
	})

	if err := os.Remove(filePath); err != nil {
		t.Fatal(err)
	}
	waitForIndex(t, func() bool {
		var status string
		var deletedAt string
		err := testStoreDB(t, service).QueryRow(
			`SELECT sync_status, deleted_at FROM file_entries WHERE relative_path = 'watched.txt'`,
		).Scan(&status, &deletedAt)
		return err == nil && status == "deleted" && deletedAt != ""
	})
}

func TestFolderWatcherMarksMissingRootUnavailableWithoutDeletingEntries(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	if err := os.Mkdir(rootPath, 0o755); err != nil {
		t.Fatal(err)
	}
	filePath := filepath.Join(rootPath, "keep.txt")
	if err := os.WriteFile(filePath, []byte("keep"), 0o600); err != nil {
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

	if err := os.RemoveAll(rootPath); err != nil {
		t.Fatal(err)
	}
	waitForIndex(t, func() bool {
		folders, listErr := service.ListFolders()
		if listErr != nil || len(folders) != 1 || folders[0].Available {
			return false
		}
		var deletedAt sql.NullString
		queryErr := testStoreDB(t, service).QueryRow(
			`SELECT deleted_at FROM file_entries WHERE relative_path = 'keep.txt'`,
		).Scan(&deletedAt)
		return queryErr == nil && !deletedAt.Valid
	})
}

func waitForIndex(t *testing.T, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("timed out waiting for file index update")
}
