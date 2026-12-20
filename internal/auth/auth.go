package auth

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/samber/do/v2"
	"github.com/syncnest-io/syncnest-desktop/internal/config"
	devicecrypto "github.com/syncnest-io/syncnest-desktop/internal/crypto"
	"github.com/syncnest-io/syncnest-desktop/internal/update"
	desktopv1 "github.com/syncnest-io/syncnest-desktop/pkg/proto/syncnest/desktop/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	serverRequestTimeout = 15 * time.Second
	serverPingTimeout    = 4 * time.Second
	tokenRefreshLeadTime = 30 * time.Second
)

var (
	errNotAuthenticated  = errors.New("尚未登录 SyncNest Server")
	errSessionExpired    = errors.New("登录已过期，请重新登录")
	errServerUnavailable = errors.New("无法连接 SyncNest Server")
)

type desktopAuthClientFactory func(baseURL string) desktopv1.DesktopAuthServiceClient
type desktopPingClientFactory func(baseURL string) desktopv1.DesktopServiceClient

// AuthService owns desktop authentication state and refresh-token persistence.
type AuthService struct {
	mu                    sync.Mutex
	tokens                refreshTokenStore
	newClient             desktopAuthClientFactory
	newPingClient         desktopPingClientFactory
	serverConfig          config.ServerConfig
	now                   func() time.Time
	serverURL             string
	accessToken           string
	refreshToken          string
	accessTokenExpiresAt  time.Time
	refreshTokenExpiresAt time.Time
	user                  *AuthUser
	deviceKeys            *devicecrypto.KeyPair
}

func New(i do.Injector) (*AuthService, error) {
	serverConfig, err := do.Invoke[config.ServerConfig](i)
	if err != nil {
		return nil, err
	}
	appConfig, err := do.Invoke[config.AppConfig](i)
	if err != nil {
		return nil, err
	}
	httpClient := &http.Client{Timeout: serverRequestTimeout}
	service := newAuthService(
		keyringRefreshTokenStore{service: appConfig.ProductIdentifier},
		func(baseURL string) desktopv1.DesktopAuthServiceClient {
			transport := connecthttp.NewTransport(httpClient, baseURL)
			return desktopv1.NewDesktopAuthServiceClient(connect.NewClient(transport))
		},
		func(baseURL string) desktopv1.DesktopServiceClient {
			transport := connecthttp.NewTransport(httpClient, baseURL)
			return desktopv1.NewDesktopServiceClient(connect.NewClient(transport))
		},
	)
	service.serverConfig = serverConfig
	return service, nil
}

func Init(i do.Injector) {
	do.Provide(i, New)
}

func newAuthService(
	tokens refreshTokenStore,
	newClient desktopAuthClientFactory,
	newPingClient desktopPingClientFactory,
) *AuthService {
	return &AuthService{
		tokens:        tokens,
		newClient:     newClient,
		newPingClient: newPingClient,
		now:           time.Now,
	}
}

// CheckServerStatus probes the desktop RPC endpoint and verifies the active session.
func (s *AuthService) CheckServerStatus() ServerStatus {
	checkedAt := time.Now().UTC()
	status := ServerStatus{
		State:     "offline",
		CheckedAt: checkedAt.Format(time.RFC3339),
	}
	serverURL := s.ServerURL()
	if serverURL == "" {
		status.State = "unauthenticated"
		status.Message = "登录已过期，请重新登录"
		return status
	}
	if s.newPingClient == nil {
		status.Message = "未配置 SyncNest Server"
		return status
	}

	ctx, cancel := context.WithTimeout(context.Background(), serverPingTimeout)
	defer cancel()
	startedAt := time.Now()
	accessToken, err := s.AccessToken(ctx)
	if err != nil {
		setServerStatusError(&status, err)
		return status
	}

	ping := func(token string) (*desktopv1.PingResponse, error) {
		requestContext, callInfo := connect.NewClientContext(ctx)
		callInfo.RequestHeader().Set("Authorization", "Bearer "+token)
		return s.newPingClient(serverURL).Ping(requestContext, &desktopv1.PingRequest{})
	}
	response, err := ping(accessToken)
	if connect.CodeOf(err) == connect.CodeUnauthenticated {
		accessToken, err = s.ForceRefresh(ctx)
		if err == nil {
			response, err = ping(accessToken)
		}
	}
	status.LatencyMS = time.Since(startedAt).Milliseconds()
	if err != nil {
		setServerStatusError(&status, err)
		return status
	}
	if response.GetServiceName() != "syncnest-desktop" {
		status.Message = "服务器响应无效"
		return status
	}

	_, err = currentDesktopUser(ctx, s.newClient(serverURL), accessToken)
	if connect.CodeOf(err) == connect.CodeUnauthenticated {
		accessToken, err = s.ForceRefresh(ctx)
		if err == nil {
			_, err = currentDesktopUser(ctx, s.newClient(serverURL), accessToken)
		}
	}
	status.LatencyMS = time.Since(startedAt).Milliseconds()
	if err != nil {
		setServerStatusError(&status, err)
		return status
	}

	status.State = "online"
	status.ServerVersion = response.GetServerVersion()
	return status
}

// Login authenticates the user and stores only the refresh token in the OS keyring.
func (s *AuthService) Login(serverURL, username, password string) (*AuthSession, error) {
	normalizedURL, err := normalizeServerURL(serverURL)
	if err != nil {
		return nil, err
	}
	username = strings.TrimSpace(username)
	if username == "" || password == "" {
		return nil, errors.New("请输入用户名和密码")
	}

	ctx, cancel := context.WithTimeout(context.Background(), serverRequestTimeout)
	defer cancel()
	deviceKeys, err := devicecrypto.LoadOrCreate(normalizedURL)
	if err != nil {
		return nil, err
	}
	deviceName, platform, appVersion := loginDeviceMetadata()
	response, err := s.newClient(normalizedURL).Login(ctx, &desktopv1.DesktopAuthServiceLoginRequest{
		Username:                  username,
		Password:                  password,
		DeviceName:                deviceName,
		Platform:                  platform,
		AppVersion:                appVersion,
		DeviceEncryptionPublicKey: deviceKeys.EncryptionPublicKey(),
		DeviceSigningPublicKey:    deviceKeys.SigningPublicKey(),
	})
	if err != nil {
		return nil, desktopAuthError(err, "登录失败")
	}
	user := authUserFromProto(response.GetUser())
	if user == nil {
		return nil, errors.New("服务器未返回登录用户")
	}
	tokens, err := tokenStateFromLogin(response)
	if err != nil {
		return nil, err
	}
	if err := s.tokens.Set(normalizedURL, tokens.refreshToken); err != nil {
		return nil, errors.New("无法将登录信息保存到系统安全存储")
	}

	s.mu.Lock()
	s.applyTokenStateLocked(normalizedURL, tokens)
	s.user = user
	s.deviceKeys = deviceKeys
	session := s.sessionLocked(false)
	s.mu.Unlock()
	return session, nil
}

// RestoreSession rotates a saved refresh token and restores the current user.
// A nil session means this server has no saved login.
func (s *AuthService) RestoreSession(serverURL string) (*AuthSession, error) {
	if session, err := s.environmentSession(serverURL); session != nil || err != nil {
		return session, err
	}
	normalizedURL, err := normalizeServerURL(serverURL)
	if err != nil {
		return nil, err
	}
	refreshToken, err := s.tokens.Get(normalizedURL)
	if errors.Is(err, errSecretNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, errors.New("无法读取系统安全存储中的登录信息")
	}
	deviceKeys, err := devicecrypto.LoadOrCreate(normalizedURL)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), serverRequestTimeout)
	defer cancel()
	client := s.newClient(normalizedURL)
	response, err := client.RefreshToken(ctx, &desktopv1.DesktopAuthServiceRefreshTokenRequest{RefreshToken: refreshToken})
	if err != nil {
		if connect.CodeOf(err) == connect.CodeUnauthenticated {
			_ = s.tokens.Delete(normalizedURL)
			return nil, errSessionExpired
		}
		return nil, desktopAuthError(err, "恢复登录失败")
	}
	tokens, err := tokenStateFromRefresh(response)
	if err != nil {
		return nil, err
	}
	if err := s.tokens.Set(normalizedURL, tokens.refreshToken); err != nil {
		return nil, errors.New("无法更新系统安全存储中的登录信息")
	}
	user, err := currentDesktopUser(ctx, client, tokens.accessToken)
	if err != nil {
		return nil, desktopAuthError(err, "读取登录用户失败")
	}

	s.mu.Lock()
	s.applyTokenStateLocked(normalizedURL, tokens)
	s.user = user
	s.deviceKeys = deviceKeys
	session := s.sessionLocked(false)
	s.mu.Unlock()
	return session, nil
}

// Logout revokes the remote refresh token when possible and always clears local credentials.
func (s *AuthService) Logout() error {
	s.mu.Lock()
	serverURL := s.serverURL
	refreshToken := s.refreshToken
	s.clearLocked()
	s.mu.Unlock()

	if s.serverConfig.AccessToken != "" {
		return nil
	}
	if serverURL == "" {
		return nil
	}
	if err := s.tokens.Delete(serverURL); err != nil {
		return errors.New("无法从系统安全存储删除登录信息")
	}
	if refreshToken != "" {
		ctx, cancel := context.WithTimeout(context.Background(), serverRequestTimeout)
		defer cancel()
		_, _ = s.newClient(serverURL).Logout(ctx, &desktopv1.DesktopAuthServiceLogoutRequest{RefreshToken: refreshToken})
	}
	return nil
}

// ChangePassword verifies the current password and replaces every active server session,
// including the desktop session held in memory and the refresh token in the OS keyring.
func (s *AuthService) ChangePassword(currentPassword, newPassword string) (*AuthSession, error) {
	if s.serverConfig.AccessToken != "" {
		return nil, errors.New("环境变量托管的会话不能修改密码")
	}
	if currentPassword == "" || newPassword == "" {
		return nil, errors.New("请输入当前密码和新密码")
	}
	if currentPassword == newPassword {
		return nil, errors.New("新密码不能与当前密码相同")
	}

	ctx, cancel := context.WithTimeout(context.Background(), serverRequestTimeout)
	defer cancel()
	accessToken, err := s.AccessToken(ctx)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	serverURL := s.serverURL
	s.mu.Unlock()
	if serverURL == "" {
		return nil, errNotAuthenticated
	}

	requestContext, callInfo := connect.NewClientContext(ctx)
	callInfo.RequestHeader().Set("Authorization", "Bearer "+accessToken)
	response, err := s.newClient(serverURL).ChangePassword(requestContext, &desktopv1.DesktopAuthServiceChangePasswordRequest{
		CurrentPassword: currentPassword,
		NewPassword:     newPassword,
	})
	if err != nil {
		return nil, changePasswordError(err)
	}
	user := authUserFromProto(response.GetUser())
	if user == nil {
		return nil, errors.New("服务器未返回登录用户")
	}
	tokens, err := tokenStateFromChangePassword(response)
	if err != nil {
		return nil, err
	}

	s.mu.Lock()
	s.applyTokenStateLocked(serverURL, tokens)
	s.user = user
	session := s.sessionLocked(false)
	s.mu.Unlock()
	if err := s.tokens.Set(serverURL, tokens.refreshToken); err != nil {
		return nil, errors.New("密码已修改，但无法将新的登录信息保存到系统安全存储")
	}
	return session, nil
}

// ListSessions returns every active device session for the signed-in user.
func (s *AuthService) ListSessions() ([]DeviceSession, error) {
	ctx, cancel := context.WithTimeout(context.Background(), serverRequestTimeout)
	defer cancel()
	serverURL, accessToken, err := s.sessionRequestCredentials(ctx)
	if err != nil {
		return nil, err
	}

	list := func(token string) ([]*desktopv1.DesktopSession, error) {
		requestContext, callInfo := connect.NewClientContext(ctx)
		callInfo.RequestHeader().Set("Authorization", "Bearer "+token)
		response, err := s.newClient(serverURL).ListSessions(requestContext, &desktopv1.DesktopAuthServiceListSessionsRequest{})
		if err != nil {
			return nil, err
		}
		return response.GetSessions(), nil
	}
	sessions, err := list(accessToken)
	if connect.CodeOf(err) == connect.CodeUnauthenticated {
		refreshedToken, refreshErr := s.ForceRefresh(ctx)
		if refreshErr != nil {
			return nil, refreshErr
		}
		sessions, err = list(refreshedToken)
	}
	if err != nil {
		return nil, sessionManagementError(err, "读取设备会话失败")
	}

	result := make([]DeviceSession, 0, len(sessions))
	for _, session := range sessions {
		if session == nil {
			continue
		}
		result = append(result, deviceSessionFromProto(session))
	}
	return result, nil
}

// RevokeSession signs out a single device session by its server-side identifier.
func (s *AuthService) RevokeSession(sessionID string) error {
	if s.serverConfig.AccessToken != "" {
		return errors.New("环境变量托管的会话不能管理设备会话")
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return errors.New("设备会话标识无效")
	}
	ctx, cancel := context.WithTimeout(context.Background(), serverRequestTimeout)
	defer cancel()
	serverURL, accessToken, err := s.sessionRequestCredentials(ctx)
	if err != nil {
		return err
	}

	revoke := func(token string) error {
		requestContext, callInfo := connect.NewClientContext(ctx)
		callInfo.RequestHeader().Set("Authorization", "Bearer "+token)
		_, err := s.newClient(serverURL).RevokeSession(requestContext, &desktopv1.DesktopAuthServiceRevokeSessionRequest{SessionId: sessionID})
		return err
	}
	err = revoke(accessToken)
	if connect.CodeOf(err) == connect.CodeUnauthenticated {
		refreshedToken, refreshErr := s.ForceRefresh(ctx)
		if refreshErr != nil {
			return refreshErr
		}
		err = revoke(refreshedToken)
	}
	if err != nil {
		return sessionManagementError(err, "退出设备失败")
	}
	return nil
}

// RevokeOtherSessions signs out every device except this one. The server rotates the
// current credentials, so the replacement refresh token is persisted locally.
func (s *AuthService) RevokeOtherSessions() (*AuthSession, error) {
	if s.serverConfig.AccessToken != "" {
		return nil, errors.New("环境变量托管的会话不能管理设备会话")
	}
	ctx, cancel := context.WithTimeout(context.Background(), serverRequestTimeout)
	defer cancel()
	serverURL, accessToken, err := s.sessionRequestCredentials(ctx)
	if err != nil {
		return nil, err
	}

	revoke := func(token string) (*desktopv1.DesktopAuthServiceRevokeOtherSessionsResponse, error) {
		requestContext, callInfo := connect.NewClientContext(ctx)
		callInfo.RequestHeader().Set("Authorization", "Bearer "+token)
		return s.newClient(serverURL).RevokeOtherSessions(requestContext, &desktopv1.DesktopAuthServiceRevokeOtherSessionsRequest{})
	}
	response, err := revoke(accessToken)
	if connect.CodeOf(err) == connect.CodeUnauthenticated {
		refreshedToken, refreshErr := s.ForceRefresh(ctx)
		if refreshErr != nil {
			return nil, refreshErr
		}
		response, err = revoke(refreshedToken)
	}
	if err != nil {
		return nil, sessionManagementError(err, "退出其他设备失败")
	}
	tokens, err := validatedTokenState(
		response.GetAccessToken(),
		response.GetRefreshToken(),
		response.GetAccessTokenExpiresAt(),
		response.GetRefreshTokenExpiresAt(),
	)
	if err != nil {
		return nil, err
	}

	s.mu.Lock()
	s.applyTokenStateLocked(serverURL, tokens)
	session := s.sessionLocked(false)
	s.mu.Unlock()
	if err := s.tokens.Set(serverURL, tokens.refreshToken); err != nil {
		return nil, errors.New("其他设备已退出，但无法将新的登录信息保存到系统安全存储")
	}
	return session, nil
}

func (s *AuthService) sessionRequestCredentials(ctx context.Context) (string, string, error) {
	serverURL := s.ServerURL()
	if serverURL == "" {
		return "", "", errNotAuthenticated
	}
	accessToken, err := s.AccessToken(ctx)
	if err != nil {
		return "", "", err
	}
	return serverURL, accessToken, nil
}

func deviceSessionFromProto(session *desktopv1.DesktopSession) DeviceSession {
	return DeviceSession{
		ID:         session.GetId(),
		DeviceName: session.GetDeviceName(),
		Platform:   session.GetPlatform(),
		AppVersion: session.GetAppVersion(),
		CreatedAt:  timestampTime(session.GetCreatedAt()),
		LastSeenAt: timestampTime(session.GetLastSeenAt()),
		ExpiresAt:  timestampTime(session.GetExpiresAt()),
		Current:    session.GetCurrent(),
	}
}

func timestampTime(value *timestamppb.Timestamp) time.Time {
	if value == nil || value.CheckValid() != nil {
		return time.Time{}
	}
	return value.AsTime()
}

func loginDeviceMetadata() (string, string, string) {
	deviceName, err := os.Hostname()
	deviceName = strings.TrimSpace(deviceName)
	if err != nil || deviceName == "" {
		deviceName = "SyncNest Desktop"
	}
	platform := runtime.GOOS
	if platform == "" {
		platform = "unknown"
	}
	return deviceName, platform, update.Version
}

func sessionManagementError(err error, fallback string) error {
	switch connect.CodeOf(err) {
	case connect.CodeUnauthenticated:
		return errSessionExpired
	case connect.CodeUnimplemented:
		return errors.New("当前服务器版本不支持设备会话管理")
	case connect.CodeUnavailable, connect.CodeDeadlineExceeded:
		return errServerUnavailable
	default:
		return errors.New(fallback)
	}
}

func (s *AuthService) ServerURL() string {
	if s.serverConfig.AccessToken != "" {
		serverURL, err := normalizeServerURL(s.serverConfig.URL)
		if err == nil {
			return serverURL
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.serverURL
}

func (s *AuthService) AccessToken(ctx context.Context) (string, error) {
	if s.serverConfig.AccessToken != "" {
		return s.serverConfig.AccessToken, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.accessToken == "" || s.refreshToken == "" || s.serverURL == "" {
		return "", errNotAuthenticated
	}
	if s.now().Add(tokenRefreshLeadTime).Before(s.accessTokenExpiresAt) {
		return s.accessToken, nil
	}
	if err := s.refreshLocked(ctx); err != nil {
		return "", err
	}
	return s.accessToken, nil
}

func (s *AuthService) ForceRefresh(ctx context.Context) (string, error) {
	if s.serverConfig.AccessToken != "" {
		return s.serverConfig.AccessToken, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.refreshToken == "" || s.serverURL == "" {
		return "", errNotAuthenticated
	}
	if err := s.refreshLocked(ctx); err != nil {
		return "", err
	}
	return s.accessToken, nil
}

func (s *AuthService) refreshLocked(ctx context.Context) error {
	requestContext, cancel := context.WithTimeout(ctx, serverRequestTimeout)
	defer cancel()
	response, err := s.newClient(s.serverURL).RefreshToken(requestContext, &desktopv1.DesktopAuthServiceRefreshTokenRequest{
		RefreshToken: s.refreshToken,
	})
	if err != nil {
		if connect.CodeOf(err) == connect.CodeUnauthenticated {
			_ = s.tokens.Delete(s.serverURL)
			s.clearLocked()
			return errSessionExpired
		}
		return desktopAuthError(err, "刷新登录失败")
	}
	tokens, err := tokenStateFromRefresh(response)
	if err != nil {
		return err
	}
	if err := s.tokens.Set(s.serverURL, tokens.refreshToken); err != nil {
		return errors.New("无法更新系统安全存储中的登录信息")
	}
	s.applyTokenStateLocked(s.serverURL, tokens)
	return nil
}

func (s *AuthService) environmentSession(serverURL string) (*AuthSession, error) {
	token := s.serverConfig.AccessToken
	if token == "" {
		return nil, nil
	}
	configuredURL := s.serverConfig.URL
	if configuredURL == "" {
		configuredURL = serverURL
	}
	normalizedURL, err := normalizeServerURL(configuredURL)
	if err != nil {
		return nil, err
	}
	return &AuthSession{
		User: AuthUser{
			Username:    "environment-token",
			DisplayName: "开发环境令牌",
			Role:        "developer",
		},
		ServerURL:            normalizedURL,
		ManagedByEnvironment: true,
	}, nil
}

type tokenState struct {
	accessToken           string
	refreshToken          string
	accessTokenExpiresAt  time.Time
	refreshTokenExpiresAt time.Time
}

func tokenStateFromLogin(response *desktopv1.DesktopAuthServiceLoginResponse) (tokenState, error) {
	if response == nil {
		return tokenState{}, errors.New("服务器未返回登录信息")
	}
	return validatedTokenState(
		response.GetAccessToken(),
		response.GetRefreshToken(),
		response.GetAccessTokenExpiresAt(),
		response.GetRefreshTokenExpiresAt(),
	)
}

func tokenStateFromRefresh(response *desktopv1.DesktopAuthServiceRefreshTokenResponse) (tokenState, error) {
	if response == nil {
		return tokenState{}, errors.New("服务器未返回刷新后的登录信息")
	}
	return validatedTokenState(
		response.GetAccessToken(),
		response.GetRefreshToken(),
		response.GetAccessTokenExpiresAt(),
		response.GetRefreshTokenExpiresAt(),
	)
}

func tokenStateFromChangePassword(response *desktopv1.DesktopAuthServiceChangePasswordResponse) (tokenState, error) {
	if response == nil {
		return tokenState{}, errors.New("服务器未返回修改密码后的登录信息")
	}
	return validatedTokenState(
		response.GetAccessToken(),
		response.GetRefreshToken(),
		response.GetAccessTokenExpiresAt(),
		response.GetRefreshTokenExpiresAt(),
	)
}

func validatedTokenState(accessToken, refreshToken string, accessExpiresAt, refreshExpiresAt *timestamppb.Timestamp) (tokenState, error) {
	if accessToken == "" || refreshToken == "" || accessExpiresAt == nil || refreshExpiresAt == nil {
		return tokenState{}, errors.New("服务器返回的登录信息不完整")
	}
	if err := accessExpiresAt.CheckValid(); err != nil {
		return tokenState{}, errors.New("服务器返回的访问令牌有效期无效")
	}
	if err := refreshExpiresAt.CheckValid(); err != nil {
		return tokenState{}, errors.New("服务器返回的刷新令牌有效期无效")
	}
	return tokenState{
		accessToken:           accessToken,
		refreshToken:          refreshToken,
		accessTokenExpiresAt:  accessExpiresAt.AsTime(),
		refreshTokenExpiresAt: refreshExpiresAt.AsTime(),
	}, nil
}

func currentDesktopUser(ctx context.Context, client desktopv1.DesktopAuthServiceClient, accessToken string) (*AuthUser, error) {
	requestContext, callInfo := connect.NewClientContext(ctx)
	callInfo.RequestHeader().Set("Authorization", "Bearer "+accessToken)
	response, err := client.GetCurrentUser(requestContext, &desktopv1.DesktopAuthServiceGetCurrentUserRequest{})
	if err != nil {
		return nil, err
	}
	user := authUserFromProto(response.GetUser())
	if user == nil {
		return nil, errors.New("服务器未返回登录用户")
	}
	return user, nil
}

func authUserFromProto(user *desktopv1.DesktopUser) *AuthUser {
	if user == nil || user.GetUsername() == "" {
		return nil
	}
	return &AuthUser{
		ID:          user.GetId(),
		Username:    user.GetUsername(),
		DisplayName: user.GetDisplayName(),
		Role:        user.GetRole(),
	}
}

func (s *AuthService) applyTokenStateLocked(serverURL string, tokens tokenState) {
	s.serverURL = serverURL
	s.accessToken = tokens.accessToken
	s.refreshToken = tokens.refreshToken
	s.accessTokenExpiresAt = tokens.accessTokenExpiresAt
	s.refreshTokenExpiresAt = tokens.refreshTokenExpiresAt
}

func (s *AuthService) sessionLocked(managedByEnvironment bool) *AuthSession {
	if s.user == nil {
		return nil
	}
	return &AuthSession{User: *s.user, ServerURL: s.serverURL, ManagedByEnvironment: managedByEnvironment}
}

func (s *AuthService) clearLocked() {
	s.serverURL = ""
	s.accessToken = ""
	s.refreshToken = ""
	s.accessTokenExpiresAt = time.Time{}
	s.refreshTokenExpiresAt = time.Time{}
	s.user = nil
}

func normalizeServerURL(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		value = config.DefaultServerURL
	}
	parsed, err := url.ParseRequestURI(value)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", errors.New("服务器地址必须是有效的 HTTP 或 HTTPS 地址")
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/")
	parsed.RawQuery = ""
	parsed.Fragment = ""
	return strings.TrimRight(parsed.String(), "/"), nil
}

func desktopAuthError(err error, fallback string) error {
	switch connect.CodeOf(err) {
	case connect.CodeUnauthenticated:
		return errors.New("用户名或密码错误，或者登录已过期")
	case connect.CodeUnavailable, connect.CodeDeadlineExceeded:
		return errServerUnavailable
	default:
		return errors.New(fallback)
	}
}

func changePasswordError(err error) error {
	switch connect.CodeOf(err) {
	case connect.CodeUnauthenticated:
		return errors.New("当前密码不正确，或者登录已过期")
	case connect.CodeInvalidArgument:
		return errors.New("新密码无效")
	case connect.CodeUnimplemented:
		return errors.New("当前服务器版本不支持修改密码")
	case connect.CodeUnavailable, connect.CodeDeadlineExceeded:
		return errors.New("无法连接 SyncNest Server")
	default:
		return errors.New("修改密码失败")
	}
}

func serverStatusError(err error) string {
	switch connect.CodeOf(err) {
	case connect.CodeUnavailable, connect.CodeDeadlineExceeded, connect.CodeCanceled:
		return "无法连接 SyncNest Server"
	default:
		return "服务器响应异常"
	}
}

func setServerStatusError(status *ServerStatus, err error) {
	if errors.Is(err, errNotAuthenticated) || errors.Is(err, errSessionExpired) || connect.CodeOf(err) == connect.CodeUnauthenticated {
		status.State = "unauthenticated"
		status.Message = "登录已过期，请重新登录"
		return
	}
	if errors.Is(err, errServerUnavailable) {
		status.Message = errServerUnavailable.Error()
		return
	}
	status.Message = serverStatusError(err)
}
