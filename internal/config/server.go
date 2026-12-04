package config

import (
	"os"
	"strings"
)

const (
	serverURLEnv     = "SYNCNEST_SERVER_URL"
	accessTokenEnv   = "SYNCNEST_ACCESS_TOKEN"
	DefaultServerURL = "http://127.0.0.1:8081"
)

type ServerConfig struct {
	URL         string
	AccessToken string
}

func serverConfigFromEnvironment() ServerConfig {
	return ServerConfig{
		URL:         strings.TrimSpace(os.Getenv(serverURLEnv)),
		AccessToken: strings.TrimSpace(os.Getenv(accessTokenEnv)),
	}
}
