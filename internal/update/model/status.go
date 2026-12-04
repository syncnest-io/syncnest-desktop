package model

type Status struct {
	CurrentVersion  string `json:"currentVersion"`
	LatestVersion   string `json:"latestVersion"`
	State           string `json:"state"`
	Automatic       bool   `json:"automatic"`
	UpdateAvailable bool   `json:"updateAvailable"`
}
