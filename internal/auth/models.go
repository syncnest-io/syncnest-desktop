package auth

import "time"

// AuthUser is the signed-in SyncNest user displayed by the desktop app.
type AuthUser struct {
	ID          string
	Username    string
	DisplayName string
	Role        string
}

// AuthSession describes the active server session without exposing its tokens.
type AuthSession struct {
	User                 AuthUser
	ServerURL            string
	ManagedByEnvironment bool
}

// ServerStatus reports whether the configured SyncNest desktop RPC service is reachable.
type ServerStatus struct {
	State         string
	ServerVersion string
	LatencyMS     int64
	CheckedAt     string
	Message       string
}

// DeviceSession describes a signed-in device session for the current user.
type DeviceSession struct {
	ID         string
	DeviceName string
	Platform   string
	AppVersion string
	CreatedAt  time.Time
	LastSeenAt time.Time
	ExpiresAt  time.Time
	Current    bool
}
