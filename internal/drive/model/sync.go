package model

type EntrySyncBaseline struct {
	RemoteEntryID    string
	RemoteRevision   uint64
	ContentHash      string
	SyncedSize       int64
	SyncedModifiedAt string
}

// SyncStatus reports the background synchronization state that the desktop
// backend publishes to the UI. The frontend only renders this snapshot; it
// never drives directory scans itself.
type SyncStatus struct {
	State     string `json:"state"`
	Message   string `json:"message"`
	Error     string `json:"error"`
	Changed   int    `json:"changed"`
	Conflicts int    `json:"conflicts"`
	Processed int    `json:"processed"`
	Total     int    `json:"total"`
}
