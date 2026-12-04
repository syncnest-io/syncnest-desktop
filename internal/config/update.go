package config

import (
	"os"
	"strings"
	"time"
)

const githubTokenEnv = "GITHUB_TOKEN"

type UpdateConfig struct {
	Repository    string
	Token         string
	ChecksumAsset string
	CheckInterval time.Duration
}

func updateConfigFromEnvironment() UpdateConfig {
	return UpdateConfig{
		Repository:    "syncnest-io/syncnest-desktop",
		Token:         strings.TrimSpace(os.Getenv(githubTokenEnv)),
		ChecksumAsset: "SHA256SUMS",
		CheckInterval: 6 * time.Hour,
	}
}
