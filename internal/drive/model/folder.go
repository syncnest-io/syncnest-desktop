package model

import (
	"database/sql"
	"time"

	"github.com/syncnest-io/syncnest-desktop/pkg/db"
)

type Folder struct {
	ID               int64          `gorm:"column:id;primaryKey;autoIncrement"`
	Name             string         `gorm:"column:name"`
	Path             string         `gorm:"column:path"`
	AddedAt          string         `gorm:"column:added_at"`
	IndexedAt        sql.NullString `gorm:"column:indexed_at"`
	RemoteFolderID   string         `gorm:"column:remote_folder_id"`
	RemoteRevision   uint64         `gorm:"column:remote_revision"`
	RemoteModifiedAt string         `gorm:"column:remote_modified_at"`
}

func (Folder) TableName() string { return "folders" }

func (f Folder) IsMounted() bool { return f.Path != "" }

type FolderFilter struct {
	ID             db.F[int64]
	Path           db.F[string]
	RemoteFolderID db.F[string] `gorm:"column:remote_folder_id"`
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
