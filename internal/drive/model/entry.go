package model

import (
	"database/sql"
	"time"

	"github.com/syncnest-io/syncnest-desktop/pkg/db"
)

type DirectoryEntry struct {
	Name        string `json:"name"`
	Path        string `json:"path"`
	IsDirectory bool   `json:"isDirectory"`
	Local       bool   `json:"local"`
	Size        int64  `json:"size"`
	ModifiedAt  string `json:"modifiedAt"`
	SyncStatus  string `json:"syncStatus"`
}

type DirectoryListing struct {
	Path    string           `json:"path"`
	Local   bool             `json:"local"`
	Entries []DirectoryEntry `json:"entries"`
}

type FileDetails struct {
	Name        string `json:"name"`
	Path        string `json:"path"`
	EntryType   string `json:"entryType"`
	Size        int64  `json:"size"`
	ContentHash string `json:"contentHash"`
	SyncStatus  string `json:"syncStatus"`
	CreatedAt   string `json:"createdAt"`
	ModifiedAt  string `json:"modifiedAt"`
	IndexedAt   string `json:"indexedAt"`
	Permissions string `json:"permissions"`
}

type RemoteDirectoryEntry struct {
	ID          string
	Name        string
	Size        int64
	Revision    uint64
	ContentHash string
	IsDirectory bool
	ModifiedAt  time.Time
}

type IndexedEntryDetails struct {
	ContentHash string
	SyncStatus  string
	IndexedAt   string
}

type FileEntryRecord struct {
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

func (FileEntryRecord) TableName() string { return "file_entries" }

type FileEntryRecordFilter struct {
	ID             db.F[int64]
	FolderID       db.F[int64]  `gorm:"column:folder_id"`
	RelativePath   db.F[string] `gorm:"column:relative_path"`
	DeletedAt      db.F[string] `gorm:"column:deleted_at"`
	RemoteEntryID  db.F[string] `gorm:"column:remote_entry_id"`
	RemoteRevision db.F[uint64] `gorm:"column:remote_revision"`
}
