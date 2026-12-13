package transport

import (
	"testing"

	"github.com/syncnest-io/syncnest-desktop/internal/auth"
	"github.com/syncnest-io/syncnest-desktop/internal/drive/model"
	"github.com/syncnest-io/syncnest-desktop/internal/update"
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

func TestAuthSessionFromModel(t *testing.T) {
	session := authSessionFromModel(&auth.AuthSession{
		User: auth.AuthUser{
			ID:          "user-1",
			Username:    "alice",
			DisplayName: "Alice",
			Role:        "user",
		},
		ServerURL:            "https://sync.example.com",
		ManagedByEnvironment: true,
	})

	if session == nil || session.User.ID != "user-1" || session.ServerURL != "https://sync.example.com" || !session.ManagedByEnvironment {
		t.Fatalf("unexpected auth session transport model: %#v", session)
	}
}

func TestDirectoryListingFromModel(t *testing.T) {
	listing := directoryListingFromModel(&model.DirectoryListing{
		Path:  "docs",
		Local: true,
		Entries: []model.DirectoryEntry{{
			Name:        "report.pdf",
			Path:        "docs/report.pdf",
			IsDirectory: false,
			Local:       true,
			Size:        42,
			ModifiedAt:  "2026-12-05T12:00:00Z",
			SyncStatus:  "synced",
		}},
	})

	if listing == nil || len(listing.Entries) != 1 || listing.Entries[0].Name != "report.pdf" || listing.Entries[0].Size != 42 {
		t.Fatalf("unexpected directory listing transport model: %#v", listing)
	}
}

func TestUpdateStatusFromModel(t *testing.T) {
	status := updateStatusFromModel(update.UpdateStatus{
		CurrentVersion:  "0.1.0",
		LatestVersion:   "0.2.0",
		State:           "available",
		Automatic:       true,
		UpdateAvailable: true,
	})

	if status.CurrentVersion != "0.1.0" || status.LatestVersion != "0.2.0" || !status.UpdateAvailable {
		t.Fatalf("unexpected update status transport model: %#v", status)
	}
}

func TestTransferRecordsFromModel(t *testing.T) {
	records := transferRecordsFromModel([]model.TransferRecord{{
		ID:           7,
		Direction:    "download",
		RootPath:     "/tmp/docs",
		Path:         "/tmp/docs/report.pdf",
		RelativePath: "report.pdf",
		Name:         "report.pdf",
		Size:         128,
		Transferred:  128,
		FileCount:    1,
		State:        "success",
		StartedAt:    "2026-12-13T08:00:00Z",
		FinishedAt:   "2026-12-13T08:00:01Z",
	}})

	if len(records) != 1 || records[0].ID != 7 || records[0].Direction != "download" || records[0].Size != 128 || records[0].FileCount != 1 || records[0].State != "success" {
		t.Fatalf("unexpected transfer record transport model: %#v", records)
	}
}
