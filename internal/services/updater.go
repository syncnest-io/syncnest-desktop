package services

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/updater"
	"github.com/wailsapp/wails/v3/pkg/updater/providers/github"
)

const (
	updateRepository = "syncnest-io/syncnest-desktop"
	updateInterval   = 6 * time.Hour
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

func NewUpdateService(app *application.App) (*UpdateService, error) {
	provider, err := github.New(github.Config{
		Repository:    updateRepository,
		Token:         os.Getenv("GITHUB_TOKEN"),
		ChecksumAsset: "SHA256SUMS",
	})
	if err != nil {
		return nil, err
	}

	verifiedProvider := checksumRequiredProvider{Provider: provider}
	err = app.Updater.Init(updater.Config{
		CurrentVersion: Version,
		Providers:      []updater.Provider{verifiedProvider},
		CheckInterval:  updateInterval,
		Window: &updater.BuiltinWindow{
			Options: updater.WindowOptions{
				Title:       "SyncNest 软件更新",
				AlwaysOnTop: true,
			},
		},
	})
	if err != nil {
		return nil, err
	}

	return &UpdateService{app: app}, nil
}

func (s *UpdateService) GetStatus() UpdateStatus {
	return UpdateStatus{
		CurrentVersion: s.app.Updater.CurrentVersion(),
		State:          string(s.app.Updater.State()),
		Automatic:      true,
	}
}

// CheckForUpdates checks the configured providers without opening the updater
// window. The caller can present the result in its existing UI.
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

// InstallUpdate downloads, verifies, and stages the release found by the most
// recent check. RestartToUpdate completes the replacement afterward.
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

// checksumRequiredProvider prevents a release from silently downgrading to
// an unverified update when its SHA256SUMS asset is missing or incomplete.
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
