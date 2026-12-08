package service

import (
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testPNGDataURL = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="

func TestDecodeThumbnailDataURL(t *testing.T) {
	mediaType, content, err := decodeThumbnailDataURL(testPNGDataURL)
	if err != nil {
		t.Fatalf("decode thumbnail: %v", err)
	}
	if mediaType != "image/png" || len(content) == 0 {
		t.Fatalf("decoded thumbnail = %q, %d bytes", mediaType, len(content))
	}

	for _, invalid := range []string{
		"", "data:image/gif;base64,R0lGODlh", "data:image/png,not-base64", "data:image/png;base64,%%%",
	} {
		if _, _, err := decodeThumbnailDataURL(invalid); err == nil {
			t.Fatalf("decodeThumbnailDataURL(%q) succeeded", invalid)
		}
	}
}

func TestUploadThumbnailUsesSyncedEntryBaseline(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	imagePath := filepath.Join(rootPath, "cover.png")
	if err := os.Mkdir(rootPath, 0o755); err != nil {
		t.Fatal(err)
	}
	content, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(testPNGDataURL, "data:image/png;base64,"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(imagePath, content, 0o600); err != nil {
		t.Fatal(err)
	}

	service := newTestFolderService(t, tempDir)
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	if _, err := testStoreDB(t, service).Exec(`UPDATE folders SET remote_folder_id = 'remote-root' WHERE path = ?`, rootPath); err != nil {
		t.Fatal(err)
	}
	_, folderID, err := service.folders.FindFolder(rootPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.entries.SaveEntrySyncBaseline(folderID, "cover.png", "remote-entry", 4, "hash", int64(len(content)), "2026-12-06T12:00:00Z"); err != nil {
		t.Fatal(err)
	}
	remote := &recordingFolderRegistrar{}
	service.remote = remote

	if err := service.UploadThumbnail(rootPath, imagePath, testPNGDataURL, 1, 1); err != nil {
		t.Fatalf("upload thumbnail: %v", err)
	}
	if len(remote.putVariants) != 1 || remote.putVariantEntryIDs[0] != "remote-entry" || remote.putVariantRevisions[0] != 4 {
		t.Fatalf("variant upload = ids %#v revisions %#v variants %#v", remote.putVariantEntryIDs, remote.putVariantRevisions, remote.putVariants)
	}
	variant := remote.putVariants[0]
	if variant.Name != gridBlobVariantName || variant.MediaType != "image/png" || variant.Width != 1 || variant.Height != 1 {
		t.Fatalf("variant = %#v", variant)
	}
}

func TestUploadThumbnailIfMissingSkipsExistingVariant(t *testing.T) {
	service, rootPath, imagePath := newThumbnailUploadTestService(t)
	remote := &recordingFolderRegistrar{getVariant: blobVariant{
		Name: gridBlobVariantName, Content: []byte("existing"), MediaType: "image/png", Width: 1, Height: 1,
	}}
	service.remote = remote

	if err := service.UploadThumbnailIfMissing(rootPath, imagePath, testPNGDataURL, 1, 1); err != nil {
		t.Fatalf("upload thumbnail if missing: %v", err)
	}
	if len(remote.putVariants) != 0 {
		t.Fatalf("uploaded variants = %#v", remote.putVariants)
	}
}

func TestUploadThumbnailIfMissingUploadsAbsentVariant(t *testing.T) {
	service, rootPath, imagePath := newThumbnailUploadTestService(t)
	remote := &recordingFolderRegistrar{getVariantErr: errRemoteBlobVariantNotFound}
	service.remote = remote

	if err := service.UploadThumbnailIfMissing(rootPath, imagePath, testPNGDataURL, 1, 1); err != nil {
		t.Fatalf("upload thumbnail if missing: %v", err)
	}
	if len(remote.putVariants) != 1 {
		t.Fatalf("uploaded variants = %#v", remote.putVariants)
	}
}

func TestUploadThumbnailIfMissingPreservesRemoteErrors(t *testing.T) {
	service, rootPath, imagePath := newThumbnailUploadTestService(t)
	remoteError := errors.New("remote unavailable")
	remote := &recordingFolderRegistrar{getVariantErr: remoteError}
	service.remote = remote

	err := service.UploadThumbnailIfMissing(rootPath, imagePath, testPNGDataURL, 1, 1)
	if !errors.Is(err, remoteError) {
		t.Fatalf("upload thumbnail if missing error = %v", err)
	}
	if len(remote.putVariants) != 0 {
		t.Fatalf("uploaded variants = %#v", remote.putVariants)
	}
}

func newThumbnailUploadTestService(t *testing.T) (*FolderService, string, string) {
	t.Helper()
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	imagePath := filepath.Join(rootPath, "cover.png")
	if err := os.Mkdir(rootPath, 0o755); err != nil {
		t.Fatal(err)
	}
	content, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(testPNGDataURL, "data:image/png;base64,"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(imagePath, content, 0o600); err != nil {
		t.Fatal(err)
	}
	service := newTestFolderService(t, tempDir)
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	if _, err := testStoreDB(t, service).Exec(`UPDATE folders SET remote_folder_id = 'remote-root' WHERE path = ?`, rootPath); err != nil {
		t.Fatal(err)
	}
	_, folderID, err := service.folders.FindFolder(rootPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.entries.SaveEntrySyncBaseline(folderID, "cover.png", "remote-entry", 4, "hash", int64(len(content)), "2026-12-06T12:00:00Z"); err != nil {
		t.Fatal(err)
	}
	return service, rootPath, imagePath
}

func TestGetRemoteThumbnailFetchesOnlyBlobVariant(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	remotePath := filepath.Join(rootPath, "remote.mp4")
	if err := os.Mkdir(rootPath, 0o755); err != nil {
		t.Fatal(err)
	}
	service := newTestFolderService(t, tempDir)
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	if _, err := testStoreDB(t, service).Exec(`UPDATE folders SET remote_folder_id = 'remote-root' WHERE path = ?`, rootPath); err != nil {
		t.Fatal(err)
	}
	content, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(testPNGDataURL, "data:image/png;base64,"))
	if err != nil {
		t.Fatal(err)
	}
	remote := &recordingFolderRegistrar{getVariant: blobVariant{
		Name: gridBlobVariantName, Content: content, MediaType: "image/png", Width: 1, Height: 1,
	}}
	service.remote = remote

	dataURL, err := service.GetRemoteThumbnail(rootPath, remotePath)
	if err != nil {
		t.Fatalf("get remote thumbnail: %v", err)
	}
	if dataURL != testPNGDataURL {
		t.Fatalf("data URL = %q", dataURL)
	}
	if remote.getVariantFolderID != "remote-root" || remote.getVariantPath != "remote.mp4" || remote.getVariantName != gridBlobVariantName {
		t.Fatalf("get variant request = %q, %q, %q", remote.getVariantFolderID, remote.getVariantPath, remote.getVariantName)
	}
	if len(remote.downloads) != 0 {
		t.Fatalf("original file downloads = %#v", remote.downloads)
	}
}
