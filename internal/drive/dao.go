package drive

import (
	"context"
	"io"
	"time"

	"github.com/syncnest-io/syncnest-desktop/internal/drive/model"
)

type StoreConfig struct {
	DatabasePath     string
	LegacyConfigPath string
}

type Credentials interface {
	ServerURL() string
	AccessToken(ctx context.Context) (string, error)
	ForceRefresh(ctx context.Context) (string, error)
}

type RemoteDAO interface {
	AddFolder(ctx context.Context, name string, modifiedAt time.Time) (model.RemoteFolder, error)
	ListFolders(ctx context.Context) ([]model.RemoteFolder, error)
	RenameFolder(ctx context.Context, folderID, name string, expectedRevision uint64) (model.RemoteFolder, error)
	DeleteFolder(ctx context.Context, folderID string, expectedRevision uint64) error
	ListDirectory(ctx context.Context, folderID, relativePath string) ([]model.RemoteDirectoryEntry, error)
	UploadEntry(ctx context.Context, folderID, relativeParentPath, path string, baselines map[string]model.EntrySyncBaseline) (*model.UploadResult, error)
	DownloadFile(ctx context.Context, folderID, relativePath string, destination io.Writer) (model.RemoteDirectoryEntry, error)
}
