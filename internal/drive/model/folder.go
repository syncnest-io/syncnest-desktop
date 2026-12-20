package model

import (
	"database/sql"
	"time"

	"github.com/syncnest-io/syncnest-desktop/pkg/db"
)

type Folder struct {
	KeyEnvelope        []byte         `gorm:"column:key_envelope"`
	Locked             bool           `gorm:"-"`
	ID                 int64          `gorm:"column:id;primaryKey;autoIncrement"`
	Name               string         `gorm:"column:name"`
	Path               string         `gorm:"column:path"`
	AddedAt            string         `gorm:"column:added_at"`
	IndexedAt          sql.NullString `gorm:"column:indexed_at"`
	RemoteFolderID     string         `gorm:"column:remote_folder_id"`
	RemoteRevision     uint64         `gorm:"column:remote_revision"`
	RemoteModifiedAt   string         `gorm:"column:remote_modified_at"`
	RemoteChangeCursor uint64         `gorm:"column:remote_change_cursor;not null;default:0"`
	Available          bool           `gorm:"-"`
}

func (Folder) TableName() string { return "folders" }

func (f Folder) IsMounted() bool { return f.Path != "" }

// IsAvailable reports whether the associated local path was present during the
// most recent folder health check. Detached folders are never available.
func (f Folder) IsAvailable() bool { return f.IsMounted() && f.Available }

type FolderFilter struct {
	ID             db.F[int64]
	Path           db.F[string]
	RemoteFolderID db.F[string] `gorm:"column:remote_folder_id"`
}

type RemoteFolder struct {
	KeyEnvelope []byte
	ID          string
	Name        string
	Revision    uint64
	ModifiedAt  time.Time
}
