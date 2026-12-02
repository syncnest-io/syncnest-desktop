package services

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectinprocess"
	syncnestv1 "github.com/syncnest-io/syncnest-desktop/pkg/proto/syncnest/v1"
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
	syncnestv1.UnimplementedDesktopAuthServiceHandler
	t            *testing.T
	now          time.Time
	refreshCalls int
	currentToken string
	logoutToken  string
	invalidLogin bool
}

func (s *testDesktopAuthService) Login(_ context.Context, request *syncnestv1.DesktopAuthServiceLoginRequest) (*syncnestv1.DesktopAuthServiceLoginResponse, error) {
	if s.invalidLogin || request.GetUsername() != "alice" || request.GetPassword() != "secret" {
		return nil, connect.NewError(connect.CodeUnauthenticated, "invalid credentials")
	}
	return &syncnestv1.DesktopAuthServiceLoginResponse{
		User:                  testAuthUser(),
		AccessToken:           "access-1",
		RefreshToken:          "refresh-1",
		AccessTokenExpiresAt:  timestamppb.New(s.now.Add(time.Hour)),
		RefreshTokenExpiresAt: timestamppb.New(s.now.Add(24 * time.Hour)),
	}, nil
}

func (s *testDesktopAuthService) RefreshToken(_ context.Context, request *syncnestv1.DesktopAuthServiceRefreshTokenRequest) (*syncnestv1.DesktopAuthServiceRefreshTokenResponse, error) {
	if request.GetRefreshToken() != "refresh-1" {
		return nil, connect.NewError(connect.CodeUnauthenticated, "invalid refresh token")
	}
	s.refreshCalls++
	return &syncnestv1.DesktopAuthServiceRefreshTokenResponse{
		AccessToken:           "access-2",
		RefreshToken:          "refresh-2",
		AccessTokenExpiresAt:  timestamppb.New(s.now.Add(2 * time.Hour)),
		RefreshTokenExpiresAt: timestamppb.New(s.now.Add(48 * time.Hour)),
	}, nil
}

func (s *testDesktopAuthService) GetCurrentUser(ctx context.Context, _ *syncnestv1.DesktopAuthServiceGetCurrentUserRequest) (*syncnestv1.DesktopAuthServiceGetCurrentUserResponse, error) {
	callInfo, ok := connect.CallInfoForServerContext(ctx)
	if !ok {
		s.t.Fatal("GetCurrentUser() missing call info")
	}
	s.currentToken = callInfo.RequestHeader().Get("Authorization")
	return &syncnestv1.DesktopAuthServiceGetCurrentUserResponse{User: testAuthUser()}, nil
}

func (s *testDesktopAuthService) Logout(_ context.Context, request *syncnestv1.DesktopAuthServiceLogoutRequest) (*syncnestv1.DesktopAuthServiceLogoutResponse, error) {
	s.logoutToken = request.GetRefreshToken()
	return &syncnestv1.DesktopAuthServiceLogoutResponse{}, nil
}

func testAuthUser() *syncnestv1.DesktopUser {
	return &syncnestv1.DesktopUser{Id: "7", Username: "alice", DisplayName: "Alice", Role: "user"}
}

func TestAuthServiceLoginStoresRefreshTokenAndKeepsAccessTokenInMemory(t *testing.T) {
	t.Setenv(accessTokenEnv, "")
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

func TestAuthServiceRestoresAndRotatesSavedSession(t *testing.T) {
	t.Setenv(accessTokenEnv, "")
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	remote := &testDesktopAuthService{t: t, now: now}
	tokens := newMemoryRefreshTokenStore()
	tokens.tokens[defaultServerURL] = "refresh-1"
	service := newTestAuthService(tokens, remote)
	service.now = func() time.Time { return now }

	session, err := service.RestoreSession(defaultServerURL)
	if err != nil {
		t.Fatalf("RestoreSession() error = %v", err)
	}
	if session == nil || session.User.DisplayName != "Alice" {
		t.Fatalf("RestoreSession() session = %#v", session)
	}
	if tokens.tokens[defaultServerURL] != "refresh-2" || remote.refreshCalls != 1 {
		t.Fatalf("rotated token = %q, calls = %d", tokens.tokens[defaultServerURL], remote.refreshCalls)
	}
	if remote.currentToken != "Bearer access-2" {
		t.Fatalf("current user authorization = %q", remote.currentToken)
	}
}

func TestAuthServiceReturnsNilWhenNoSessionIsSaved(t *testing.T) {
	t.Setenv(accessTokenEnv, "")
	remote := &testDesktopAuthService{t: t, now: time.Now()}
	service := newTestAuthService(newMemoryRefreshTokenStore(), remote)
	session, err := service.RestoreSession(defaultServerURL)
	if err != nil || session != nil {
		t.Fatalf("RestoreSession() = %#v, %v", session, err)
	}
}

func TestAuthServiceMapsInvalidCredentials(t *testing.T) {
	t.Setenv(accessTokenEnv, "")
	remote := &testDesktopAuthService{t: t, now: time.Now(), invalidLogin: true}
	service := newTestAuthService(newMemoryRefreshTokenStore(), remote)
	_, err := service.Login(defaultServerURL, "alice", "wrong")
	if err == nil || err.Error() != "用户名或密码错误，或者登录已过期" {
		t.Fatalf("Login() error = %v", err)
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

func newTestAuthService(tokens refreshTokenStore, remote syncnestv1.DesktopAuthServiceHandler) *AuthService {
	dispatcher := connect.NewServer()
	syncnestv1.RegisterDesktopAuthServiceHandler(dispatcher, remote)
	transport := connectinprocess.New(dispatcher)
	return newAuthService(tokens, func(string) syncnestv1.DesktopAuthServiceClient {
		return syncnestv1.NewDesktopAuthServiceClient(connect.NewClient(transport))
	})
}
