package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	pathpkg "path"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectinprocess"
	desktopv1 "github.com/syncnest-io/syncnest-desktop/pkg/proto/syncnest/desktop/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type testDesktopService struct {
	desktopv1.UnimplementedDesktopServiceHandler
	t                *testing.T
	wantToken        string
	wantName         string
	wantModified     time.Time
	wantDeleteID     string
	wantDeleteRev    uint64
	wantEntryID      string
	wantListFolderID string
	wantListPath     string
	wantChangeCursor uint64
	changeResponse   *desktopv1.ListEntryChangesResponse
	wantVariantEntry string
	wantVariantRev   uint64
	wantVariantName  string
	wantVariantPath  string
	wantVariant      blobVariant
	responseErr      error
}

type retryDesktopService struct {
	desktopv1.UnimplementedDesktopServiceHandler
	tokens []string
}

type testDirectoryService struct {
	desktopv1.UnimplementedDirectoryServiceHandler
	t       *testing.T
	folders []*desktopv1.Folder
}

func (s *testDirectoryService) ListFolders(ctx context.Context, _ *desktopv1.ListFoldersRequest) (*desktopv1.ListFoldersResponse, error) {
	if err := requireTestBearer(ctx, "access-token"); err != nil {
		return nil, err
	}
	return &desktopv1.ListFoldersResponse{Folders: s.folders, TotalCount: int64(len(s.folders))}, nil
}

func (s *testDirectoryService) RenameFolder(ctx context.Context, request *desktopv1.RenameFolderRequest) (*desktopv1.RenameFolderResponse, error) {
	if err := requireTestBearer(ctx, "access-token"); err != nil {
		return nil, err
	}
	if request.GetFolderId() != "42" || request.GetName() != "Work" || request.GetExpectedRevision() != 2 {
		s.t.Fatalf("RenameFolder request = %#v", request)
	}
	return &desktopv1.RenameFolderResponse{Folder: &desktopv1.Folder{
		Id: "42", Name: "Work", Revision: 3,
	}}, nil
}

func (s *retryDesktopService) AddFolder(ctx context.Context, request *desktopv1.AddFolderRequest) (*desktopv1.AddFolderResponse, error) {
	callInfo, ok := connect.CallInfoForServerContext(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeInternal, "missing call info")
	}
	token := callInfo.RequestHeader().Get("Authorization")
	s.tokens = append(s.tokens, token)
	if token != "Bearer fresh-token" {
		return nil, connect.NewError(connect.CodeUnauthenticated, "expired token")
	}
	return &desktopv1.AddFolderResponse{Folder: &desktopv1.Folder{Id: "42", Name: request.GetName(), Revision: 1}}, nil
}

type retryServerCredentials struct {
	refreshCalls int
}

func (*retryServerCredentials) ServerURL() string { return "in-process" }

func (*retryServerCredentials) AccessToken(context.Context) (string, error) {
	return "expired-token", nil
}

func (c *retryServerCredentials) ForceRefresh(context.Context) (string, error) {
	c.refreshCalls++
	return "fresh-token", nil
}

type uploadedFolder struct {
	ID       string
	folderID string
	parentID string
	name     string
}

type uploadedFile struct {
	metadata            []byte
	folderID            string
	parentID            string
	name                string
	size                uint64
	ContentHash         string
	mediaType           string
	expectedEntryID     string
	expectedRevision    uint64
	expectedContentHash string
	content             []byte
}

type uploadTestDesktopService struct {
	desktopv1.UnimplementedDesktopServiceHandler
	wantToken     string
	existingNames map[string]bool
	existingDirs  map[string]string
	existingFiles map[string]string
	folders       []uploadedFolder
	files         []uploadedFile
	uploads       map[string]*uploadedFile
	completeErr   error
	abortCalls    int
	skipUpload    bool
	putCalls      int
	receivedSize  uint64
	putRanges     []string
	putLengths    []int64
	putBodies     [][]byte
}

func (s *uploadTestDesktopService) AddDirectory(ctx context.Context, request *desktopv1.AddDirectoryRequest) (*desktopv1.AddDirectoryResponse, error) {
	if err := requireTestBearer(ctx, s.wantToken); err != nil {
		return nil, err
	}
	_, directoryExists := s.existingDirs[request.GetName()]
	_, fileExists := s.existingFiles[request.GetName()]
	if directoryExists || fileExists {
		return nil, connect.NewError(connect.CodeAlreadyExists, "directory already exists")
	}
	id := fmt.Sprintf("folder-%d", len(s.folders)+1)
	s.folders = append(s.folders, uploadedFolder{ID: id, folderID: request.GetFolderId(), parentID: request.GetParentId(), name: request.GetName()})
	return &desktopv1.AddDirectoryResponse{Entry: &desktopv1.DriveEntry{Id: id, FolderId: request.GetFolderId(), ParentId: request.GetParentId(), Name: request.GetName()}}, nil
}

func (s *uploadTestDesktopService) ListDirectory(ctx context.Context, request *desktopv1.ListDirectoryRequest) (*desktopv1.ListDirectoryResponse, error) {
	if err := requireTestBearer(ctx, s.wantToken); err != nil {
		return nil, err
	}
	response := &desktopv1.ListDirectoryResponse{}
	for entryPath, id := range s.existingDirs {
		parentPath := pathpkg.Dir(entryPath)
		if parentPath == "." {
			parentPath = ""
		}
		if parentPath == request.GetRelativePath() {
			response.Entries = append(response.Entries, &desktopv1.DriveEntry{Id: id, Name: pathpkg.Base(entryPath), Kind: "directory", Revision: 1})
		}
	}
	for entryPath, id := range s.existingFiles {
		parentPath := pathpkg.Dir(entryPath)
		if parentPath == "." {
			parentPath = ""
		}
		if parentPath == request.GetRelativePath() {
			response.Entries = append(response.Entries, &desktopv1.DriveEntry{Id: id, Name: pathpkg.Base(entryPath), Kind: "file", Revision: 1})
		}
	}
	if request.GetRelativePath() == "" || s.existingDirs[request.GetRelativePath()] != "" {
		return response, nil
	}
	return nil, connect.NewError(connect.CodeNotFound, "directory not found")
}

func (s *uploadTestDesktopService) PrepareUpload(ctx context.Context, metadata *desktopv1.PrepareUploadRequest) (*desktopv1.PrepareUploadResponse, error) {
	if err := requireTestBearer(ctx, s.wantToken); err != nil {
		return nil, err
	}
	if s.existingNames[metadata.GetName()] && metadata.GetExpectedRevision() == 0 {
		return nil, connect.NewError(connect.CodeAlreadyExists, "file already exists")
	}
	file := uploadedFile{
		metadata:            metadata.GetEncryptedMetadata(),
		folderID:            metadata.GetFolderId(),
		parentID:            metadata.GetParentId(),
		name:                metadata.GetName(),
		size:                metadata.GetSize(),
		ContentHash:         metadata.GetContentHash(),
		mediaType:           metadata.GetMediaType(),
		expectedEntryID:     metadata.GetExpectedEntryId(),
		expectedRevision:    metadata.GetExpectedRevision(),
		expectedContentHash: metadata.GetExpectedContentHash(),
	}
	if s.uploads == nil {
		s.uploads = make(map[string]*uploadedFile)
	}
	uploadID := fmt.Sprintf("upload-%d", len(s.uploads)+1)
	s.uploads[uploadID] = &file
	uploadURL := "/files/uploads/" + uploadID
	if s.skipUpload {
		uploadURL = ""
	}
	return &desktopv1.PrepareUploadResponse{UploadId: uploadID, UploadUrl: uploadURL, UploadSkipped: s.skipUpload, ReceivedSize: s.receivedSize}, nil
}

func (s *uploadTestDesktopService) CompleteUpload(ctx context.Context, request *desktopv1.CompleteUploadRequest) (*desktopv1.CompleteUploadResponse, error) {
	if err := requireTestBearer(ctx, s.wantToken); err != nil {
		return nil, err
	}
	file := s.uploads[request.GetUploadId()]
	if file == nil {
		return nil, connect.NewError(connect.CodeNotFound, "upload not found")
	}
	s.files = append(s.files, *file)
	delete(s.uploads, request.GetUploadId())
	if s.completeErr != nil {
		return nil, s.completeErr
	}
	entryID := fmt.Sprintf("file-%d", len(s.files))
	revision := uint64(1)
	if file.expectedRevision > 0 {
		entryID = file.expectedEntryID
		revision = file.expectedRevision + 1
	}
	return &desktopv1.CompleteUploadResponse{Entry: &desktopv1.DriveEntry{
		EncryptedMetadata: file.metadata, Id: entryID, ParentId: file.parentID, Name: file.name, Size: file.size,
		Revision: revision, ContentHash: file.ContentHash, Kind: "file",
	}}, nil
}

func (s *uploadTestDesktopService) AbortUpload(ctx context.Context, request *desktopv1.AbortUploadRequest) (*desktopv1.AbortUploadResponse, error) {
	if err := requireTestBearer(ctx, s.wantToken); err != nil {
		return nil, err
	}
	s.abortCalls++
	delete(s.uploads, request.GetUploadId())
	return &desktopv1.AbortUploadResponse{}, nil
}

func requireTestBearer(ctx context.Context, token string) error {
	callInfo, ok := connect.CallInfoForServerContext(ctx)
	if !ok || callInfo.RequestHeader().Get("Authorization") != "Bearer "+token {
		return connect.NewError(connect.CodeUnauthenticated, "invalid token")
	}
	return nil
}

func (s *testDesktopService) AddFolder(ctx context.Context, request *desktopv1.AddFolderRequest) (*desktopv1.AddFolderResponse, error) {
	s.t.Helper()
	callInfo, ok := connect.CallInfoForServerContext(ctx)
	if !ok {
		s.t.Fatal("server request did not include call info")
	}
	if authorization := callInfo.RequestHeader().Get("Authorization"); authorization != "Bearer "+s.wantToken {
		s.t.Fatalf("Authorization = %q, want Bearer token", authorization)
	}
	if request.GetName() != s.wantName {
		s.t.Fatalf("request = %#v", request)
	}
	if request.GetModifiedAt() == nil || !request.GetModifiedAt().AsTime().Equal(s.wantModified) {
		s.t.Fatalf("modified_at = %v, want %v", request.GetModifiedAt(), s.wantModified)
	}
	if s.responseErr != nil {
		return nil, s.responseErr
	}
	return &desktopv1.AddFolderResponse{Folder: &desktopv1.Folder{Id: "42", Name: request.GetName(), Revision: 1}}, nil
}

func (s *testDesktopService) DeleteFolder(ctx context.Context, request *desktopv1.DeleteFolderRequest) (*desktopv1.DeleteFolderResponse, error) {
	s.t.Helper()
	if err := requireTestBearer(ctx, s.wantToken); err != nil {
		return nil, err
	}
	if request.GetFolderId() != s.wantDeleteID {
		s.t.Fatalf("folder ID = %q, want %q", request.GetFolderId(), s.wantDeleteID)
	}
	if request.GetExpectedRevision() != s.wantDeleteRev {
		s.t.Fatalf("folder revision = %d, want %d", request.GetExpectedRevision(), s.wantDeleteRev)
	}
	if s.responseErr != nil {
		return nil, s.responseErr
	}
	return &desktopv1.DeleteFolderResponse{}, nil
}

func (s *testDesktopService) DeleteEntry(ctx context.Context, request *desktopv1.DeleteEntryRequest) (*desktopv1.DeleteEntryResponse, error) {
	s.t.Helper()
	if err := requireTestBearer(ctx, s.wantToken); err != nil {
		return nil, err
	}
	if request.GetFolderId() != s.wantDeleteID || request.GetEntryId() != s.wantEntryID || request.GetExpectedRevision() != s.wantDeleteRev {
		s.t.Fatalf("DeleteEntry request = %#v", request)
	}
	if s.responseErr != nil {
		return nil, s.responseErr
	}
	return &desktopv1.DeleteEntryResponse{}, nil
}

func (s *testDesktopService) ListDirectory(ctx context.Context, request *desktopv1.ListDirectoryRequest) (*desktopv1.ListDirectoryResponse, error) {
	s.t.Helper()
	if err := requireTestBearer(ctx, s.wantToken); err != nil {
		return nil, err
	}
	if request.GetFolderId() != s.wantListFolderID || request.GetRelativePath() != s.wantListPath {
		s.t.Fatalf("ListDirectory request = %#v", request)
	}
	if s.responseErr != nil {
		return nil, s.responseErr
	}
	return &desktopv1.ListDirectoryResponse{Entries: []*desktopv1.DriveEntry{{
		Name:       "plan.pdf",
		ModifiedAt: timestamppb.New(s.wantModified),
	}}}, nil
}

func (s *testDesktopService) ListEntryChanges(ctx context.Context, request *desktopv1.ListEntryChangesRequest) (*desktopv1.ListEntryChangesResponse, error) {
	s.t.Helper()
	if err := requireTestBearer(ctx, s.wantToken); err != nil {
		return nil, err
	}
	if request.GetFolderId() != s.wantListFolderID || request.GetAfterSequence() != s.wantChangeCursor {
		s.t.Fatalf("ListEntryChanges request = %#v", request)
	}
	if s.responseErr != nil {
		return nil, s.responseErr
	}
	if s.changeResponse == nil {
		return &desktopv1.ListEntryChangesResponse{NextSequence: request.GetAfterSequence()}, nil
	}
	return s.changeResponse, nil
}

func (s *testDesktopService) PutBlobVariant(ctx context.Context, request *desktopv1.PutBlobVariantRequest) (*desktopv1.PutBlobVariantResponse, error) {
	s.t.Helper()
	if err := requireTestBearer(ctx, s.wantToken); err != nil {
		return nil, err
	}
	digest := sha256.Sum256(s.wantVariant.Content)
	if request.GetEntryId() != s.wantVariantEntry || request.GetEntryRevision() != s.wantVariantRev ||
		request.GetVariant() != s.wantVariant.Name || request.GetContentHash() != hex.EncodeToString(digest[:]) ||
		!bytes.Equal(request.GetContent(), s.wantVariant.Content) || request.GetMediaType() != s.wantVariant.MediaType ||
		request.GetWidth() != s.wantVariant.Width || request.GetHeight() != s.wantVariant.Height {
		s.t.Fatalf("PutBlobVariant request = %#v", request)
	}
	return &desktopv1.PutBlobVariantResponse{
		Variant: request.GetVariant(), MediaType: request.GetMediaType(),
		Width: request.GetWidth(), Height: request.GetHeight(),
	}, nil
}

func (s *testDesktopService) GetBlobVariant(ctx context.Context, request *desktopv1.GetBlobVariantRequest) (*desktopv1.GetBlobVariantResponse, error) {
	s.t.Helper()
	if err := requireTestBearer(ctx, s.wantToken); err != nil {
		return nil, err
	}
	if request.GetFolderId() != s.wantListFolderID || request.GetRelativePath() != s.wantVariantPath || request.GetVariant() != s.wantVariantName {
		s.t.Fatalf("GetBlobVariant request = %#v", request)
	}
	return &desktopv1.GetBlobVariantResponse{
		Content: s.wantVariant.Content, Variant: s.wantVariant.Name, MediaType: s.wantVariant.MediaType,
		Width: s.wantVariant.Width, Height: s.wantVariant.Height,
	}, nil
}

func TestServerFolderRegistrarCallsConnectAPIWithBearerToken(t *testing.T) {
	modifiedAt := time.Date(2026, 12, 2, 9, 30, 0, 123000000, time.UTC)
	transport := newTestDesktopTransport(t, &testDesktopService{
		t:            t,
		wantToken:    "access-token",
		wantName:     "Projects",
		wantModified: modifiedAt,
	})

	registrar := newServerFolderRegistrar(transport, func() string { return "access-token" })
	remote, err := registrar.AddFolder(context.Background(), "Projects", modifiedAt)
	if err != nil {
		t.Fatalf("add server folder: %v", err)
	}
	if remote.ID != "42" || remote.Revision != 1 {
		t.Fatalf("remote folder = %#v", remote)
	}
}

func TestServerFolderRegistrarPutsAndGetsBlobVariant(t *testing.T) {
	variant := blobVariant{
		Name: "grid-v1", Content: []byte("thumbnail"), MediaType: "image/jpeg", Width: 176, Height: 99,
	}
	transport := newTestDesktopTransport(t, &testDesktopService{
		t: t, wantToken: "access-token", wantVariantEntry: "84", wantVariantRev: 3,
		wantListFolderID: "42", wantVariantPath: "media/clip.mp4", wantVariantName: "grid-v1",
		wantVariant: variant,
	})
	registrar := newServerFolderRegistrar(transport, func() string { return "access-token" })
	if err := registrar.PutBlobVariant(context.Background(), "84", 3, variant); err != nil {
		t.Fatalf("put blob variant: %v", err)
	}
	got, err := registrar.GetBlobVariant(context.Background(), "42", "media/clip.mp4", "grid-v1")
	if err != nil {
		t.Fatalf("get blob variant: %v", err)
	}
	if got.Name != variant.Name || got.MediaType != variant.MediaType || got.Width != variant.Width ||
		got.Height != variant.Height || !bytes.Equal(got.Content, variant.Content) {
		t.Fatalf("variant = %#v", got)
	}
}

func TestServerFolderRegistrarDeletesFolderWithBearerToken(t *testing.T) {
	transport := newTestDesktopTransport(t, &testDesktopService{
		t:             t,
		wantToken:     "access-token",
		wantDeleteID:  "42",
		wantDeleteRev: 2,
	})
	registrar := newServerFolderRegistrar(transport, func() string { return "access-token" })
	if err := registrar.DeleteFolder(context.Background(), "42", 2); err != nil {
		t.Fatalf("delete server folder: %v", err)
	}
}

func TestServerFolderRegistrarDeletesEntryWithBearerToken(t *testing.T) {
	transport := newTestDesktopTransport(t, &testDesktopService{
		t: t, wantToken: "access-token", wantDeleteID: "42", wantEntryID: "84", wantDeleteRev: 3,
	})
	registrar := newServerFolderRegistrar(transport, func() string { return "access-token" })
	if err := registrar.DeleteEntry(context.Background(), "42", "84", 3); err != nil {
		t.Fatalf("delete server entry: %v", err)
	}
}

func TestServerFolderRegistrarListsAndRenamesFolders(t *testing.T) {
	service := &testDirectoryService{t: t, folders: []*desktopv1.Folder{{
		Id: "42", Name: "Projects", Revision: 2,
	}}}
	transport := newTestDirectoryTransport(t, service)
	registrar := newServerFolderRegistrarWithClients(
		&staticServerCredentials{accessToken: func() string { return "access-token" }},
		nil,
		func(string) desktopv1.DirectoryServiceClient {
			return desktopv1.NewDirectoryServiceClient(connect.NewClient(transport))
		},
	)

	folders, err := registrar.ListFolders(context.Background())
	if err != nil {
		t.Fatalf("list folders: %v", err)
	}
	if len(folders) != 1 || folders[0].ID != "42" || folders[0].Revision != 2 {
		t.Fatalf("folders = %#v", folders)
	}
	renamed, err := registrar.RenameFolder(context.Background(), "42", "Work", 2)
	if err != nil {
		t.Fatalf("rename folder: %v", err)
	}
	if renamed.Name != "Work" || renamed.Revision != 3 {
		t.Fatalf("renamed folder = %#v", renamed)
	}
}

func TestServerFolderRegistrarListsDirectoryWithBearerToken(t *testing.T) {
	modifiedAt := time.Date(2026, 12, 3, 11, 0, 0, 123000000, time.UTC)
	transport := newTestDesktopTransport(t, &testDesktopService{
		t:                t,
		wantToken:        "access-token",
		wantListFolderID: "42",
		wantListPath:     "Design",
		wantModified:     modifiedAt,
	})
	registrar := newServerFolderRegistrar(transport, func() string { return "access-token" })
	entries, err := registrar.ListDirectory(context.Background(), "42", "Design")
	if err != nil {
		t.Fatalf("list server directory: %v", err)
	}
	if len(entries) != 1 || entries[0].Name != "plan.pdf" || !entries[0].ModifiedAt.Equal(modifiedAt) {
		t.Fatalf("entries = %#v", entries)
	}
}

func TestServerFolderRegistrarTreatsMissingDirectoryAsEmpty(t *testing.T) {
	transport := newTestDesktopTransport(t, &testDesktopService{
		t:                t,
		wantToken:        "access-token",
		wantListFolderID: "42",
		wantListPath:     "LocalOnly",
		responseErr:      connect.NewError(connect.CodeNotFound, "missing"),
	})
	registrar := newServerFolderRegistrar(transport, func() string { return "access-token" })
	entries, err := registrar.ListDirectory(context.Background(), "42", "LocalOnly")
	if err != nil {
		t.Fatalf("list missing server directory: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("entries = %#v, want empty", entries)
	}
}

func TestServerFolderRegistrarListsEntryChangesWithCursor(t *testing.T) {
	changedAt := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	transport := newTestDesktopTransport(t, &testDesktopService{
		t: t, wantToken: "access-token", wantListFolderID: "42", wantChangeCursor: 7,
		changeResponse: &desktopv1.ListEntryChangesResponse{
			Changes: []*desktopv1.EntryChange{{
				Sequence: 8, EntryId: "99", RelativePath: "notes.txt",
				Kind: "deleted", EntryKind: "file", Revision: 3,
				ChangedAt: timestamppb.New(changedAt),
			}},
			NextSequence: 8,
		},
	})
	registrar := newServerFolderRegistrar(transport, func() string { return "access-token" })
	page, err := registrar.ListEntryChanges(context.Background(), "42", 7)
	if err != nil {
		t.Fatalf("list entry changes: %v", err)
	}
	if len(page.Changes) != 1 || page.NextSequence != 8 || page.Changes[0].EntryID != "99" ||
		!page.Changes[0].ChangedAt.Equal(changedAt) {
		t.Fatalf("entry changes = %#v", page)
	}
}

func TestServerFolderRegistrarTreatsMissingFolderAsDeleted(t *testing.T) {
	transport := newTestDesktopTransport(t, &testDesktopService{
		t:             t,
		wantToken:     "access-token",
		wantDeleteID:  "42",
		wantDeleteRev: 2,
		responseErr:   connect.NewError(connect.CodeNotFound, "missing"),
	})
	registrar := newServerFolderRegistrar(transport, func() string { return "access-token" })
	if err := registrar.DeleteFolder(context.Background(), "42", 2); err != nil {
		t.Fatalf("delete missing server folder: %v", err)
	}
}

func TestServerFolderRegistrarRefreshesAndRetriesUnauthenticatedRequest(t *testing.T) {
	service := &retryDesktopService{}
	credentials := &retryServerCredentials{}
	transport := newTestDesktopTransport(t, service)
	registrar := newServerFolderRegistrarWithClient(credentials, func(string) desktopv1.DesktopServiceClient {
		return desktopv1.NewDesktopServiceClient(connect.NewClient(transport))
	})

	if _, err := registrar.AddFolder(context.Background(), "Projects", time.Now()); err != nil {
		t.Fatalf("add server folder: %v", err)
	}
	if credentials.refreshCalls != 1 {
		t.Fatalf("refresh calls = %d, want 1", credentials.refreshCalls)
	}
	wantTokens := []string{"Bearer expired-token", "Bearer fresh-token"}
	if len(service.tokens) != len(wantTokens) {
		t.Fatalf("request tokens = %#v", service.tokens)
	}
	for index, want := range wantTokens {
		if service.tokens[index] != want {
			t.Fatalf("request token %d = %q, want %q", index, service.tokens[index], want)
		}
	}
}

func TestServerFolderRegistrarRequiresAccessToken(t *testing.T) {
	registrar := newServerFolderRegistrar(connectinprocess.New(connect.NewServer()), func() string { return "" })
	if _, err := registrar.AddFolder(context.Background(), "Projects", time.Now()); err == nil {
		t.Fatal("expected a missing access token error")
	}
}

func TestServerFolderRegistrarMapsAlreadyExists(t *testing.T) {
	modifiedAt := time.Date(2026, 12, 2, 9, 30, 0, 0, time.UTC)
	transport := newTestDesktopTransport(t, &testDesktopService{
		t:            t,
		wantToken:    "access-token",
		wantName:     "Projects",
		wantModified: modifiedAt,
		responseErr:  connect.NewError(connect.CodeAlreadyExists, "duplicate"),
	})
	registrar := newServerFolderRegistrar(transport, func() string { return "access-token" })
	if _, err := registrar.AddFolder(context.Background(), "Projects", modifiedAt); err == nil || err.Error() != "SyncNest Server 中已存在同名文件夹" {
		t.Fatalf("add server folder error = %v", err)
	}
}

func TestServerFolderRegistrarUploadsDirectoryTree(t *testing.T) {
	rootPath := filepath.Join(t.TempDir(), "Package")
	docsPath := filepath.Join(rootPath, "Docs")
	internalPath := filepath.Join(rootPath, syncNestInternalDirectoryName, "download-stale")
	if err := os.MkdirAll(docsPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(internalPath, 0o700); err != nil {
		t.Fatal(err)
	}
	rootContent := []byte("root file")
	nestedContent := []byte("nested file")
	hiddenContent := []byte("hidden file")
	if err := os.WriteFile(filepath.Join(rootPath, "root.txt"), rootContent, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(docsPath, "readme.md"), nestedContent, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rootPath, ".env"), hiddenContent, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(internalPath, "partial.bin"), []byte("partial"), 0o600); err != nil {
		t.Fatal(err)
	}

	service := &uploadTestDesktopService{wantToken: "access-token"}
	registrar := newUploadTestRegistrar(t, service)
	result, err := registrar.UploadEntry(context.Background(), "root-42", "", rootPath, true, nil, nil, nil)
	if err != nil {
		t.Fatalf("upload directory: %v", err)
	}
	if result.Files != 3 || result.Folders != 2 || result.Bytes != int64(len(rootContent)+len(nestedContent)+len(hiddenContent)) {
		t.Fatalf("upload result = %#v", result)
	}
	if len(service.folders) != 2 {
		t.Fatalf("uploaded folders = %#v", service.folders)
	}
	if service.folders[0].name != "Package" || service.folders[0].folderID != "root-42" || service.folders[0].parentID != "" {
		t.Fatalf("root folder = %#v", service.folders[0])
	}
	if service.folders[1].name != "Docs" || service.folders[1].folderID != "root-42" || service.folders[1].parentID != service.folders[0].ID {
		t.Fatalf("nested folder = %#v", service.folders[1])
	}
	if len(service.files) != 3 {
		t.Fatalf("uploaded files = %#v", service.files)
	}

	filesByName := make(map[string]uploadedFile, len(service.files))
	for _, file := range service.files {
		filesByName[file.name] = file
	}
	assertUploadedFile(t, filesByName["root.txt"], "root-42", service.folders[0].ID, rootContent)
	assertUploadedFile(t, filesByName["readme.md"], "root-42", service.folders[1].ID, nestedContent)
	assertUploadedFile(t, filesByName[".env"], "root-42", service.folders[0].ID, hiddenContent)
}

func TestServerFolderRegistrarSkipsHiddenDirectoryEntries(t *testing.T) {
	rootPath := filepath.Join(t.TempDir(), "Package")
	hiddenDirectory := filepath.Join(rootPath, ".cache")
	if err := os.MkdirAll(hiddenDirectory, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rootPath, "visible.txt"), []byte("visible"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rootPath, ".env"), []byte("hidden"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hiddenDirectory, "cached.txt"), []byte("cached"), 0o600); err != nil {
		t.Fatal(err)
	}

	service := &uploadTestDesktopService{wantToken: "access-token"}
	registrar := newUploadTestRegistrar(t, service)
	result, err := registrar.UploadEntry(context.Background(), "root-42", "", rootPath, false, nil, nil, nil)
	if err != nil {
		t.Fatalf("upload directory: %v", err)
	}
	if result.Files != 1 || result.Folders != 1 || len(service.files) != 1 || service.files[0].name != "visible.txt" {
		t.Fatalf("upload result = %#v, folders = %#v, files = %#v", result, service.folders, service.files)
	}
}

func TestServerFolderRegistrarRejectsExistingFileWithoutBaseline(t *testing.T) {
	fileContent := []byte("already uploaded")
	filePath := filepath.Join(t.TempDir(), "existing.txt")
	if err := os.WriteFile(filePath, fileContent, 0o600); err != nil {
		t.Fatal(err)
	}

	service := &uploadTestDesktopService{
		wantToken:     "access-token",
		existingNames: map[string]bool{"existing.txt": true},
	}
	registrar := newUploadTestRegistrar(t, service)
	_, err := registrar.UploadEntry(context.Background(), "root-42", "", filePath, true, nil, nil, nil)
	if err == nil || err.Error() != "上传文件 \"existing.txt\": SyncNest Server 中已存在同名项目" {
		t.Fatalf("upload existing file error = %v", err)
	}
	if len(service.files) != 0 {
		t.Fatalf("uploaded files = %#v, want no content upload", service.files)
	}
}

func TestServerFolderRegistrarUpdatesUsingStoredBaseline(t *testing.T) {
	fileContent := []byte("updated content")
	filePath := filepath.Join(t.TempDir(), "existing.txt")
	if err := os.WriteFile(filePath, fileContent, 0o600); err != nil {
		t.Fatal(err)
	}
	service := &uploadTestDesktopService{
		wantToken:     "access-token",
		existingNames: map[string]bool{"existing.txt": true},
	}
	registrar := newUploadTestRegistrar(t, service)
	baselines := map[string]entrySyncBaseline{
		"existing.txt": {RemoteEntryID: "file-9", RemoteRevision: 4, ContentHash: fmt.Sprintf("%x", sha256.Sum256([]byte("previous content")))},
	}
	result, err := registrar.UploadEntry(context.Background(), "root-42", "", filePath, true, baselines, nil, nil)
	if err != nil {
		t.Fatalf("update existing file: %v", err)
	}
	if result.Files != 1 || len(result.Synced) != 1 || result.Synced[0].Remote.Revision != 5 {
		t.Fatalf("upload result = %#v", result)
	}
	if len(service.files) != 1 || service.files[0].expectedEntryID != "file-9" || service.files[0].expectedRevision != 4 || service.files[0].expectedContentHash == "" {
		t.Fatalf("uploaded file = %#v", service.files)
	}
}

func TestServerFolderRegistrarSkipsDataUploadWhenServerReusesContent(t *testing.T) {
	filePath := filepath.Join(t.TempDir(), "reused.txt")
	content := []byte("already stored")
	if err := os.WriteFile(filePath, content, 0o600); err != nil {
		t.Fatal(err)
	}
	service := &uploadTestDesktopService{wantToken: "access-token", skipUpload: true}
	registrar := newUploadTestRegistrar(t, service)
	result, err := registrar.UploadEntry(context.Background(), "root-42", "", filePath, true, nil, nil, nil)
	if err != nil {
		t.Fatalf("upload reused file: %v", err)
	}
	if result.Files != 1 || len(service.files) != 1 || service.putCalls != 0 {
		t.Fatalf("result = %#v, files = %#v, put calls = %d", result, service.files, service.putCalls)
	}
}

type downloadTestDesktopService struct {
	desktopv1.UnimplementedDesktopServiceHandler
	wantToken   string
	entry       *desktopv1.DriveEntry
	downloadURL string
}

func (s *downloadTestDesktopService) PrepareDownload(ctx context.Context, _ *desktopv1.PrepareDownloadRequest) (*desktopv1.PrepareDownloadResponse, error) {
	if err := requireTestBearer(ctx, s.wantToken); err != nil {
		return nil, err
	}
	return &desktopv1.PrepareDownloadResponse{Entry: s.entry, DownloadUrl: s.downloadURL}, nil
}

func TestServerFolderRegistrarUploadResumesFromServerOffset(t *testing.T) {
	content := []byte("resume this upload from the middle")
	filePath := filepath.Join(t.TempDir(), "resume.txt")
	if err := os.WriteFile(filePath, content, 0o600); err != nil {
		t.Fatal(err)
	}
	const offset = 7
	service := &uploadTestDesktopService{wantToken: "access-token", receivedSize: offset}
	registrar := newUploadTestRegistrar(t, service)
	if _, err := registrar.UploadEntry(context.Background(), "root-42", "", filePath, true, nil, nil, nil); err != nil {
		t.Fatalf("upload resumed file: %v", err)
	}
	if len(service.putRanges) != 1 || service.putRanges[0] != fmt.Sprintf("bytes %d-%d/%d", offset, len(content)-1, len(content)) {
		t.Fatalf("Content-Range = %#v", service.putRanges)
	}
	if len(service.putLengths) != 1 || service.putLengths[0] != int64(len(content)-offset) {
		t.Fatalf("Content-Length = %#v", service.putLengths)
	}
	if len(service.putBodies) != 1 || !bytes.Equal(service.putBodies[0], content[offset:]) {
		t.Fatalf("uploaded body = %q", service.putBodies)
	}
}

func TestServerFolderRegistrarDownloadResumesWithRange(t *testing.T) {
	content := []byte("hello world")
	digest := sha256.Sum256(content)
	service := &downloadTestDesktopService{
		wantToken: "access-token",
		entry: &desktopv1.DriveEntry{
			Id: "file-1", Name: "hello.txt", Size: uint64(len(content)), Revision: 1,
			ContentHash: hex.EncodeToString(digest[:]), Kind: "file",
		},
		downloadURL: "/files/downloads/file-1",
	}
	var gotRange string
	registrar := newServerFolderRegistrar(newTestDesktopTransport(t, service), func() string { return "access-token" })
	registrar.httpClient = &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		gotRange = request.Header.Get("Range")
		header := make(http.Header)
		header.Set("Content-Range", fmt.Sprintf("bytes 5-%d/%d", len(content)-1, len(content)))
		return &http.Response{
			StatusCode: http.StatusPartialContent,
			Body:       io.NopCloser(bytes.NewReader(content[5:])),
			Header:     header,
			Request:    request,
		}, nil
	})}
	destination := &bytes.Buffer{}
	_, _ = destination.Write(content[:5])
	entry, err := registrar.DownloadFile(context.Background(), "root-42", "hello.txt", destination, 5, nil, nil)
	if err != nil {
		t.Fatalf("resumed download: %v", err)
	}
	if gotRange != "bytes=5-" {
		t.Fatalf("Range = %q", gotRange)
	}
	if destination.String() != string(content) {
		t.Fatalf("downloaded content = %q", destination.String())
	}
	if entry.Revision != 1 || entry.ContentHash != hex.EncodeToString(digest[:]) {
		t.Fatalf("entry = %#v", entry)
	}
}

func TestServerFolderRegistrarDownloadRestartsWhenServerIgnoresRange(t *testing.T) {
	content := []byte("hello world")
	digest := sha256.Sum256(content)
	service := &downloadTestDesktopService{
		wantToken: "access-token",
		entry: &desktopv1.DriveEntry{
			Id: "file-1", Name: "hello.txt", Size: uint64(len(content)), Revision: 1,
			ContentHash: hex.EncodeToString(digest[:]), Kind: "file",
		},
		downloadURL: "/files/downloads/file-1",
	}
	registrar := newServerFolderRegistrar(newTestDesktopTransport(t, service), func() string { return "access-token" })
	registrar.httpClient = &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(bytes.NewReader(content)),
			Header:     make(http.Header),
			Request:    request,
		}, nil
	})}
	if _, err := registrar.DownloadFile(context.Background(), "root-42", "hello.txt", &bytes.Buffer{}, 5, nil, nil); !errors.Is(err, errDownloadRestart) {
		t.Fatalf("download error = %v, want restart", err)
	}
}

func TestServerFolderRegistrarKeepsSessionOnRetryableUploadConflict(t *testing.T) {
	filePath := filepath.Join(t.TempDir(), "resume-conflict.txt")
	if err := os.WriteFile(filePath, []byte("partial upload"), 0o600); err != nil {
		t.Fatal(err)
	}
	service := &uploadTestDesktopService{wantToken: "access-token"}
	registrar := newServerFolderRegistrar(newTestDesktopTransport(t, service), func() string { return "access-token" })
	registrar.httpClient = &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusConflict, Body: http.NoBody, Header: make(http.Header), Request: request}, nil
	})}
	if _, err := registrar.UploadEntry(context.Background(), "root-42", "", filePath, true, nil, nil, nil); err == nil {
		t.Fatal("expected a retryable upload conflict")
	}
	if service.abortCalls != 0 {
		t.Fatalf("AbortUpload calls = %d, want 0 so the session can resume", service.abortCalls)
	}
}

func TestServerFolderRegistrarAbortsSessionOnFatalUploadRejection(t *testing.T) {
	filePath := filepath.Join(t.TempDir(), "rejected.txt")
	if err := os.WriteFile(filePath, []byte("bad upload"), 0o600); err != nil {
		t.Fatal(err)
	}
	service := &uploadTestDesktopService{wantToken: "access-token"}
	registrar := newServerFolderRegistrar(newTestDesktopTransport(t, service), func() string { return "access-token" })
	registrar.httpClient = &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusUnprocessableEntity, Body: http.NoBody, Header: make(http.Header), Request: request}, nil
	})}
	if _, err := registrar.UploadEntry(context.Background(), "root-42", "", filePath, true, nil, nil, nil); err == nil {
		t.Fatal("expected a fatal upload rejection")
	}
	if service.abortCalls != 1 {
		t.Fatalf("AbortUpload calls = %d, want 1 for an unrecoverable rejection", service.abortCalls)
	}
}

func TestServerFolderRegistrarDoesNotAbortAfterCompletionError(t *testing.T) {
	filePath := filepath.Join(t.TempDir(), "commit-lost.txt")
	if err := os.WriteFile(filePath, []byte("committed content"), 0o600); err != nil {
		t.Fatal(err)
	}
	service := &uploadTestDesktopService{
		wantToken:   "access-token",
		completeErr: connect.NewError(connect.CodeInternal, "completion response lost"),
	}
	registrar := newUploadTestRegistrar(t, service)
	if _, err := registrar.UploadEntry(context.Background(), "root-42", "", filePath, true, nil, nil, nil); err == nil {
		t.Fatal("expected completion error")
	}
	if service.abortCalls != 0 {
		t.Fatalf("AbortUpload calls = %d, want 0 after an ambiguous completion", service.abortCalls)
	}
}

func TestServerFolderRegistrarReusesExistingDirectory(t *testing.T) {
	rootPath := filepath.Join(t.TempDir(), "Package")
	if err := os.Mkdir(rootPath, 0o755); err != nil {
		t.Fatal(err)
	}
	fileContent := []byte("new child")
	if err := os.WriteFile(filepath.Join(rootPath, "child.txt"), fileContent, 0o600); err != nil {
		t.Fatal(err)
	}

	service := &uploadTestDesktopService{
		wantToken:    "access-token",
		existingDirs: map[string]string{"Package": "existing-folder"},
	}
	registrar := newUploadTestRegistrar(t, service)
	result, err := registrar.UploadEntry(context.Background(), "root-42", "", rootPath, true, nil, nil, nil)
	if err != nil {
		t.Fatalf("upload existing directory: %v", err)
	}
	if result.Folders != 1 || result.Files != 1 || result.Existing != 1 {
		t.Fatalf("upload result = %#v", result)
	}
	if len(service.folders) != 0 {
		t.Fatalf("created folders = %#v, want existing folder reused", service.folders)
	}
	if len(service.files) != 1 || service.files[0].parentID != "existing-folder" || string(service.files[0].content) != string(fileContent) {
		t.Fatalf("uploaded files = %#v", service.files)
	}
}

func TestServerFolderRegistrarUploadsIntoResolvedParentDirectory(t *testing.T) {
	fileContent := []byte("nested child")
	filePath := filepath.Join(t.TempDir(), "child.txt")
	if err := os.WriteFile(filePath, fileContent, 0o600); err != nil {
		t.Fatal(err)
	}

	service := &uploadTestDesktopService{
		wantToken:    "access-token",
		existingDirs: map[string]string{"Documents": "documents-folder"},
	}
	registrar := newUploadTestRegistrar(t, service)
	if _, err := registrar.UploadEntry(context.Background(), "root-42", "Documents", filePath, true, nil, nil, nil); err != nil {
		t.Fatalf("upload nested file: %v", err)
	}
	if len(service.files) != 1 || service.files[0].parentID != "documents-folder" {
		t.Fatalf("uploaded files = %#v, want resolved parent", service.files)
	}
}

func TestServerFolderRegistrarRejectsExistingFileAsDirectory(t *testing.T) {
	rootPath := filepath.Join(t.TempDir(), "document.txt")
	if err := os.Mkdir(rootPath, 0o755); err != nil {
		t.Fatal(err)
	}

	service := &uploadTestDesktopService{
		wantToken:     "access-token",
		existingFiles: map[string]string{"document.txt": "existing-file"},
	}
	registrar := newUploadTestRegistrar(t, service)
	_, err := registrar.UploadEntry(context.Background(), "root-42", "", rootPath, true, nil, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "同名项目不是文件夹") {
		t.Fatalf("upload directory over file error = %v", err)
	}
}

func TestServerFolderRegistrarRejectsSymlinkBeforeRemoteMutation(t *testing.T) {
	rootPath := filepath.Join(t.TempDir(), "Package")
	if err := os.Mkdir(rootPath, 0o755); err != nil {
		t.Fatal(err)
	}
	targetPath := filepath.Join(rootPath, "target.txt")
	if err := os.WriteFile(targetPath, []byte("target"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(targetPath, filepath.Join(rootPath, "link.txt")); err != nil {
		t.Skipf("create symlink: %v", err)
	}

	service := &uploadTestDesktopService{wantToken: "access-token"}
	registrar := newUploadTestRegistrar(t, service)
	if _, err := registrar.UploadEntry(context.Background(), "root-42", "", rootPath, true, nil, nil, nil); err == nil {
		t.Fatal("expected symlink upload to fail")
	}
	if len(service.folders) != 0 || len(service.files) != 0 {
		t.Fatalf("remote mutations = folders %#v, files %#v", service.folders, service.files)
	}
}

func assertUploadedFile(t *testing.T, file uploadedFile, wantFolderID, wantParentID string, wantContent []byte) {
	t.Helper()
	wantHash := sha256.Sum256(wantContent)
	if file.folderID != wantFolderID || file.parentID != wantParentID || file.size != uint64(len(wantContent)) || string(file.content) != string(wantContent) {
		t.Fatalf("uploaded file = %#v, want parent %q and content %q", file, wantParentID, wantContent)
	}
	if file.ContentHash != hex.EncodeToString(wantHash[:]) {
		t.Fatalf("content hash = %q, want %x", file.ContentHash, wantHash)
	}
	if file.mediaType == "" {
		t.Fatal("media type was empty")
	}
}

func newUploadTestRegistrar(t *testing.T, service *uploadTestDesktopService) *serverFolderRegistrar {
	t.Helper()
	registrar := newServerFolderRegistrar(newTestDesktopTransport(t, service), func() string { return "access-token" })
	registrar.httpClient = &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		service.putCalls++
		if request.Method != http.MethodPut || request.Header.Get("Authorization") != "Bearer "+service.wantToken {
			return &http.Response{StatusCode: http.StatusUnauthorized, Body: http.NoBody, Header: make(http.Header), Request: request}, nil
		}
		uploadID := strings.TrimPrefix(request.URL.Path, "/files/uploads/")
		file := service.uploads[uploadID]
		if file == nil {
			return &http.Response{StatusCode: http.StatusNotFound, Body: http.NoBody, Header: make(http.Header), Request: request}, nil
		}
		content, err := io.ReadAll(request.Body)
		if err != nil {
			return nil, err
		}
		service.putRanges = append(service.putRanges, request.Header.Get("Content-Range"))
		service.putLengths = append(service.putLengths, request.ContentLength)
		service.putBodies = append(service.putBodies, append([]byte(nil), content...))
		file.content = append(file.content[:0], content...)
		return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody, Header: make(http.Header), Request: request}, nil
	})}
	return registrar
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return fn(request)
}

func newTestDesktopTransport(t *testing.T, service desktopv1.DesktopServiceHandler) connect.Transport {
	t.Helper()
	dispatcher := connect.NewServer()
	desktopv1.RegisterDesktopServiceHandler(dispatcher, service)
	return connectinprocess.New(dispatcher)
}

func newTestDirectoryTransport(t *testing.T, service desktopv1.DirectoryServiceHandler) connect.Transport {
	t.Helper()
	dispatcher := connect.NewServer()
	desktopv1.RegisterDirectoryServiceHandler(dispatcher, service)
	return connectinprocess.New(dispatcher)
}

type uploadDeadlineRecordingService struct {
	*uploadTestDesktopService
	prepareDeadline     time.Time
	prepareHasDeadline  bool
	completeDeadline    time.Time
	completeHasDeadline bool
}

func (s *uploadDeadlineRecordingService) PrepareUpload(ctx context.Context, request *desktopv1.PrepareUploadRequest) (*desktopv1.PrepareUploadResponse, error) {
	s.prepareDeadline, s.prepareHasDeadline = ctx.Deadline()
	return s.uploadTestDesktopService.PrepareUpload(ctx, request)
}

func (s *uploadDeadlineRecordingService) CompleteUpload(ctx context.Context, request *desktopv1.CompleteUploadRequest) (*desktopv1.CompleteUploadResponse, error) {
	s.completeDeadline, s.completeHasDeadline = ctx.Deadline()
	return s.uploadTestDesktopService.CompleteUpload(ctx, request)
}

type downloadDeadlineRecordingService struct {
	*downloadTestDesktopService
	prepareDeadline    time.Time
	prepareHasDeadline bool
}

func (s *downloadDeadlineRecordingService) PrepareDownload(ctx context.Context, request *desktopv1.PrepareDownloadRequest) (*desktopv1.PrepareDownloadResponse, error) {
	s.prepareDeadline, s.prepareHasDeadline = ctx.Deadline()
	return s.downloadTestDesktopService.PrepareDownload(ctx, request)
}

func assertShortRequestDeadline(t *testing.T, operation string, deadline time.Time, present bool) {
	t.Helper()
	if !present {
		t.Fatalf("%s request context has no deadline", operation)
	}
	if remaining := time.Until(deadline); remaining > serverRequestTimeout {
		t.Fatalf("%s deadline = %v from now, want at most %v", operation, remaining, serverRequestTimeout)
	}
}

func TestServerFolderRegistrarStreamsUploadWithoutTotalDeadline(t *testing.T) {
	filePath := filepath.Join(t.TempDir(), "large.bin")
	content := bytes.Repeat([]byte("x"), 1024)
	if err := os.WriteFile(filePath, content, 0o600); err != nil {
		t.Fatal(err)
	}
	service := &uploadDeadlineRecordingService{uploadTestDesktopService: &uploadTestDesktopService{wantToken: "access-token"}}
	registrar := newServerFolderRegistrar(newTestDesktopTransport(t, service), func() string { return "access-token" })
	putHasDeadline := true
	registrar.httpClient = &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		_, putHasDeadline = request.Context().Deadline()
		uploadID := strings.TrimPrefix(request.URL.Path, "/files/uploads/")
		file := service.uploads[uploadID]
		if file == nil {
			return &http.Response{StatusCode: http.StatusNotFound, Body: http.NoBody, Header: make(http.Header), Request: request}, nil
		}
		body, err := io.ReadAll(request.Body)
		if err != nil {
			return nil, err
		}
		file.content = append(file.content[:0], body...)
		return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody, Header: make(http.Header), Request: request}, nil
	})}

	if _, err := registrar.UploadEntry(context.Background(), "root-42", "", filePath, true, nil, nil, nil); err != nil {
		t.Fatalf("upload file: %v", err)
	}
	if putHasDeadline {
		t.Fatal("streaming upload request has a deadline; large uploads would be cancelled by total elapsed time")
	}
	assertShortRequestDeadline(t, "PrepareUpload", service.prepareDeadline, service.prepareHasDeadline)
	assertShortRequestDeadline(t, "CompleteUpload", service.completeDeadline, service.completeHasDeadline)
}

func TestServerFolderRegistrarStreamsDownloadWithoutTotalDeadline(t *testing.T) {
	content := []byte("large download content")
	digest := sha256.Sum256(content)
	service := &downloadDeadlineRecordingService{downloadTestDesktopService: &downloadTestDesktopService{
		wantToken: "access-token",
		entry: &desktopv1.DriveEntry{
			Id: "file-1", Name: "large.bin", Size: uint64(len(content)), Revision: 1,
			ContentHash: hex.EncodeToString(digest[:]), Kind: "file",
		},
		downloadURL: "/files/downloads/file-1",
	}}
	registrar := newServerFolderRegistrar(newTestDesktopTransport(t, service), func() string { return "access-token" })
	getHasDeadline := true
	registrar.httpClient = &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		_, getHasDeadline = request.Context().Deadline()
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(bytes.NewReader(content)),
			Header:     make(http.Header),
			Request:    request,
		}, nil
	})}

	if _, err := registrar.DownloadFile(context.Background(), "root-42", "large.bin", &bytes.Buffer{}, 0, nil, nil); err != nil {
		t.Fatalf("download file: %v", err)
	}
	if getHasDeadline {
		t.Fatal("streaming download request has a deadline; large downloads would be cancelled by total elapsed time")
	}
	assertShortRequestDeadline(t, "PrepareDownload", service.prepareDeadline, service.prepareHasDeadline)
}
