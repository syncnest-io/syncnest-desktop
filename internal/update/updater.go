package update

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/samber/do/v2"
	"github.com/syncnest-io/syncnest-desktop/internal/config"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/updater"
	"github.com/wailsapp/wails/v3/pkg/updater/providers/github"
)

// Version is overridden at build time for release builds.
var Version = "0.1.0"

const updateAvailableEvent = "syncnest:update-available"

type UpdateStatus struct {
	CurrentVersion  string
	LatestVersion   string
	State           string
	Automatic       bool
	UpdateAvailable bool
}

type UpdateService struct {
	app           *application.App
	checkInterval time.Duration
	checkMu       sync.Mutex
	statusMu      sync.RWMutex
	latestVersion string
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
		Window:         updater.WindowNone,
	}); err != nil {
		return nil, err
	}
	service := &UpdateService{app: app, checkInterval: updateConfig.CheckInterval}
	if updateConfig.CheckInterval > 0 {
		ctx, cancel := context.WithCancel(context.Background())
		app.OnShutdown(cancel)
		go service.runAutomaticChecks(ctx, updateConfig.CheckInterval)
	}
	return service, nil
}

func Init(i do.Injector) {
	do.Provide(i, New)
}

func (s *UpdateService) GetStatus() UpdateStatus {
	s.statusMu.RLock()
	latestVersion := s.latestVersion
	s.statusMu.RUnlock()
	return UpdateStatus{
		CurrentVersion:  s.app.Updater.CurrentVersion(),
		LatestVersion:   latestVersion,
		State:           string(s.app.Updater.State()),
		Automatic:       s.checkInterval > 0,
		UpdateAvailable: latestVersion != "",
	}
}

func (s *UpdateService) CheckForUpdates() (UpdateStatus, error) {
	return s.checkForUpdates(context.Background(), false)
}

func (s *UpdateService) checkForUpdates(ctx context.Context, notify bool) (UpdateStatus, error) {
	s.checkMu.Lock()
	defer s.checkMu.Unlock()
	if notify && updateCheckInProgress(s.app.Updater.State()) {
		return s.GetStatus(), nil
	}

	release, err := s.app.Updater.Check(ctx)
	status := s.GetStatus()
	if err != nil {
		return status, fmt.Errorf("检查更新失败: %w", err)
	}

	s.statusMu.Lock()
	previousVersion := s.latestVersion
	if release != nil {
		s.latestVersion = release.Version
	} else {
		s.latestVersion = ""
	}
	s.statusMu.Unlock()

	status = s.GetStatus()
	if notify && release != nil && release.Version != previousVersion {
		s.app.Event.Emit(updateAvailableEvent, map[string]string{"version": release.Version})
	}
	return status, nil
}

func (s *UpdateService) InstallUpdate() error {
	s.checkMu.Lock()
	defer s.checkMu.Unlock()
	if err := s.app.Updater.DownloadAndInstall(context.Background()); err != nil {
		return fmt.Errorf("安装更新失败: %w", err)
	}
	return nil
}

func (s *UpdateService) runAutomaticChecks(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			_, _ = s.checkForUpdates(ctx, true)
		}
	}
}

func updateCheckInProgress(state updater.State) bool {
	switch state {
	case updater.StateChecking, updater.StateDownloading, updater.StateVerifying, updater.StateInstalling, updater.StateReady:
		return true
	default:
		return false
	}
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
