package update

import (
	"context"
	"io"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/updater"
)

type updateProviderStub struct {
	release *updater.Release
}

func (p updateProviderStub) Name() string { return "stub" }

func (p updateProviderStub) Check(context.Context, updater.CheckRequest) (*updater.Release, error) {
	return p.release, nil
}

func (p updateProviderStub) Download(context.Context, *updater.Release, io.Writer, func(int64, int64)) error {
	return nil
}

type countingUpdateProvider struct {
	release   *updater.Release
	checks    atomic.Int32
	downloads atomic.Int32
}

func (p *countingUpdateProvider) Name() string { return "counting" }

func (p *countingUpdateProvider) Check(context.Context, updater.CheckRequest) (*updater.Release, error) {
	p.checks.Add(1)
	return p.release, nil
}

func (p *countingUpdateProvider) Download(context.Context, *updater.Release, io.Writer, func(int64, int64)) error {
	p.downloads.Add(1)
	return nil
}

type updateTestTransport struct{}

func (updateTestTransport) Start(context.Context, *application.MessageProcessor) error { return nil }
func (updateTestTransport) JSClient() []byte                                           { return nil }
func (updateTestTransport) Stop() error                                                { return nil }

func TestChecksumRequiredProviderRejectsUnverifiedRelease(t *testing.T) {
	provider := checksumRequiredProvider{Provider: updateProviderStub{
		release: &updater.Release{Version: "0.2.0"},
	}}

	if _, err := provider.Check(context.Background(), updater.CheckRequest{}); err == nil {
		t.Fatal("expected an update without SHA256SUMS data to be rejected")
	}
}

func TestChecksumRequiredProviderAcceptsSHA256Release(t *testing.T) {
	want := &updater.Release{
		Version: "0.2.0",
		Verification: &updater.Verification{
			DigestAlgo: "sha256",
			Digest:     []byte("digest"),
		},
	}
	provider := checksumRequiredProvider{Provider: updateProviderStub{release: want}}

	got, err := provider.Check(context.Background(), updater.CheckRequest{})
	if err != nil {
		t.Fatalf("check verified release: %v", err)
	}
	if got != want {
		t.Fatal("provider did not return the verified release")
	}
}

func TestAutomaticCheckNotifiesWithoutDownloading(t *testing.T) {
	app := application.New(application.Options{Transport: updateTestTransport{}})
	provider := &countingUpdateProvider{release: &updater.Release{Version: "0.2.0"}}
	if err := app.Updater.Init(updater.Config{
		CurrentVersion: "0.1.0",
		Providers:      []updater.Provider{provider},
		Window:         updater.WindowNone,
	}); err != nil {
		t.Fatalf("configure updater: %v", err)
	}

	notified := make(chan string, 1)
	stopListening := app.Event.On(updateAvailableEvent, func(event *application.CustomEvent) {
		payload, ok := event.Data.(map[string]string)
		if ok {
			select {
			case notified <- payload["version"]:
			default:
			}
		}
	})
	defer stopListening()

	service := &UpdateService{app: app, checkInterval: 5 * time.Millisecond}
	ctx, cancel := context.WithCancel(context.Background())
	go service.runAutomaticChecks(ctx, service.checkInterval)
	defer cancel()

	select {
	case version := <-notified:
		if version != "0.2.0" {
			t.Fatalf("notified version = %q, want %q", version, "0.2.0")
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for automatic update notification")
	}

	status := service.GetStatus()
	if !status.UpdateAvailable || status.LatestVersion != "0.2.0" {
		t.Fatalf("unexpected update status: %#v", status)
	}
	if provider.checks.Load() == 0 {
		t.Fatal("automatic check did not call the provider")
	}
	if provider.downloads.Load() != 0 {
		t.Fatalf("automatic check downloaded the update %d times", provider.downloads.Load())
	}
}
