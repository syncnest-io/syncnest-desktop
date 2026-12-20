package wails

import (
	"github.com/samber/do/v2"
	"github.com/syncnest-io/syncnest-desktop/internal/drive"
)

// FolderService adapts the drive application contract for Wails.
type FolderService struct {
	service drive.Service
}

func NewFolderService(i do.Injector) (*FolderService, error) {
	service, err := do.Invoke[drive.Service](i)
	if err != nil {
		return nil, err
	}
	return &FolderService{service: service}, nil
}

func Init(i do.Injector) {
	do.Provide(i, NewAuthService)
	do.Provide(i, NewFolderService)
	do.Provide(i, NewUpdateService)
}

func (s *FolderService) OpenInFileManager(rootPath, path string) error {
	return s.service.OpenInFileManager(rootPath, path)
}

func (s *FolderService) ListFolders() ([]Folder, error) {
	folders, err := s.service.ListFolders()
	if err != nil {
		return nil, err
	}
	return foldersFromModel(folders), nil
}

func (s *FolderService) RefreshFolders() ([]Folder, error) {
	folders, err := s.service.RefreshFolders()
	if err != nil {
		return nil, err
	}
	return foldersFromModel(folders), nil
}

func (s *FolderService) RenameFolder(remoteFolderID, name string) (*Folder, error) {
	folder, err := s.service.RenameFolder(remoteFolderID, name)
	if err != nil || folder == nil {
		return nil, err
	}
	result := folderFromModel(*folder)
	return &result, nil
}

func (s *FolderService) RemoveFolder(path string) error {
	return s.service.RemoveFolder(path)
}

func (s *FolderService) DeleteFolder(remoteFolderID string, expectedRevision uint64) error {
	return s.service.DeleteFolder(remoteFolderID, expectedRevision)
}

func (s *FolderService) ListDirectory(rootPath, path string) (*DirectoryListing, error) {
	listing, err := s.service.ListDirectory(rootPath, path)
	if err != nil {
		return nil, err
	}
	return directoryListingFromModel(listing), nil
}

func (s *FolderService) GetFileDetails(rootPath, path string) (*FileDetails, error) {
	details, err := s.service.GetFileDetails(rootPath, path)
	if err != nil {
		return nil, err
	}
	return fileDetailsFromModel(details), nil
}

func (s *FolderService) GetImageThumbnail(rootPath, path string, maxWidth, maxHeight int) (string, error) {
	return s.service.GetImageThumbnail(rootPath, path, maxWidth, maxHeight)
}

func (s *FolderService) GetPreviewThumbnail(rootPath, path string, maxWidth, maxHeight int) (string, error) {
	return s.service.GetPreviewThumbnail(rootPath, path, maxWidth, maxHeight)
}

func (s *FolderService) SavePreviewThumbnail(rootPath, path, dataURL string, maxWidth, maxHeight int) error {
	return s.service.SavePreviewThumbnail(rootPath, path, dataURL, maxWidth, maxHeight)
}

func (s *FolderService) GetVideoPreviewURL(rootPath, path string) (string, error) {
	return s.service.GetVideoPreviewURL(rootPath, path)
}

func (s *FolderService) UploadThumbnail(rootPath, path, dataURL string, width, height int) error {
	return s.service.UploadThumbnail(rootPath, path, dataURL, width, height)
}

func (s *FolderService) UploadThumbnailIfMissing(rootPath, path, dataURL string, width, height int) error {
	return s.service.UploadThumbnailIfMissing(rootPath, path, dataURL, width, height)
}

func (s *FolderService) GetRemoteThumbnail(rootPath, path string) (string, error) {
	return s.service.GetRemoteThumbnail(rootPath, path)
}

func (s *FolderService) SetSyncHiddenFiles(enabled bool) {
	s.service.SetSyncHiddenFiles(enabled)
}

func (s *FolderService) SetTransferLimits(uploadBytesPerSecond, downloadBytesPerSecond int64) {
	s.service.SetTransferLimits(uploadBytesPerSecond, downloadBytesPerSecond)
}

// SetAutoSyncEnabled starts or stops backend-driven incremental synchronization.
func (s *FolderService) SetAutoSyncEnabled(enabled bool) {
	s.service.SetAutoSyncEnabled(enabled)
}

// GetSyncStatus returns the latest synchronization snapshot for the UI.
func (s *FolderService) GetSyncStatus() SyncStatus {
	return syncStatusFromModel(s.service.GetSyncStatus())
}

// SyncNow triggers one synchronization cycle immediately.
func (s *FolderService) SyncNow() (SyncStatus, error) {
	status, err := s.service.SyncNow()
	return syncStatusFromModel(status), err
}

func (s *FolderService) UploadEntry(rootPath, path string) (*UploadResult, error) {
	result, err := s.service.UploadEntry(rootPath, path)
	if err != nil {
		return nil, err
	}
	return uploadResultFromModel(result), nil
}

func (s *FolderService) UploadEntryWithTask(taskID, rootPath, path string) (*UploadResult, error) {
	result, err := s.service.UploadEntryWithTask(taskID, rootPath, path)
	if err != nil {
		return nil, err
	}
	return uploadResultFromModel(result), nil
}

func (s *FolderService) DownloadEntry(rootPath, path string) (*DownloadResult, error) {
	result, err := s.service.DownloadEntry(rootPath, path)
	if err != nil {
		return nil, err
	}
	return downloadResultFromModel(result), nil
}

func (s *FolderService) DownloadEntryWithTask(taskID, rootPath, path string) (*DownloadResult, error) {
	result, err := s.service.DownloadEntryWithTask(taskID, rootPath, path)
	if err != nil {
		return nil, err
	}
	return downloadResultFromModel(result), nil
}

func (s *FolderService) PauseTransfer(taskID string) error {
	return s.service.PauseTransfer(taskID)
}

func (s *FolderService) ListTransferRecords(direction, state string, limit, offset int) ([]TransferRecord, error) {
	records, err := s.service.ListTransferRecords(direction, state, limit, offset)
	if err != nil {
		return nil, err
	}
	return transferRecordsFromModel(records), nil
}

func (s *FolderService) ClearTransferRecords() (int64, error) {
	return s.service.ClearTransferRecords()
}

func (s *FolderService) DeleteTransferRecord(id int64) (int64, error) {
	return s.service.DeleteTransferRecord(id)
}

func (s *FolderService) DeleteEntry(rootPath, path string) error {
	return s.service.DeleteEntry(rootPath, path)
}

func (s *FolderService) RenameEntry(rootPath, path, name string) error {
	return s.service.RenameEntry(rootPath, path, name)
}

func (s *FolderService) MoveEntry(rootPath, sourcePath, destinationDirectoryPath string) (*MoveEntryResult, error) {
	result, err := s.service.MoveEntry(rootPath, sourcePath, destinationDirectoryPath)
	if err != nil {
		return nil, err
	}
	return moveEntryResultFromModel(result), nil
}

func (s *FolderService) MoveEntries(rootPath string, sourcePaths []string, destinationDirectoryPath string) (*MoveEntryResult, error) {
	result, err := s.service.MoveEntries(rootPath, sourcePaths, destinationDirectoryPath)
	if err != nil {
		return nil, err
	}
	return moveEntryResultFromModel(result), nil
}

func (s *FolderService) CopyEntries(rootPath string, sourcePaths []string, destinationDirectoryPath string, overwrite bool) (*MoveEntryResult, error) {
	result, err := s.service.CopyEntries(rootPath, sourcePaths, destinationDirectoryPath, overwrite)
	if err != nil {
		return nil, err
	}
	return moveEntryResultFromModel(result), nil
}

func (s *FolderService) ImportEntries(rootPath string, sourcePaths []string, destinationDirectoryPath string, overwrite bool) (*MoveEntryResult, error) {
	result, err := s.service.ImportEntries(rootPath, sourcePaths, destinationDirectoryPath, overwrite)
	if err != nil {
		return nil, err
	}
	return moveEntryResultFromModel(result), nil
}

func (s *FolderService) DropEntries(rootPath string, sourcePaths []string, destinationDirectoryPath string, overwrite bool) (*MoveEntryResult, error) {
	result, err := s.service.DropEntries(rootPath, sourcePaths, destinationDirectoryPath, overwrite)
	if err != nil {
		return nil, err
	}
	return moveEntryResultFromModel(result), nil
}

func (s *FolderService) ClipboardFiles() ([]string, error) {
	return s.service.ClipboardFiles()
}

func (s *FolderService) SetClipboardFiles(rootPath string, paths []string) error {
	return s.service.SetClipboardFiles(rootPath, paths)
}

func (s *FolderService) StartFileDrag(rootPath string, paths []string) error {
	return s.service.StartFileDrag(rootPath, paths)
}

func (s *FolderService) PrepareEncryption() (string, error) { return s.service.PrepareEncryption() }
func (s *FolderService) UnlockFolder(id, code string) error { return s.service.UnlockFolder(id, code) }

func (s *FolderService) BeginDevicePairing() (string, error) {
	return s.service.BeginDevicePairing()
}

func (s *FolderService) ApproveDevicePairing(pairingID string) error {
	return s.service.ApproveDevicePairing(pairingID)
}

func (s *FolderService) CompleteDevicePairing(pairingID string) error {
	return s.service.CompleteDevicePairing(pairingID)
}

func (s *FolderService) RotateDeviceKeys() error {
	return s.service.RotateDeviceKeys()
}
func (s *FolderService) AddEncryptedFolder(code string) (*Folder, error) {
	folder, err := s.service.AddEncryptedFolder(code)
	if err != nil || folder == nil {
		return nil, err
	}
	result := folderFromModel(*folder)
	return &result, nil
}

func (s *FolderService) AddFolder() (*Folder, error) {
	folder, err := s.service.AddFolder()
	if err != nil || folder == nil {
		return nil, err
	}
	result := folderFromModel(*folder)
	return &result, nil
}

func (s *FolderService) MountFolder(remoteFolderID string) (*Folder, error) {
	folder, err := s.service.MountFolder(remoteFolderID)
	if err != nil || folder == nil {
		return nil, err
	}
	result := folderFromModel(*folder)
	return &result, nil
}
