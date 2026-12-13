package transport

import "testing"

func TestSystemServiceForwardsMenuBarCallbacks(t *testing.T) {
	var menuBarVisible, autoSyncEnabled bool
	service := NewSystemService(
		func(visible bool) { menuBarVisible = visible },
		func(enabled bool) { autoSyncEnabled = enabled },
	)

	service.SetMenuBarVisible(true)
	service.SetAutoSyncEnabled(true)

	if !menuBarVisible {
		t.Fatal("expected menu bar visibility callback to receive true")
	}
	if !autoSyncEnabled {
		t.Fatal("expected auto-sync callback to receive true")
	}
}

func TestSystemServiceWithoutCallbacks(t *testing.T) {
	service := NewSystemService(nil, nil)
	service.SetMenuBarVisible(false)
	service.SetAutoSyncEnabled(false)
}
