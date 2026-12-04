package transport

import (
	"github.com/samber/do/v2"
	"github.com/syncnest-io/syncnest-desktop/internal/drive"
	"github.com/syncnest-io/syncnest-desktop/internal/drive/model"
)

// Folder is the Wails representation of a drive folder.
type Folder struct {
	Name             string `json:"name"`
	Path             string `json:"path"`
	AddedAt          string `json:"addedAt"`
	RemoteFolderID   string `json:"remoteFolderId"`
	RemoteRevision   uint64 `json:"remoteRevision"`
	RemoteModifiedAt string `json:"remoteModifiedAt"`
	Mounted          bool   `json:"mounted"`
}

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
	do.Provide(i, NewFolderService)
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

func (s *FolderService) ListDirectory(rootPath, path string) (*model.DirectoryListing, error) {
	return s.service.ListDirectory(rootPath, path)
}

func (s *FolderService) GetFileDetails(rootPath, path string) (*model.FileDetails, error) {
	return s.service.GetFileDetails(rootPath, path)
}

func (s *FolderService) UploadEntry(rootPath, path string) (*model.UploadResult, error) {
	return s.service.UploadEntry(rootPath, path)
}

func (s *FolderService) DownloadEntry(rootPath, path string) (*model.DownloadResult, error) {
	return s.service.DownloadEntry(rootPath, path)
}

func (s *FolderService) DeleteEntry(rootPath, path string) error {
	return s.service.DeleteEntry(rootPath, path)
}

func (s *FolderService) RenameEntry(rootPath, path, name string) error {
	return s.service.RenameEntry(rootPath, path, name)
}

func (s *FolderService) MoveEntry(rootPath, sourcePath, destinationDirectoryPath string) (*model.MoveEntryResult, error) {
	return s.service.MoveEntry(rootPath, sourcePath, destinationDirectoryPath)
}

func (s *FolderService) MoveEntries(rootPath string, sourcePaths []string, destinationDirectoryPath string) (*model.MoveEntryResult, error) {
	return s.service.MoveEntries(rootPath, sourcePaths, destinationDirectoryPath)
}

func (s *FolderService) CopyEntries(rootPath string, sourcePaths []string, destinationDirectoryPath string) (*model.MoveEntryResult, error) {
	return s.service.CopyEntries(rootPath, sourcePaths, destinationDirectoryPath)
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

func foldersFromModel(folders []model.Folder) []Folder {
	result := make([]Folder, len(folders))
	for index, folder := range folders {
		result[index] = folderFromModel(folder)
	}
	return result
}

func folderFromModel(folder model.Folder) Folder {
	return Folder{
		Name:             folder.Name,
		Path:             folder.Path,
		AddedAt:          folder.AddedAt,
		RemoteFolderID:   folder.RemoteFolderID,
		RemoteRevision:   folder.RemoteRevision,
		RemoteModifiedAt: folder.RemoteModifiedAt,
		Mounted:          folder.IsMounted(),
	}
}
