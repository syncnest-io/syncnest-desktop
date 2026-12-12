package auth

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectinprocess"
	"github.com/syncnest-io/syncnest-desktop/internal/config"
	desktopv1 "github.com/syncnest-io/syncnest-desktop/pkg/proto/syncnest/desktop/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type memoryRefreshTokenStore struct {
	tokens map[string]string
}

func newMemoryRefreshTokenStore() *memoryRefreshTokenStore {
	return &memoryRefreshTokenStore{tokens: make(map[string]string)}
}

func (s *memoryRefreshTokenStore) Get(serverURL string) (string, error) {
	token, ok := s.tokens[serverURL]
	if !ok {
		return "", errSecretNotFound
	}
	return token, nil
}

func (s *memoryRefreshTokenStore) Set(serverURL, refreshToken string) error {
	s.tokens[serverURL] = refreshToken
	return nil
}

func (s *memoryRefreshTokenStore) Delete(serverURL string) error {
	delete(s.tokens, serverURL)
	return nil
}

type testDesktopAuthService struct {
	desktopv1.UnimplementedDesktopAuthServiceHandler
	t                 *testing.T
	now               time.Time
	refreshCalls      int
	currentToken      string
	logoutToken       string
	invalidLogin      bool
	changeToken       string
	oldPassword       string
	newPassword       string
	currentUserError  error
	listToken         string
	revokeToken       string
	revokeSessionID   string
	revokeOthersToken string
}

type testDesktopPingService struct {
	desktopv1.UnimplementedDesktopServiceHandler
	response *desktopv1.PingResponse
	err      error
}

func (s *testDesktopPingService) Ping(context.Context, *desktopv1.PingRequest) (*desktopv1.PingResponse, error) {
	return s.response, s.err
}

func (s *testDesktopAuthService) Login(_ context.Context, request *desktopv1.DesktopAuthServiceLoginRequest) (*desktopv1.DesktopAuthServiceLoginResponse, error) {
	if s.invalidLogin || request.GetUsername() != "alice" || request.GetPassword() != "secret" {
		return nil, connect.NewError(connect.CodeUnauthenticated, "invalid credentials")
	}
	return &desktopv1.DesktopAuthServiceLoginResponse{
		User:                  testAuthUser(),
		AccessToken:           "access-1",
		RefreshToken:          "refresh-1",
		AccessTokenExpiresAt:  timestamppb.New(s.now.Add(time.Hour)),
		RefreshTokenExpiresAt: timestamppb.New(s.now.Add(24 * time.Hour)),
	}, nil
}

func (s *testDesktopAuthService) RefreshToken(_ context.Context, request *desktopv1.DesktopAuthServiceRefreshTokenRequest) (*desktopv1.DesktopAuthServiceRefreshTokenResponse, error) {
	if request.GetRefreshToken() != "refresh-1" {
		return nil, connect.NewError(connect.CodeUnauthenticated, "invalid refresh token")
	}
	s.refreshCalls++
	return &desktopv1.DesktopAuthServiceRefreshTokenResponse{
		AccessToken:           "access-2",
		RefreshToken:          "refresh-2",
		AccessTokenExpiresAt:  timestamppb.New(s.now.Add(2 * time.Hour)),
		RefreshTokenExpiresAt: timestamppb.New(s.now.Add(48 * time.Hour)),
	}, nil
}

func (s *testDesktopAuthService) GetCurrentUser(ctx context.Context, _ *desktopv1.DesktopAuthServiceGetCurrentUserRequest) (*desktopv1.DesktopAuthServiceGetCurrentUserResponse, error) {
	if s.currentUserError != nil {
		return nil, s.currentUserError
	}
	callInfo, ok := connect.CallInfoForServerContext(ctx)
	if !ok {
		s.t.Fatal("GetCurrentUser() missing call info")
	}
	s.currentToken = callInfo.RequestHeader().Get("Authorization")
	return &desktopv1.DesktopAuthServiceGetCurrentUserResponse{User: testAuthUser()}, nil
}

func (s *testDesktopAuthService) ChangePassword(ctx context.Context, request *desktopv1.DesktopAuthServiceChangePasswordRequest) (*desktopv1.DesktopAuthServiceChangePasswordResponse, error) {
	callInfo, ok := connect.CallInfoForServerContext(ctx)
	if !ok {
		s.t.Fatal("ChangePassword() missing call info")
	}
	s.changeToken = callInfo.RequestHeader().Get("Authorization")
	s.oldPassword = request.GetCurrentPassword()
	s.newPassword = request.GetNewPassword()
	return &desktopv1.DesktopAuthServiceChangePasswordResponse{
		User:                  testAuthUser(),
		AccessToken:           "access-2",
		RefreshToken:          "refresh-2",
		AccessTokenExpiresAt:  timestamppb.New(s.now.Add(2 * time.Hour)),
		RefreshTokenExpiresAt: timestamppb.New(s.now.Add(48 * time.Hour)),
	}, nil
}

func (s *testDesktopAuthService) ListSessions(ctx context.Context, _ *desktopv1.DesktopAuthServiceListSessionsRequest) (*desktopv1.DesktopAuthServiceListSessionsResponse, error) {
	callInfo, ok := connect.CallInfoForServerContext(ctx)
	if !ok {
		s.t.Fatal("ListSessions() missing call info")
	}
	s.listToken = callInfo.RequestHeader().Get("Authorization")
	return &desktopv1.DesktopAuthServiceListSessionsResponse{Sessions: []*desktopv1.DesktopSession{
		{
			Id: "7", DeviceName: "Studio Mac", Platform: "darwin", AppVersion: "1.2.3",
			CreatedAt: timestamppb.New(s.now), LastSeenAt: timestamppb.New(s.now), ExpiresAt: timestamppb.New(s.now.Add(24 * time.Hour)), Current: true,
		},
		{
			Id: "9", DeviceName: "Office PC", Platform: "windows", AppVersion: "1.2.0",
			CreatedAt: timestamppb.New(s.now.Add(-time.Hour)), LastSeenAt: timestamppb.New(s.now.Add(-time.Minute)), ExpiresAt: timestamppb.New(s.now.Add(23 * time.Hour)),
		},
	}}, nil
}

func (s *testDesktopAuthService) RevokeSession(ctx context.Context, request *desktopv1.DesktopAuthServiceRevokeSessionRequest) (*desktopv1.DesktopAuthServiceRevokeSessionResponse, error) {
	callInfo, ok := connect.CallInfoForServerContext(ctx)
	if !ok {
		s.t.Fatal("RevokeSession() missing call info")
	}
	s.revokeToken = callInfo.RequestHeader().Get("Authorization")
	s.revokeSessionID = request.GetSessionId()
	return &desktopv1.DesktopAuthServiceRevokeSessionResponse{}, nil
}

func (s *testDesktopAuthService) RevokeOtherSessions(ctx context.Context, _ *desktopv1.DesktopAuthServiceRevokeOtherSessionsRequest) (*desktopv1.DesktopAuthServiceRevokeOtherSessionsResponse, error) {
	callInfo, ok := connect.CallInfoForServerContext(ctx)
	if !ok {
		s.t.Fatal("RevokeOtherSessions() missing call info")
	}
	s.revokeOthersToken = callInfo.RequestHeader().Get("Authorization")
	return &desktopv1.DesktopAuthServiceRevokeOtherSessionsResponse{
		AccessToken:           "access-3",
		RefreshToken:          "refresh-3",
		AccessTokenExpiresAt:  timestamppb.New(s.now.Add(3 * time.Hour)),
		RefreshTokenExpiresAt: timestamppb.New(s.now.Add(72 * time.Hour)),
	}, nil
}

func (s *testDesktopAuthService) Logout(_ context.Context, request *desktopv1.DesktopAuthServiceLogoutRequest) (*desktopv1.DesktopAuthServiceLogoutResponse, error) {
	s.logoutToken = request.GetRefreshToken()
	return &desktopv1.DesktopAuthServiceLogoutResponse{}, nil
}

func testAuthUser() *desktopv1.DesktopUser {
	return &desktopv1.DesktopUser{Id: "7", Username: "alice", DisplayName: "Alice", Role: "user"}
}

func TestAuthServiceLoginStoresRefreshTokenAndKeepsAccessTokenInMemory(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	remote := &testDesktopAuthService{t: t, now: now}
	tokens := newMemoryRefreshTokenStore()
	service := newTestAuthService(tokens, remote)
	service.now = func() time.Time { return now }

	session, err := service.Login("http://localhost:8081/", " alice ", "secret")
	if err != nil {
		t.Fatalf("Login() error = %v", err)
	}
	if session.User.Username != "alice" || session.ServerURL != "http://localhost:8081" {
		t.Fatalf("Login() session = %#v", session)
	}
	if tokens.tokens[session.ServerURL] != "refresh-1" {
		t.Fatalf("stored refresh token = %q", tokens.tokens[session.ServerURL])
	}
	accessToken, err := service.AccessToken(context.Background())
	if err != nil || accessToken != "access-1" {
		t.Fatalf("AccessToken() = %q, %v", accessToken, err)
	}
}

func TestAuthServiceChangesPasswordAndStoresReplacementSession(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	remote := &testDesktopAuthService{t: t, now: now}
	tokens := newMemoryRefreshTokenStore()
	service := newTestAuthService(tokens, remote)
	service.now = func() time.Time { return now }
	if _, err := service.Login("http://localhost:8081", "alice", "secret"); err != nil {
		t.Fatal(err)
	}

	session, err := service.ChangePassword("secret", "new-secret")
	if err != nil {
		t.Fatalf("ChangePassword() error = %v", err)
	}
	if session.User.Username != "alice" || remote.changeToken != "Bearer access-1" ||
		remote.oldPassword != "secret" || remote.newPassword != "new-secret" {
		t.Fatalf("ChangePassword() session = %#v, remote = %#v", session, remote)
	}
	if tokens.tokens[session.ServerURL] != "refresh-2" {
		t.Fatalf("stored refresh token = %q", tokens.tokens[session.ServerURL])
	}
	accessToken, err := service.AccessToken(context.Background())
	if err != nil || accessToken != "access-2" {
		t.Fatalf("AccessToken() = %q, %v", accessToken, err)
	}
}

func TestAuthServiceRestoresAndRotatesSavedSession(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	remote := &testDesktopAuthService{t: t, now: now}
	tokens := newMemoryRefreshTokenStore()
	tokens.tokens[config.DefaultServerURL] = "refresh-1"
	service := newTestAuthService(tokens, remote)
	service.now = func() time.Time { return now }

	session, err := service.RestoreSession(config.DefaultServerURL)
	if err != nil {
		t.Fatalf("RestoreSession() error = %v", err)
	}
	if session == nil || session.User.DisplayName != "Alice" {
		t.Fatalf("RestoreSession() session = %#v", session)
	}
	if tokens.tokens[config.DefaultServerURL] != "refresh-2" || remote.refreshCalls != 1 {
		t.Fatalf("rotated token = %q, calls = %d", tokens.tokens[config.DefaultServerURL], remote.refreshCalls)
	}
	if remote.currentToken != "Bearer access-2" {
		t.Fatalf("current user authorization = %q", remote.currentToken)
	}
}

func TestAuthServiceReturnsNilWhenNoSessionIsSaved(t *testing.T) {
	remote := &testDesktopAuthService{t: t, now: time.Now()}
	service := newTestAuthService(newMemoryRefreshTokenStore(), remote)
	session, err := service.RestoreSession(config.DefaultServerURL)
	if err != nil || session != nil {
		t.Fatalf("RestoreSession() = %#v, %v", session, err)
	}
}

func TestAuthServiceUsesConfiguredEnvironmentCredentials(t *testing.T) {
	service := newTestAuthService(newMemoryRefreshTokenStore(), &testDesktopAuthService{t: t, now: time.Now()})
	service.serverConfig = config.ServerConfig{
		URL:         "https://sync.example.com/",
		AccessToken: "environment-token",
	}

	session, err := service.RestoreSession(config.DefaultServerURL)
	if err != nil {
		t.Fatalf("RestoreSession() error = %v", err)
	}
	if session == nil || session.ServerURL != "https://sync.example.com" || !session.ManagedByEnvironment {
		t.Fatalf("RestoreSession() session = %#v", session)
	}
	token, err := service.AccessToken(context.Background())
	if err != nil || token != "environment-token" {
		t.Fatalf("AccessToken() = %q, %v", token, err)
	}
}

func TestAuthServiceMapsInvalidCredentials(t *testing.T) {
	remote := &testDesktopAuthService{t: t, now: time.Now(), invalidLogin: true}
	service := newTestAuthService(newMemoryRefreshTokenStore(), remote)
	_, err := service.Login(config.DefaultServerURL, "alice", "wrong")
	if err == nil || err.Error() != "用户名或密码错误，或者登录已过期" {
		t.Fatalf("Login() error = %v", err)
	}
}

func TestAuthServiceManagesDeviceSessions(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	remote := &testDesktopAuthService{t: t, now: now}
	tokens := newMemoryRefreshTokenStore()
	service := newTestAuthService(tokens, remote)
	service.now = func() time.Time { return now }
	if _, err := service.Login("http://localhost:8081", "alice", "secret"); err != nil {
		t.Fatal(err)
	}

	sessions, err := service.ListSessions()
	if err != nil {
		t.Fatalf("ListSessions() error = %v", err)
	}
	if len(sessions) != 2 || !sessions[0].Current || sessions[1].DeviceName != "Office PC" || sessions[1].Platform != "windows" {
		t.Fatalf("ListSessions() = %#v", sessions)
	}
	if remote.listToken != "Bearer access-1" {
		t.Fatalf("ListSessions() authorization = %q", remote.listToken)
	}

	if err := service.RevokeSession("9"); err != nil {
		t.Fatalf("RevokeSession() error = %v", err)
	}
	if remote.revokeToken != "Bearer access-1" || remote.revokeSessionID != "9" {
		t.Fatalf("RevokeSession() authorization = %q, session = %q", remote.revokeToken, remote.revokeSessionID)
	}

	session, err := service.RevokeOtherSessions()
	if err != nil {
		t.Fatalf("RevokeOtherSessions() error = %v", err)
	}
	if session == nil || session.User.Username != "alice" || remote.revokeOthersToken != "Bearer access-1" {
		t.Fatalf("RevokeOtherSessions() session = %#v, remote = %#v", session, remote)
	}
	if tokens.tokens[session.ServerURL] != "refresh-3" {
		t.Fatalf("stored refresh token = %q", tokens.tokens[session.ServerURL])
	}
	accessToken, err := service.AccessToken(context.Background())
	if err != nil || accessToken != "access-3" {
		t.Fatalf("AccessToken() = %q, %v", accessToken, err)
	}
}

func TestAuthServiceBlocksDeviceManagementForEnvironmentSessions(t *testing.T) {
	service := newTestAuthService(newMemoryRefreshTokenStore(), &testDesktopAuthService{t: t, now: time.Now()})
	service.serverConfig = config.ServerConfig{URL: "https://sync.example.com", AccessToken: "environment-token"}
	if err := service.RevokeSession("9"); err == nil {
		t.Fatal("RevokeSession() expected error for environment session")
	}
	if _, err := service.RevokeOtherSessions(); err == nil {
		t.Fatal("RevokeOtherSessions() expected error for environment session")
	}
}

func TestNormalizeServerURLRejectsUnsupportedScheme(t *testing.T) {
	if _, err := normalizeServerURL("file:///tmp/server"); err == nil {
		t.Fatal("expected file URL to be rejected")
	}
	if normalized, err := normalizeServerURL(" https://sync.example.com/ "); err != nil || normalized != "https://sync.example.com" {
		t.Fatalf("normalizeServerURL() = %q, %v", normalized, err)
	}
}

func TestAuthServiceCheckServerStatusReportsOnline(t *testing.T) {
	remote := &testDesktopAuthService{t: t, now: time.Now()}
	service := newTestAuthService(newMemoryRefreshTokenStore(), remote)
	service.serverURL = config.DefaultServerURL
	service.accessToken = "access-token"
	service.refreshToken = "refresh-1"
	service.accessTokenExpiresAt = time.Now().Add(time.Hour)
	service.user = &AuthUser{Username: "alice"}
	setTestPingClient(service, &testDesktopPingService{response: &desktopv1.PingResponse{
		ServiceName:   "syncnest-desktop",
		ServerVersion: "1.2.3",
	}})

	status := service.CheckServerStatus()
	if status.State != "online" || status.ServerVersion != "1.2.3" || status.Message != "" {
		t.Fatalf("CheckServerStatus() = %#v", status)
	}
	if status.CheckedAt == "" || status.LatencyMS < 0 {
		t.Fatalf("CheckServerStatus() metadata = %#v", status)
	}
}

func TestAuthServiceCheckServerStatusReportsUnauthenticatedWithoutSession(t *testing.T) {
	service := newTestAuthService(newMemoryRefreshTokenStore(), &testDesktopAuthService{t: t, now: time.Now()})

	status := service.CheckServerStatus()
	if status.State != "unauthenticated" || status.Message != "登录已过期，请重新登录" {
		t.Fatalf("CheckServerStatus() = %#v", status)
	}
}

func TestAuthServiceCheckServerStatusDoesNotClearSessionOnFailure(t *testing.T) {
	service := newTestAuthService(newMemoryRefreshTokenStore(), &testDesktopAuthService{t: t, now: time.Now()})
	service.serverURL = config.DefaultServerURL
	service.accessToken = "access-token"
	service.refreshToken = "refresh-token"
	service.accessTokenExpiresAt = time.Now().Add(time.Hour)
	service.user = &AuthUser{Username: "alice"}
	setTestPingClient(service, &testDesktopPingService{err: connect.NewError(connect.CodeUnavailable, "offline")})

	status := service.CheckServerStatus()
	if status.State != "offline" || status.Message != "无法连接 SyncNest Server" {
		t.Fatalf("CheckServerStatus() = %#v", status)
	}
	if service.serverURL != config.DefaultServerURL || service.accessToken != "access-token" || service.refreshToken != "refresh-token" || service.user == nil {
		t.Fatalf("CheckServerStatus() changed session state: %#v", service)
	}
}

func TestAuthServiceCheckServerStatusReportsUnauthenticated(t *testing.T) {
	remote := &testDesktopAuthService{
		t:                t,
		now:              time.Now(),
		currentUserError: connect.NewError(connect.CodeUnauthenticated, "expired token"),
	}
	tokens := newMemoryRefreshTokenStore()
	tokens.tokens[config.DefaultServerURL] = "invalid-refresh-token"
	service := newTestAuthService(tokens, remote)
	service.serverURL = config.DefaultServerURL
	service.accessToken = "expired-access-token"
	service.refreshToken = "invalid-refresh-token"
	service.accessTokenExpiresAt = time.Now().Add(time.Hour)
	service.user = &AuthUser{Username: "alice"}
	setTestPingClient(service, &testDesktopPingService{response: &desktopv1.PingResponse{
		ServiceName: "syncnest-desktop",
	}})

	status := service.CheckServerStatus()
	if status.State != "unauthenticated" || status.Message != "登录已过期，请重新登录" {
		t.Fatalf("CheckServerStatus() = %#v", status)
	}
	if service.serverURL != "" || service.accessToken != "" || service.refreshToken != "" || service.user != nil {
		t.Fatalf("CheckServerStatus() did not clear expired session: %#v", service)
	}
}

func newTestAuthService(tokens refreshTokenStore, remote desktopv1.DesktopAuthServiceHandler) *AuthService {
	dispatcher := connect.NewServer()
	desktopv1.RegisterDesktopAuthServiceHandler(dispatcher, remote)
	transport := connectinprocess.New(dispatcher)
	return newAuthService(tokens, func(string) desktopv1.DesktopAuthServiceClient {
		return desktopv1.NewDesktopAuthServiceClient(connect.NewClient(transport))
	}, nil)
}

func setTestPingClient(service *AuthService, remote desktopv1.DesktopServiceHandler) {
	dispatcher := connect.NewServer()
	desktopv1.RegisterDesktopServiceHandler(dispatcher, remote)
	transport := connectinprocess.New(dispatcher)
	service.newPingClient = func(string) desktopv1.DesktopServiceClient {
		return desktopv1.NewDesktopServiceClient(connect.NewClient(transport))
	}
}
