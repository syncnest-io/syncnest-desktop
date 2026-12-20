package model

import (
	"database/sql"
	"time"

	"github.com/syncnest-io/syncnest-desktop/pkg/db"
)

type DirectoryEntry struct {
	Name        string
	Path        string
	IsDirectory bool
	Local       bool
	Size        int64
	ModifiedAt  string
	SyncStatus  string
}

type DirectoryListing struct {
	Path    string
	Local   bool
	Entries []DirectoryEntry
}

type FileDetails struct {
	Name        string
	Path        string
	EntryType   string
	Size        int64
	ContentHash string
	SyncStatus  string
	CreatedAt   string
	ModifiedAt  string
	IndexedAt   string
	Permissions string
}

type RemoteDirectoryEntry struct {
	WireHash    string
	ID          string
	Name        string
	Size        int64
	Revision    uint64
	ContentHash string
	IsDirectory bool
	ModifiedAt  time.Time
}

type BlobVariant struct {
	FolderID  string
	Name      string
	Content   []byte
	MediaType string
	Width     uint32
	Height    uint32
}

type RemoteEntryChange struct {
	Sequence             uint64
	EntryID              string
	RelativePath         string
	PreviousRelativePath string
	Kind                 string
	EntryKind            string
	Revision             uint64
	ChangedAt            time.Time
}

type RemoteEntryChangesPage struct {
	Changes      []RemoteEntryChange
	NextSequence uint64
	HasMore      bool
}

type FileEntry struct {
	ID                int64          `gorm:"column:id;primaryKey;autoIncrement"`
	FolderID          int64          `gorm:"column:folder_id"`
	RelativePath      string         `gorm:"column:relative_path"`
	ParentPath        string         `gorm:"column:parent_path"`
	Name              string         `gorm:"column:name"`
	EntryType         string         `gorm:"column:entry_type"`
	Size              int64          `gorm:"column:size"`
	ModifiedAt        string         `gorm:"column:modified_at"`
	ContentHash       sql.NullString `gorm:"column:content_hash"`
	LastSeenAt        string         `gorm:"column:last_seen_at"`
	DeletedAt         sql.NullString `gorm:"column:deleted_at"`
	SyncStatus        string         `gorm:"column:sync_status"`
	RemoteEntryID     string         `gorm:"column:remote_entry_id"`
	RemoteRevision    uint64         `gorm:"column:remote_revision"`
	SyncedContentHash string         `gorm:"column:synced_content_hash"`
	SyncedSize        sql.NullInt64  `gorm:"column:synced_size"`
	SyncedModifiedAt  sql.NullString `gorm:"column:synced_modified_at"`
}

func (FileEntry) TableName() string { return "file_entries" }

type FileEntryFilter struct {
	ID             db.F[int64]
	FolderID       db.F[int64]  `gorm:"column:folder_id"`
	RelativePath   db.F[string] `gorm:"column:relative_path"`
	DeletedAt      db.F[string] `gorm:"column:deleted_at"`
	RemoteEntryID  db.F[string] `gorm:"column:remote_entry_id"`
	RemoteRevision db.F[uint64] `gorm:"column:remote_revision"`
}
