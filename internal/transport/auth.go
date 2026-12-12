package transport

import (
	"github.com/samber/do/v2"
	"github.com/syncnest-io/syncnest-desktop/internal/auth"
)

// AuthService adapts authentication operations for Wails.
type AuthService struct {
	service *auth.AuthService
}

func NewAuthService(i do.Injector) (*AuthService, error) {
	service, err := do.Invoke[*auth.AuthService](i)
	if err != nil {
		return nil, err
	}
	return &AuthService{service: service}, nil
}

func (s *AuthService) CheckServerStatus() ServerStatus {
	return serverStatusFromModel(s.service.CheckServerStatus())
}

func (s *AuthService) Login(serverURL, username, password string) (*AuthSession, error) {
	session, err := s.service.Login(serverURL, username, password)
	if err != nil {
		return nil, err
	}
	return authSessionFromModel(session), nil
}

func (s *AuthService) RestoreSession(serverURL string) (*AuthSession, error) {
	session, err := s.service.RestoreSession(serverURL)
	if err != nil {
		return nil, err
	}
	return authSessionFromModel(session), nil
}

func (s *AuthService) ChangePassword(currentPassword, newPassword string) (*AuthSession, error) {
	session, err := s.service.ChangePassword(currentPassword, newPassword)
	if err != nil {
		return nil, err
	}
	return authSessionFromModel(session), nil
}

func (s *AuthService) ListDeviceSessions() ([]DeviceSession, error) {
	sessions, err := s.service.ListSessions()
	if err != nil {
		return nil, err
	}
	return deviceSessionsFromModel(sessions), nil
}

func (s *AuthService) RevokeDeviceSession(sessionID string) error {
	return s.service.RevokeSession(sessionID)
}

func (s *AuthService) RevokeOtherDeviceSessions() (*AuthSession, error) {
	session, err := s.service.RevokeOtherSessions()
	if err != nil {
		return nil, err
	}
	return authSessionFromModel(session), nil
}

func (s *AuthService) Logout() error {
	return s.service.Logout()
}
