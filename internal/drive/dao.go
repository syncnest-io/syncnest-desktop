package drive

import (
	"context"
	"os"

	"github.com/syncnest-io/syncnest-desktop/internal/drive/model"
	"github.com/syncnest-io/syncnest-desktop/pkg/db"
)

// FolderDAO owns persistence for the folders table.
type FolderDAO interface {
	Create(ctx context.Context, record *model.FolderRecord, opts ...db.Option) error
	Update(ctx context.Context, filter *model.FolderRecordFilter, update map[string]any) (int64, error)
	UpdateOne(ctx context.Context, record *model.FolderRecord, update map[string]any) error
	Count(ctx context.Context, filter *model.FolderRecordFilter, opts ...db.Option) (int64, error)
	Find(ctx context.Context, filter *model.FolderRecordFilter, opts ...db.Option) ([]*model.FolderRecord, error)
	FindOneByID(ctx context.Context, id int64) (*model.FolderRecord, error)
	FindOne(ctx context.Context, filter *model.FolderRecordFilter, opts ...db.Option) (*model.FolderRecord, error)
	Delete(ctx context.Context, filter *model.FolderRecordFilter) (int64, error)
	DeleteOne(ctx context.Context, record *model.FolderRecord) error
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
	Create(ctx context.Context, record *model.FileEntryRecord, opts ...db.Option) error
	Update(ctx context.Context, filter *model.FileEntryRecordFilter, update map[string]any) (int64, error)
	UpdateOne(ctx context.Context, record *model.FileEntryRecord, update map[string]any) error
	Count(ctx context.Context, filter *model.FileEntryRecordFilter, opts ...db.Option) (int64, error)
	Find(ctx context.Context, filter *model.FileEntryRecordFilter, opts ...db.Option) ([]*model.FileEntryRecord, error)
	FindOneByID(ctx context.Context, id int64) (*model.FileEntryRecord, error)
	FindOne(ctx context.Context, filter *model.FileEntryRecordFilter, opts ...db.Option) (*model.FileEntryRecord, error)
	Delete(ctx context.Context, filter *model.FileEntryRecordFilter) (int64, error)
	DeleteOne(ctx context.Context, record *model.FileEntryRecord) error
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
	Create(ctx context.Context, record *model.AppMetadataRecord, opts ...db.Option) error
	Update(ctx context.Context, filter *model.AppMetadataRecordFilter, update map[string]any) (int64, error)
	UpdateOne(ctx context.Context, record *model.AppMetadataRecord, update map[string]any) error
	Count(ctx context.Context, filter *model.AppMetadataRecordFilter, opts ...db.Option) (int64, error)
	Find(ctx context.Context, filter *model.AppMetadataRecordFilter, opts ...db.Option) ([]*model.AppMetadataRecord, error)
	FindOne(ctx context.Context, filter *model.AppMetadataRecordFilter, opts ...db.Option) (*model.AppMetadataRecord, error)
	Delete(ctx context.Context, filter *model.AppMetadataRecordFilter) (int64, error)
	DeleteOne(ctx context.Context, record *model.AppMetadataRecord) error
	Value(key string) (string, bool, error)
	Set(key, value string) error
}
