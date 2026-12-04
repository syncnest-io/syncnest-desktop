package update

import "context"

// Version is overridden at build time for release builds.
var Version = "0.1.0"

type DAO interface {
	CurrentVersion() string
	State() string
	Check(ctx context.Context) (latestVersion string, available bool, err error)
	Install(ctx context.Context) error
	Restart(ctx context.Context) error
}
