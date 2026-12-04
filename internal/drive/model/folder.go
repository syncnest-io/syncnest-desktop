package model

import (
	"database/sql"
	"time"

	"github.com/syncnest-io/syncnest-desktop/pkg/db"
)

// Folder is a local folder registered with SyncNest.
type Folder struct {
	Name             string `json:"name"`
	Path             string `json:"path"`
	AddedAt          string `json:"addedAt"`
	RemoteFolderID   string `json:"remoteFolderId"`
	RemoteRevision   uint64 `json:"remoteRevision"`
	RemoteModifiedAt string `json:"remoteModifiedAt"`
	Mounted          bool   `json:"mounted"`
}

type RemoteFolder struct {
	ID         string
	Name       string
	Revision   uint64
	ModifiedAt time.Time
}

type FolderMountChange struct {
	ID   int64
	Path string
}

type FolderRecord struct {
	ID               int64          `gorm:"column:id;primaryKey;autoIncrement"`
	Name             string         `gorm:"column:name"`
	Path             sql.NullString `gorm:"column:path"`
	AddedAt          string         `gorm:"column:added_at"`
	IndexedAt        sql.NullString `gorm:"column:indexed_at"`
	RemoteFolderID   string         `gorm:"column:remote_folder_id"`
	RemoteRevision   uint64         `gorm:"column:remote_revision"`
	RemoteModifiedAt sql.NullString `gorm:"column:remote_modified_at"`
}

func (FolderRecord) TableName() string { return "folders" }

type FolderRecordFilter struct {
	ID             db.F[int64]
	Path           db.F[string]
	RemoteFolderID db.F[string] `gorm:"column:remote_folder_id"`
}
