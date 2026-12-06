package model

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
