package model

import "time"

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
