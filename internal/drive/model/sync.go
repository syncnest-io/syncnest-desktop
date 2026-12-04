package model

type EntrySyncBaseline struct {
	RemoteEntryID    string
	RemoteRevision   uint64
	ContentHash      string
	SyncedSize       int64
	SyncedModifiedAt string
}
