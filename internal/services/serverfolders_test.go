package services

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectinprocess"
	syncnestv1 "github.com/syncnest-io/syncnest-desktop/pkg/proto/syncnest/v1"
)

type testDesktopService struct {
	syncnestv1.UnimplementedDesktopServiceHandler
	t            *testing.T
	wantToken    string
	wantName     string
	wantModified time.Time
	responseErr  error
}

func (s *testDesktopService) AddFolder(ctx context.Context, request *syncnestv1.AddFolderRequest) (*syncnestv1.AddFolderResponse, error) {
	s.t.Helper()
	callInfo, ok := connect.CallInfoForServerContext(ctx)
	if !ok {
		s.t.Fatal("server request did not include call info")
	}
	if authorization := callInfo.RequestHeader().Get("Authorization"); authorization != "Bearer "+s.wantToken {
		s.t.Fatalf("Authorization = %q, want Bearer token", authorization)
	}
	if request.GetParentId() != "" || request.GetName() != s.wantName {
		s.t.Fatalf("request = %#v", request)
	}
	if request.GetModifiedAt() == nil || !request.GetModifiedAt().AsTime().Equal(s.wantModified) {
		s.t.Fatalf("modified_at = %v, want %v", request.GetModifiedAt(), s.wantModified)
	}
	if s.responseErr != nil {
		return nil, s.responseErr
	}
	return &syncnestv1.AddFolderResponse{Entry: &syncnestv1.DriveEntry{Id: "42", Name: request.GetName()}}, nil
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
	if err := registrar.AddFolder(context.Background(), "Projects", modifiedAt); err != nil {
		t.Fatalf("add server folder: %v", err)
	}
}

func TestServerFolderRegistrarRequiresAccessToken(t *testing.T) {
	registrar := newServerFolderRegistrar(connectinprocess.New(connect.NewServer()), func() string { return "" })
	if err := registrar.AddFolder(context.Background(), "Projects", time.Now()); err == nil {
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
	if err := registrar.AddFolder(context.Background(), "Projects", modifiedAt); err == nil || err.Error() != "SyncNest Server 中已存在同名文件夹" {
		t.Fatalf("add server folder error = %v", err)
	}
}

func newTestDesktopTransport(t *testing.T, service syncnestv1.DesktopServiceHandler) connect.Transport {
	t.Helper()
	dispatcher := connect.NewServer()
	syncnestv1.RegisterDesktopServiceHandler(dispatcher, service)
	return connectinprocess.New(dispatcher)
}
