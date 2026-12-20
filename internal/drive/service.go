package drive

import "github.com/syncnest-io/syncnest-desktop/internal/drive/model"

const VideoPreviewPathPrefix = "/_syncnest/video-preview/"

// Service is the drive application contract used by the Wails adapter.
type Service interface {
	OpenInFileManager(rootPath, path string) error
	ListFolders() ([]model.Folder, error)
	RefreshFolders() ([]model.Folder, error)
	RenameFolder(remoteFolderID, name string) (*model.Folder, error)
	RemoveFolder(path string) error
	DeleteFolder(remoteFolderID string, expectedRevision uint64) error
	ListDirectory(rootPath, path string) (*model.DirectoryListing, error)
	GetFileDetails(rootPath, path string) (*model.FileDetails, error)
	GetImageThumbnail(rootPath, path string, maxWidth, maxHeight int) (string, error)
	GetPreviewThumbnail(rootPath, path string, maxWidth, maxHeight int) (string, error)
	SavePreviewThumbnail(rootPath, path, dataURL string, maxWidth, maxHeight int) error
	GetVideoPreviewURL(rootPath, path string) (string, error)
	ResolveVideoPreview(token string) (string, bool)
	UploadThumbnail(rootPath, path, dataURL string, width, height int) error
	UploadThumbnailIfMissing(rootPath, path, dataURL string, width, height int) error
	GetRemoteThumbnail(rootPath, path string) (string, error)
	SetSyncHiddenFiles(enabled bool)
	SetAutoSyncEnabled(enabled bool)
	GetSyncStatus() model.SyncStatus
	SyncNow() (model.SyncStatus, error)
	SetTransferLimits(uploadBytesPerSecond, downloadBytesPerSecond int64)
	UploadEntry(rootPath, path string) (*model.UploadResult, error)
	UploadEntryWithTask(taskID, rootPath, path string) (*model.UploadResult, error)
	DownloadEntry(rootPath, path string) (*model.DownloadResult, error)
	DownloadEntryWithTask(taskID, rootPath, path string) (*model.DownloadResult, error)
	PauseTransfer(taskID string) error
	ListTransferRecords(direction, state string, limit, offset int) ([]model.TransferRecord, error)
	ClearTransferRecords() (int64, error)
	DeleteTransferRecord(id int64) (int64, error)
	DeleteEntry(rootPath, path string) error
	RenameEntry(rootPath, path, name string) error
	MoveEntry(rootPath, sourcePath, destinationDirectoryPath string) (*model.MoveEntryResult, error)
	MoveEntries(rootPath string, sourcePaths []string, destinationDirectoryPath string) (*model.MoveEntryResult, error)
	CopyEntries(rootPath string, sourcePaths []string, destinationDirectoryPath string, overwrite bool) (*model.MoveEntryResult, error)
	ImportEntries(rootPath string, sourcePaths []string, destinationDirectoryPath string, overwrite bool) (*model.MoveEntryResult, error)
	DropEntries(rootPath string, sourcePaths []string, destinationDirectoryPath string, overwrite bool) (*model.MoveEntryResult, error)
	ClipboardFiles() ([]string, error)
	SetClipboardFiles(rootPath string, paths []string) error
	StartFileDrag(rootPath string, paths []string) error
	AddFolder() (*model.Folder, error)
	AddEncryptedFolder(code string) (*model.Folder, error)
	PrepareEncryption() (string, error)
	UnlockFolder(id, code string) error
	BeginDevicePairing() (string, error)
	ApproveDevicePairing(pairingID string) error
	CompleteDevicePairing(pairingID string) error
	RotateDeviceKeys() error
	MountFolder(remoteFolderID string) (*model.Folder, error)
}
