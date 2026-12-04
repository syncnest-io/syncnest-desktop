package model

// ServerStatus reports whether the configured SyncNest desktop RPC service is reachable.
type ServerStatus struct {
	State         string `json:"state"`
	ServerVersion string `json:"serverVersion"`
	LatencyMS     int64  `json:"latencyMs"`
	CheckedAt     string `json:"checkedAt"`
	Message       string `json:"message"`
}
