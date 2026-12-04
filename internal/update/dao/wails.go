package dao

import (
	"context"
	"errors"
	"io"
	"os"
	"time"

	"github.com/samber/do/v2"
	"github.com/syncnest-io/syncnest-desktop/internal/update"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/updater"
	"github.com/wailsapp/wails/v3/pkg/updater/providers/github"
)

const (
	updateRepository = "syncnest-io/syncnest-desktop"
	updateInterval   = 6 * time.Hour
)

type wailsUpdaterDAO struct {
	app *application.App
}

func New(i do.Injector) (update.DAO, error) {
	app, err := do.Invoke[*application.App](i)
	if err != nil {
		return nil, err
	}
	provider, err := github.New(github.Config{
		Repository:    updateRepository,
		Token:         os.Getenv("GITHUB_TOKEN"),
		ChecksumAsset: "SHA256SUMS",
	})
	if err != nil {
		return nil, err
	}
	if err := app.Updater.Init(updater.Config{
		CurrentVersion: update.Version,
		Providers:      []updater.Provider{checksumRequiredProvider{Provider: provider}},
		CheckInterval:  updateInterval,
		Window: &updater.BuiltinWindow{Options: updater.WindowOptions{
			Title:       "SyncNest 软件更新",
			AlwaysOnTop: true,
		}},
	}); err != nil {
		return nil, err
	}
	return &wailsUpdaterDAO{app: app}, nil
}

func Init(i do.Injector) {
	do.Provide(i, New)
}

func (d *wailsUpdaterDAO) CurrentVersion() string { return d.app.Updater.CurrentVersion() }
func (d *wailsUpdaterDAO) State() string          { return string(d.app.Updater.State()) }

func (d *wailsUpdaterDAO) Check(ctx context.Context) (string, bool, error) {
	release, err := d.app.Updater.Check(ctx)
	if err != nil || release == nil {
		return "", false, err
	}
	return release.Version, true, nil
}

func (d *wailsUpdaterDAO) Install(ctx context.Context) error {
	return d.app.Updater.DownloadAndInstall(ctx)
}

func (d *wailsUpdaterDAO) Restart(ctx context.Context) error {
	return d.app.Updater.Restart(ctx)
}

type checksumRequiredProvider struct {
	updater.Provider
}

func (p checksumRequiredProvider) Check(ctx context.Context, request updater.CheckRequest) (*updater.Release, error) {
	release, err := p.Provider.Check(ctx, request)
	if err != nil || release == nil {
		return release, err
	}
	if release.Verification == nil || release.Verification.DigestAlgo != "sha256" || len(release.Verification.Digest) == 0 {
		return nil, errors.New("更新包缺少 SHA256SUMS 校验信息")
	}
	return release, nil
}

func (p checksumRequiredProvider) Download(
	ctx context.Context,
	release *updater.Release,
	destination io.Writer,
	onProgress func(written, total int64),
) error {
	return p.Provider.Download(ctx, release, destination, onProgress)
}
