package drive

import (
	"os"

	"github.com/syncnest-io/syncnest-desktop/internal/drive/model"
)

// FolderDAO owns persistence for the folders table.
type FolderDAO interface {
	Close() error
	ListFolders() ([]model.Folder, error)
	FindFolder(path string) (model.Folder, int64, error)
	FindFolderByRemoteID(remoteFolderID string) (model.Folder, int64, error)
	UpsertFolder(folder model.Folder) (int64, error)
	RenameFolder(id int64, folder model.RemoteFolder) error
	DeleteFolder(id int64) error
	MountFolder(remoteFolderID, path string) (model.Folder, int64, error)
	DetachFolder(id int64) error
	SetIndexedAt(id int64, indexedAt string) error
	DeleteFolderByRemoteID(remoteFolderID string) (model.FolderMountChange, error)
	ReconcileRemoteFolders(remoteFolders []model.RemoteFolder) ([]model.FolderMountChange, error)
}

// FileEntryDAO owns persistence for the file_entries table.
type FileEntryDAO interface {
	EntryDetails(folderID int64, relativePath string) (model.IndexedEntryDetails, error)
	DirectorySize(folderID int64, relativePath string) (int64, error)
	UpdateEntryHash(folderID int64, relativePath, contentHash string) error
	EntrySyncBaseline(folderID int64, relativePath string) (model.EntrySyncBaseline, bool, error)
	SaveEntrySyncBaseline(folderID int64, relativePath, remoteEntryID string, remoteRevision uint64, contentHash string, size int64, modifiedAt string) error
	SetEntrySyncStatus(folderID int64, relativePath, status string) error
	UploadBaselines(folderID int64) (map[string]model.EntrySyncBaseline, error)
	DeleteFolderEntries(folderID int64) error
	MarkFolderEntriesDeleted(folderID int64) (string, error)
	ReplaceFolderIndex(folderID int64, rootPath string) (string, error)
	RefreshDirectory(folderID int64, rootPath, directoryPath string, items []os.DirEntry) (string, error)
}

// AppMetadataDAO owns persistence for the app_metadata table.
type AppMetadataDAO interface {
	Value(key string) (string, bool, error)
	Set(key, value string) error
}
