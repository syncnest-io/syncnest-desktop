package auth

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
