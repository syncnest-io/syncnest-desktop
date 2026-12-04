package update

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/samber/do/v2"
	"github.com/syncnest-io/syncnest-desktop/internal/config"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/updater"
	"github.com/wailsapp/wails/v3/pkg/updater/providers/github"
)

// Version is overridden at build time for release builds.
var Version = "0.1.0"

type UpdateStatus struct {
	CurrentVersion  string `json:"currentVersion"`
	LatestVersion   string `json:"latestVersion"`
	State           string `json:"state"`
	Automatic       bool   `json:"automatic"`
	UpdateAvailable bool   `json:"updateAvailable"`
}

type UpdateService struct {
	app *application.App
}

func New(i do.Injector) (*UpdateService, error) {
	app, err := do.Invoke[*application.App](i)
	if err != nil {
		return nil, err
	}
	updateConfig, err := do.Invoke[config.UpdateConfig](i)
	if err != nil {
		return nil, err
	}
	appConfig, err := do.Invoke[config.AppConfig](i)
	if err != nil {
		return nil, err
	}
	provider, err := github.New(github.Config{
		Repository:    updateConfig.Repository,
		Token:         updateConfig.Token,
		ChecksumAsset: updateConfig.ChecksumAsset,
	})
	if err != nil {
		return nil, err
	}
	if err := app.Updater.Init(updater.Config{
		CurrentVersion: Version,
		Providers:      []updater.Provider{checksumRequiredProvider{Provider: provider}},
		CheckInterval:  updateConfig.CheckInterval,
		Window: &updater.BuiltinWindow{Options: updater.WindowOptions{
			Title:       fmt.Sprintf("%s 软件更新", appConfig.Name),
			AlwaysOnTop: true,
		}},
	}); err != nil {
		return nil, err
	}
	return &UpdateService{app: app}, nil
}

func Init(i do.Injector) {
	do.Provide(i, New)
}

func (s *UpdateService) GetStatus() UpdateStatus {
	return UpdateStatus{
		CurrentVersion: s.app.Updater.CurrentVersion(),
		State:          string(s.app.Updater.State()),
		Automatic:      true,
	}
}

func (s *UpdateService) CheckForUpdates() (UpdateStatus, error) {
	release, err := s.app.Updater.Check(context.Background())
	status := s.GetStatus()
	if err != nil {
		return status, fmt.Errorf("检查更新失败: %w", err)
	}
	if release != nil {
		status.LatestVersion = release.Version
		status.UpdateAvailable = true
	}
	return status, nil
}

func (s *UpdateService) InstallUpdate() error {
	if err := s.app.Updater.DownloadAndInstall(context.Background()); err != nil {
		return fmt.Errorf("安装更新失败: %w", err)
	}
	return nil
}

func (s *UpdateService) RestartToUpdate() error {
	if err := s.app.Updater.Restart(context.Background()); err != nil {
		return fmt.Errorf("重启更新失败: %w", err)
	}
	return nil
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
