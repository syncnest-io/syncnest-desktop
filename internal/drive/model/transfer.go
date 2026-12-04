package model

type MoveEntryResult struct {
	Moved         bool     `json:"moved"`
	Conflict      bool     `json:"conflict"`
	ExistingName  string   `json:"existingName"`
	ExistingNames []string `json:"existingNames"`
}

type UploadResult struct {
	Files    int                 `json:"files"`
	Folders  int                 `json:"folders"`
	Existing int                 `json:"existing"`
	Bytes    int64               `json:"bytes"`
	Synced   []SyncedUploadEntry `json:"-"`
}

type DownloadResult struct {
	Files   int   `json:"files"`
	Folders int   `json:"folders"`
	Bytes   int64 `json:"bytes"`
}

type SyncedUploadEntry struct {
	RelativePath string
	Remote       RemoteDirectoryEntry
}
