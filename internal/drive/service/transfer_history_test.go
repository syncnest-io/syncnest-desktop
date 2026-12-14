package service

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/syncnest-io/syncnest-desktop/internal/drive/model"
	dbkit "github.com/syncnest-io/syncnest-desktop/pkg/db"
)

func TestTransferStoreListsFiltersAndClearsRecords(t *testing.T) {
	service := newTestFolderService(t, t.TempDir())
	records := []model.TransferRecord{
		{Direction: "upload", Name: "old-upload.txt", State: "success", StartedAt: "2026-12-13T08:00:00Z", FinishedAt: "2026-12-13T08:00:01Z"},
		{Direction: "download", Name: "middle-download.txt", State: "success", StartedAt: "2026-12-13T08:01:00Z", FinishedAt: "2026-12-13T08:01:01Z"},
		{Direction: "upload", Name: "new-upload.txt", State: "error", StartedAt: "2026-12-13T08:02:00Z", FinishedAt: "2026-12-13T08:02:01Z"},
		{Direction: "download", Name: "new-download.txt", State: "error", StartedAt: "2026-12-13T08:03:00Z", FinishedAt: "2026-12-13T08:03:01Z"},
	}
	for index := range records {
		if err := service.transfers.Create(&records[index]); err != nil {
			t.Fatalf("create transfer record: %v", err)
		}
	}

	all, err := service.ListTransferRecords("", "", 10, 0)
	if err != nil {
		t.Fatalf("list all transfer records: %v", err)
	}
	if len(all) != 4 || all[0].Name != "new-download.txt" || all[3].Name != "old-upload.txt" {
		t.Fatalf("all transfer records = %#v, want newest first", all)
	}

	uploads, err := service.ListTransferRecords("upload", "", 10, 0)
	if err != nil {
		t.Fatalf("list upload records: %v", err)
	}
	if len(uploads) != 2 || uploads[0].Name != "new-upload.txt" || uploads[1].Name != "old-upload.txt" {
		t.Fatalf("upload records = %#v", uploads)
	}

	failures, err := service.ListTransferRecords("", "error", 10, 0)
	if err != nil {
		t.Fatalf("list failed records: %v", err)
	}
	if len(failures) != 2 || failures[0].Name != "new-download.txt" || failures[1].Name != "new-upload.txt" {
		t.Fatalf("failed records = %#v", failures)
	}

	page, err := service.ListTransferRecords("", "", 2, 1)
	if err != nil {
		t.Fatalf("list transfer record page: %v", err)
	}
	if len(page) != 2 || page[0].Name != "new-upload.txt" || page[1].Name != "middle-download.txt" {
		t.Fatalf("transfer record page = %#v", page)
	}

	if _, err := service.ListTransferRecords("sideways", "", 10, 0); err == nil {
		t.Fatal("invalid direction should fail")
	}
	if _, err := service.ListTransferRecords("", "pending", 10, 0); err == nil {
		t.Fatal("invalid state should fail")
	}

	deleted, err := service.DeleteTransferRecord(failures[0].ID)
	if err != nil {
		t.Fatalf("delete failed transfer record: %v", err)
	}
	if deleted != 1 {
		t.Fatalf("deleted transfer records = %d, want 1", deleted)
	}
	if _, err := service.DeleteTransferRecord(failures[0].ID); err == nil {
		t.Fatal("deleting a missing transfer record should fail")
	}

	deleted, err = service.ClearTransferRecords()
	if err != nil {
		t.Fatalf("clear transfer records: %v", err)
	}
	if deleted != 3 {
		t.Fatalf("deleted transfer records = %d, want 3", deleted)
	}
	remaining, err := service.ListTransferRecords("", "", 10, 0)
	if err != nil {
		t.Fatalf("list after clear: %v", err)
	}
	if len(remaining) != 0 {
		t.Fatalf("remaining transfer records = %#v, want none", remaining)
	}
}

func TestTransferHistoryPersistsAcrossServiceReopen(t *testing.T) {
	tempDir := t.TempDir()
	databasePath := filepath.Join(tempDir, "syncnest.db")
	legacyConfigPath := filepath.Join(tempDir, "folders.json")

	first, err := newFolderService(nil, databasePath, legacyConfigPath)
	if err != nil {
		t.Fatalf("create first folder service: %v", err)
	}
	record := model.TransferRecord{
		Direction:    "download",
		RootPath:     filepath.Join(tempDir, "Workspace"),
		Path:         filepath.Join(tempDir, "Workspace", "persisted.txt"),
		RelativePath: "persisted.txt",
		Name:         "persisted.txt",
		Size:         42,
		Transferred:  42,
		FileCount:    1,
		State:        "success",
		StartedAt:    "2026-12-13T09:00:00Z",
		FinishedAt:   "2026-12-13T09:00:01Z",
	}
	if err := first.transfers.Create(&record); err != nil {
		t.Fatalf("create persisted transfer record: %v", err)
	}
	if err := testStoreDB(t, first).Close(); err != nil {
		t.Fatalf("close first database: %v", err)
	}

	second, err := newFolderService(nil, databasePath, legacyConfigPath)
	if err != nil {
		t.Fatalf("reopen folder service: %v", err)
	}
	t.Cleanup(func() {
		if err := testStoreDB(t, second).Close(); err != nil {
			t.Errorf("close reopened database: %v", err)
		}
	})
	records, err := second.ListTransferRecords("", "", 10, 0)
	if err != nil {
		t.Fatalf("list persisted transfer records: %v", err)
	}
	if len(records) != 1 || records[0].Name != "persisted.txt" || records[0].Transferred != 42 {
		t.Fatalf("persisted transfer records = %#v", records)
	}
}

func TestUploadEntryPersistsSuccessAndFailureRecords(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	filePath := filepath.Join(rootPath, "notes.txt")
	contents := []byte("upload notes")
	if err := os.Mkdir(rootPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filePath, contents, 0o600); err != nil {
		t.Fatal(err)
	}
	remote := &recordingFolderRegistrar{
		remoteID:     "remote-root",
		uploadResult: &UploadResult{Files: 1, Bytes: int64(len(contents))},
	}
	service := newTestFolderService(t, tempDir)
	service.remote = remote
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}

	result, err := service.UploadEntry(rootPath, filePath)
	if err != nil {
		t.Fatalf("upload entry: %v", err)
	}
	if result.Bytes != int64(len(contents)) {
		t.Fatalf("upload bytes = %d, want %d", result.Bytes, len(contents))
	}
	records, err := service.ListTransferRecords("upload", "", 10, 0)
	if err != nil {
		t.Fatalf("list successful upload: %v", err)
	}
	if len(records) != 1 {
		t.Fatalf("successful upload records = %#v", records)
	}
	success := records[0]
	if success.State != "success" || success.RelativePath != "notes.txt" || success.Name != "notes.txt" ||
		success.FileCount != 1 || success.Transferred != int64(len(contents)) || success.StartedAt == "" || success.FinishedAt == "" {
		t.Fatalf("successful upload record = %#v", success)
	}

	remote.err = errors.New("server rejected upload")
	if _, err := service.UploadEntry(rootPath, filePath); err == nil {
		t.Fatal("failed upload should return an error")
	}
	records, err = service.ListTransferRecords("upload", "", 10, 0)
	if err != nil {
		t.Fatalf("list failed upload: %v", err)
	}
	if len(records) != 2 {
		t.Fatalf("upload records after failure = %#v", records)
	}
	failure := records[0]
	if failure.State != "error" || failure.RelativePath != "notes.txt" || failure.Detail != "server rejected upload" {
		t.Fatalf("failed upload record = %#v", failure)
	}
}

func TestDownloadEntryPersistsSuccessAndFailureRecords(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	targetPath := filepath.Join(rootPath, "remote.txt")
	contents := []byte("remote notes")
	if err := os.Mkdir(rootPath, 0o755); err != nil {
		t.Fatal(err)
	}
	remote := &recordingFolderRegistrar{
		remoteID: "remote-root",
		directoryEntriesByPath: map[string][]remoteDirectoryEntry{
			"": {{ID: "remote-file", Name: "remote.txt", Size: int64(len(contents)), Revision: 1, ContentHash: fmt.Sprintf("%x", sha256.Sum256(contents))}},
		},
		downloadContents: map[string][]byte{"remote.txt": contents},
	}
	service := newTestFolderService(t, tempDir)
	service.remote = remote
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}

	result, err := service.DownloadEntry(rootPath, targetPath)
	if err != nil {
		t.Fatalf("download entry: %v", err)
	}
	if result.Files != 1 || result.Bytes != int64(len(contents)) {
		t.Fatalf("download result = %#v", result)
	}
	records, err := service.ListTransferRecords("download", "", 10, 0)
	if err != nil {
		t.Fatalf("list successful download: %v", err)
	}
	if len(records) != 1 {
		t.Fatalf("successful download records = %#v", records)
	}
	success := records[0]
	if success.State != "success" || success.RelativePath != "remote.txt" || success.Name != "remote.txt" ||
		success.FileCount != 1 || success.Transferred != int64(len(contents)) {
		t.Fatalf("successful download record = %#v", success)
	}

	remote.err = errors.New("server download failed")
	if _, err := service.DownloadEntry(rootPath, targetPath); err == nil {
		t.Fatal("failed download should return an error")
	}
	records, err = service.ListTransferRecords("download", "", 10, 0)
	if err != nil {
		t.Fatalf("list failed download: %v", err)
	}
	if len(records) != 2 {
		t.Fatalf("download records after failure = %#v", records)
	}
	failure := records[0]
	if failure.State != "error" || failure.RelativePath != "remote.txt" || failure.Detail != "server download failed" {
		t.Fatalf("failed download record = %#v", failure)
	}
}

func TestTransferHistoryWriteFailureDoesNotChangeUploadResult(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	filePath := filepath.Join(rootPath, "notes.txt")
	contents := []byte("still uploaded")
	if err := os.Mkdir(rootPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filePath, contents, 0o600); err != nil {
		t.Fatal(err)
	}
	remote := &recordingFolderRegistrar{
		remoteID:     "remote-root",
		uploadResult: &UploadResult{Files: 1, Bytes: int64(len(contents))},
	}
	service := newTestFolderService(t, tempDir)
	service.remote = remote
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	service.transfers = newTransferStore(failingTransferRecordDAO{})

	result, err := service.UploadEntry(rootPath, filePath)
	if err != nil {
		t.Fatalf("upload should succeed when history persistence fails: %v", err)
	}
	if result == nil || result.Bytes != int64(len(contents)) {
		t.Fatalf("upload result = %#v, want successful result", result)
	}
}

type cancellableUploadRegistrar struct {
	*recordingFolderRegistrar
	started chan struct{}
}

func (r *cancellableUploadRegistrar) UploadEntry(ctx context.Context, _ string, _ string, _ string, _ bool, _ map[string]entrySyncBaseline, _ transferProgress, _ *bandwidthLimiter) (*UploadResult, error) {
	close(r.started)
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestPauseTransferCancelsTaskWithoutPersistingFailure(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	filePath := filepath.Join(rootPath, "large.bin")
	if err := os.Mkdir(rootPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filePath, []byte("pending upload"), 0o600); err != nil {
		t.Fatal(err)
	}
	remote := &cancellableUploadRegistrar{
		recordingFolderRegistrar: &recordingFolderRegistrar{remoteID: "remote-root"},
		started:                  make(chan struct{}),
	}
	service := newTestFolderService(t, tempDir)
	service.remote = remote
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}

	result := make(chan error, 1)
	go func() {
		_, err := service.UploadEntryWithTask("task-1", rootPath, filePath)
		result <- err
	}()
	<-remote.started
	if err := service.PauseTransfer("task-1"); err != nil {
		t.Fatalf("pause transfer: %v", err)
	}
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("upload error = %v, want context canceled", err)
	}
	records, err := service.ListTransferRecords("", "", 10, 0)
	if err != nil {
		t.Fatalf("list transfer records: %v", err)
	}
	if len(records) != 0 {
		t.Fatalf("paused transfer records = %#v, want none", records)
	}
	if err := service.PauseTransfer("task-1"); err == nil {
		t.Fatal("pausing a finished task should fail")
	}
}

type failingTransferRecordDAO struct{}

func (failingTransferRecordDAO) Create(context.Context, *model.TransferRecord, ...dbkit.Option) error {
	return fmt.Errorf("database unavailable")
}

func (failingTransferRecordDAO) Find(context.Context, *model.TransferRecordFilter, ...dbkit.Option) ([]*model.TransferRecord, error) {
	return nil, fmt.Errorf("database unavailable")
}

func (failingTransferRecordDAO) Delete(context.Context, *model.TransferRecordFilter) (int64, error) {
	return 0, fmt.Errorf("database unavailable")
}
