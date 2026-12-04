package model

import "time"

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
