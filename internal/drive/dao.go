package drive

import (
	"context"

	"github.com/syncnest-io/syncnest-desktop/internal/drive/model"
	"github.com/syncnest-io/syncnest-desktop/pkg/db"
	"gorm.io/gorm"
)

// FolderDAO exposes persistence primitives for the folders table.
type FolderDAO interface {
	Create(ctx context.Context, folder *model.Folder, opts ...db.Option) error
	Update(ctx context.Context, filter *model.FolderFilter, values map[string]any) (int64, error)
	Find(ctx context.Context, filter *model.FolderFilter, opts ...db.Option) ([]*model.Folder, error)
	FindOne(ctx context.Context, filter *model.FolderFilter, opts ...db.Option) (*model.Folder, error)
	Delete(ctx context.Context, filter *model.FolderFilter) (int64, error)
	Transaction(ctx context.Context, fn func(tx *gorm.DB) error) error
	Close() error
}

// FileEntryDAO exposes persistence primitives for the file_entries table.
type FileEntryDAO interface {
	Create(ctx context.Context, entry *model.FileEntry, opts ...db.Option) error
	Update(ctx context.Context, filter *model.FileEntryFilter, values map[string]any) (int64, error)
	Find(ctx context.Context, filter *model.FileEntryFilter, opts ...db.Option) ([]*model.FileEntry, error)
	FindOne(ctx context.Context, filter *model.FileEntryFilter, opts ...db.Option) (*model.FileEntry, error)
	Delete(ctx context.Context, filter *model.FileEntryFilter) (int64, error)
	Transaction(ctx context.Context, fn func(tx *gorm.DB) error) error
}

// AppMetadataDAO exposes persistence primitives for the app_metadata table.
type AppMetadataDAO interface {
	Save(ctx context.Context, metadata *model.AppMetadata, opts ...db.Option) error
	FindOne(ctx context.Context, filter *model.AppMetadataFilter, opts ...db.Option) (*model.AppMetadata, error)
}

// TransferRecordDAO exposes persistence primitives for the transfer_records table.
type TransferRecordDAO interface {
	Create(ctx context.Context, record *model.TransferRecord, opts ...db.Option) error
	Find(ctx context.Context, filter *model.TransferRecordFilter, opts ...db.Option) ([]*model.TransferRecord, error)
	Delete(ctx context.Context, filter *model.TransferRecordFilter) (int64, error)
}
