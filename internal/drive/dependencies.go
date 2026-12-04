package drive

import (
	"context"
)

type StoreConfig struct {
	DatabasePath     string
	LegacyConfigPath string
}

type Credentials interface {
	ServerURL() string
	AccessToken(ctx context.Context) (string, error)
	ForceRefresh(ctx context.Context) (string, error)
}
