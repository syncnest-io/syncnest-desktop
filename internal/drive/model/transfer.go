package model

import "github.com/syncnest-io/syncnest-desktop/pkg/db"

type MoveEntryResult struct {
	Moved         bool
	Conflict      bool
	Overwritable  bool
	ExistingName  string
	ExistingNames []string
}

type UploadResult struct {
	Files    int
	Folders  int
	Existing int
	Bytes    int64
	Synced   []SyncedUploadEntry
}

type DownloadResult struct {
	Files   int
	Folders int
	Bytes   int64
}

type SyncedUploadEntry struct {
	RelativePath string
	Remote       RemoteDirectoryEntry
}

type TransferRecord struct {
	ID            int64  `gorm:"column:id;primaryKey;autoIncrement"`
	Direction     string `gorm:"column:direction"`
	RootPath      string `gorm:"column:root_path"`
	Path          string `gorm:"column:path"`
	RelativePath  string `gorm:"column:relative_path"`
	Name          string `gorm:"column:name"`
	IsDirectory   bool   `gorm:"column:is_directory"`
	Size          int64  `gorm:"column:size"`
	Transferred   int64  `gorm:"column:transferred"`
	FileCount     int    `gorm:"column:file_count"`
	FolderCount   int    `gorm:"column:folder_count"`
	ExistingCount int    `gorm:"column:existing_count"`
	State         string `gorm:"column:state"`
	Detail        string `gorm:"column:detail"`
	StartedAt     string `gorm:"column:started_at"`
	FinishedAt    string `gorm:"column:finished_at"`
}

func (TransferRecord) TableName() string { return "transfer_records" }

type TransferRecordFilter struct {
	ID        db.F[int64]
	Direction db.F[string]
	State     db.F[string]
}
