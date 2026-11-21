package services

import (
	"context"
	"io"
	"testing"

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
