package transport

import (
	"testing"

	"github.com/syncnest-io/syncnest-desktop/internal/drive/model"
)

func TestFolderFromModelOmitsPersistenceFields(t *testing.T) {
	folder := folderFromModel(model.Folder{
		ID:               42,
		Name:             "Documents",
		Path:             "/tmp/documents",
		AddedAt:          "2026-12-04T12:00:00Z",
		RemoteFolderID:   "remote-documents",
		RemoteRevision:   3,
		RemoteModifiedAt: "2026-12-04T12:30:00Z",
	})

	if folder.Name != "Documents" || folder.Path != "/tmp/documents" || !folder.Mounted {
		t.Fatalf("unexpected folder transport model: %#v", folder)
	}
}
