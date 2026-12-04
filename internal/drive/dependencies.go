package drive

import (
	"context"
)

type Credentials interface {
	ServerURL() string
	AccessToken(ctx context.Context) (string, error)
	ForceRefresh(ctx context.Context) (string, error)
}
