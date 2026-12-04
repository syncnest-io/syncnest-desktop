package auth

// AuthUser is the signed-in SyncNest user displayed by the desktop app.
type AuthUser struct {
	ID          string `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
	Role        string `json:"role"`
}

// AuthSession describes the active server session without exposing its tokens.
type AuthSession struct {
	User                 AuthUser `json:"user"`
	ServerURL            string   `json:"serverUrl"`
	ManagedByEnvironment bool     `json:"managedByEnvironment"`
}

// ServerStatus reports whether the configured SyncNest desktop RPC service is reachable.
type ServerStatus struct {
	State         string `json:"state"`
	ServerVersion string `json:"serverVersion"`
	LatencyMS     int64  `json:"latencyMs"`
	CheckedAt     string `json:"checkedAt"`
	Message       string `json:"message"`
}
