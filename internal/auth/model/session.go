package model

// Session describes the active server session without exposing its tokens.
type Session struct {
	User                 User   `json:"user"`
	ServerURL            string `json:"serverUrl"`
	ManagedByEnvironment bool   `json:"managedByEnvironment"`
}
