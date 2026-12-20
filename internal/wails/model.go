package wails

import (
	"time"

	"github.com/syncnest-io/syncnest-desktop/internal/auth"
	"github.com/syncnest-io/syncnest-desktop/internal/drive/model"
	"github.com/syncnest-io/syncnest-desktop/internal/update"
)

// AuthUser is the signed-in SyncNest user displayed by the desktop app.
type AuthUser struct {
	ID          string `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
	Role        string `json:"role"`
}

// AuthSession describes the active server session without exposing its tokens.
type AuthSession struct {
	User                 AuthUser `json:"user"`
	ServerURL            string   `json:"serverUrl"`
	ManagedByEnvironment bool     `json:"managedByEnvironment"`
}

// DeviceSession is the Wails representation of a signed-in device session.
type DeviceSession struct {
	ID         string `json:"id"`
	DeviceName string `json:"deviceName"`
	Platform   string `json:"platform"`
	AppVersion string `json:"appVersion"`
	CreatedAt  string `json:"createdAt"`
	LastSeenAt string `json:"lastSeenAt"`
	ExpiresAt  string `json:"expiresAt"`
	Current    bool   `json:"current"`
}

// ServerStatus reports whether the configured SyncNest desktop RPC service is reachable.
type ServerStatus struct {
	State         string `json:"state"`
	ServerVersion string `json:"serverVersion"`
	LatencyMS     int64  `json:"latencyMs"`
	CheckedAt     string `json:"checkedAt"`
	Message       string `json:"message"`
}

type UpdateStatus struct {
	CurrentVersion  string `json:"currentVersion"`
	LatestVersion   string `json:"latestVersion"`
	State           string `json:"state"`
	Automatic       bool   `json:"automatic"`
	UpdateAvailable bool   `json:"updateAvailable"`
}

// Folder is the Wails representation of a drive folder.
type Folder struct {
	Encrypted        bool   `json:"encrypted"`
	Locked           bool   `json:"locked"`
	Name             string `json:"name"`
	Path             string `json:"path"`
	AddedAt          string `json:"addedAt"`
	RemoteFolderID   string `json:"remoteFolderId"`
	RemoteRevision   uint64 `json:"remoteRevision"`
	RemoteModifiedAt string `json:"remoteModifiedAt"`
	Mounted          bool   `json:"mounted"`
	Available        bool   `json:"available"`
}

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

type MoveEntryResult struct {
	Moved         bool     `json:"moved"`
	Conflict      bool     `json:"conflict"`
	Overwritable  bool     `json:"overwritable"`
	ExistingName  string   `json:"existingName"`
	ExistingNames []string `json:"existingNames"`
}

type UploadResult struct {
	Files    int   `json:"files"`
	Folders  int   `json:"folders"`
	Existing int   `json:"existing"`
	Bytes    int64 `json:"bytes"`
}

type DownloadResult struct {
	Files   int   `json:"files"`
	Folders int   `json:"folders"`
	Bytes   int64 `json:"bytes"`
}

// SyncStatus is the Wails representation of the background sync state.
type SyncStatus struct {
	State     string `json:"state"`
	Message   string `json:"message"`
	Error     string `json:"error"`
	Changed   int    `json:"changed"`
	Conflicts int    `json:"conflicts"`
	Processed int    `json:"processed"`
	Total     int    `json:"total"`
}

func syncStatusFromModel(status model.SyncStatus) SyncStatus {
	return SyncStatus{
		State:     status.State,
		Message:   status.Message,
		Error:     status.Error,
		Changed:   status.Changed,
		Conflicts: status.Conflicts,
		Processed: status.Processed,
		Total:     status.Total,
	}
}

// TransferRecord is the Wails representation of a persisted upload or download outcome.
type TransferRecord struct {
	ID            int64  `json:"id"`
	Direction     string `json:"direction"`
	RootPath      string `json:"rootPath"`
	Path          string `json:"path"`
	RelativePath  string `json:"relativePath"`
	Name          string `json:"name"`
	IsDirectory   bool   `json:"isDirectory"`
	Size          int64  `json:"size"`
	Transferred   int64  `json:"transferred"`
	FileCount     int    `json:"fileCount"`
	FolderCount   int    `json:"folderCount"`
	ExistingCount int    `json:"existingCount"`
	State         string `json:"state"`
	Detail        string `json:"detail"`
	StartedAt     string `json:"startedAt"`
	FinishedAt    string `json:"finishedAt"`
}

func authSessionFromModel(session *auth.AuthSession) *AuthSession {
	if session == nil {
		return nil
	}
	return &AuthSession{
		User:                 authUserFromModel(session.User),
		ServerURL:            session.ServerURL,
		ManagedByEnvironment: session.ManagedByEnvironment,
	}
}

func authUserFromModel(user auth.AuthUser) AuthUser {
	return AuthUser{
		ID:          user.ID,
		Username:    user.Username,
		DisplayName: user.DisplayName,
		Role:        user.Role,
	}
}

func serverStatusFromModel(status auth.ServerStatus) ServerStatus {
	return ServerStatus{
		State:         status.State,
		ServerVersion: status.ServerVersion,
		LatencyMS:     status.LatencyMS,
		CheckedAt:     status.CheckedAt,
		Message:       status.Message,
	}
}

func updateStatusFromModel(status update.UpdateStatus) UpdateStatus {
	return UpdateStatus{
		CurrentVersion:  status.CurrentVersion,
		LatestVersion:   status.LatestVersion,
		State:           status.State,
		Automatic:       status.Automatic,
		UpdateAvailable: status.UpdateAvailable,
	}
}

func foldersFromModel(folders []model.Folder) []Folder {
	result := make([]Folder, len(folders))
	for index, folder := range folders {
		result[index] = folderFromModel(folder)
	}
	return result
}

func folderFromModel(folder model.Folder) Folder {
	return Folder{
		Name:           folder.Name,
		Path:           folder.Path,
		AddedAt:        folder.AddedAt,
		RemoteFolderID: folder.RemoteFolderID,
		Encrypted:      len(folder.KeyEnvelope) > 0, Locked: folder.Locked,
		RemoteRevision:   folder.RemoteRevision,
		RemoteModifiedAt: folder.RemoteModifiedAt,
		Mounted:          folder.IsMounted(),
		Available:        folder.IsAvailable(),
	}
}

func directoryListingFromModel(listing *model.DirectoryListing) *DirectoryListing {
	if listing == nil {
		return nil
	}
	entries := make([]DirectoryEntry, len(listing.Entries))
	for index, entry := range listing.Entries {
		entries[index] = DirectoryEntry{
			Name:        entry.Name,
			Path:        entry.Path,
			IsDirectory: entry.IsDirectory,
			Local:       entry.Local,
			Size:        entry.Size,
			ModifiedAt:  entry.ModifiedAt,
			SyncStatus:  entry.SyncStatus,
		}
	}
	return &DirectoryListing{Path: listing.Path, Local: listing.Local, Entries: entries}
}

func fileDetailsFromModel(details *model.FileDetails) *FileDetails {
	if details == nil {
		return nil
	}
	return &FileDetails{
		Name:        details.Name,
		Path:        details.Path,
		EntryType:   details.EntryType,
		Size:        details.Size,
		ContentHash: details.ContentHash,
		SyncStatus:  details.SyncStatus,
		CreatedAt:   details.CreatedAt,
		ModifiedAt:  details.ModifiedAt,
		IndexedAt:   details.IndexedAt,
		Permissions: details.Permissions,
	}
}

func moveEntryResultFromModel(result *model.MoveEntryResult) *MoveEntryResult {
	if result == nil {
		return nil
	}
	return &MoveEntryResult{
		Moved:         result.Moved,
		Conflict:      result.Conflict,
		Overwritable:  result.Overwritable,
		ExistingName:  result.ExistingName,
		ExistingNames: result.ExistingNames,
	}
}

func uploadResultFromModel(result *model.UploadResult) *UploadResult {
	if result == nil {
		return nil
	}
	return &UploadResult{
		Files:    result.Files,
		Folders:  result.Folders,
		Existing: result.Existing,
		Bytes:    result.Bytes,
	}
}

func downloadResultFromModel(result *model.DownloadResult) *DownloadResult {
	if result == nil {
		return nil
	}
	return &DownloadResult{Files: result.Files, Folders: result.Folders, Bytes: result.Bytes}
}

func transferRecordsFromModel(records []model.TransferRecord) []TransferRecord {
	result := make([]TransferRecord, len(records))
	for index, record := range records {
		result[index] = TransferRecord{
			ID:            record.ID,
			Direction:     record.Direction,
			RootPath:      record.RootPath,
			Path:          record.Path,
			RelativePath:  record.RelativePath,
			Name:          record.Name,
			IsDirectory:   record.IsDirectory,
			Size:          record.Size,
			Transferred:   record.Transferred,
			FileCount:     record.FileCount,
			FolderCount:   record.FolderCount,
			ExistingCount: record.ExistingCount,
			State:         record.State,
			Detail:        record.Detail,
			StartedAt:     record.StartedAt,
			FinishedAt:    record.FinishedAt,
		}
	}
	return result
}

func deviceSessionsFromModel(sessions []auth.DeviceSession) []DeviceSession {
	result := make([]DeviceSession, 0, len(sessions))
	for _, session := range sessions {
		result = append(result, DeviceSession{
			ID:         session.ID,
			DeviceName: session.DeviceName,
			Platform:   session.Platform,
			AppVersion: session.AppVersion,
			CreatedAt:  formatSessionTime(session.CreatedAt),
			LastSeenAt: formatSessionTime(session.LastSeenAt),
			ExpiresAt:  formatSessionTime(session.ExpiresAt),
			Current:    session.Current,
		})
	}
	return result
}

func formatSessionTime(value time.Time) string {
	if value.IsZero() {
		return ""
	}
	return value.UTC().Format(time.RFC3339)
}
