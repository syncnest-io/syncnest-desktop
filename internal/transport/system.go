package transport

// SystemService adapts application-level desktop controls for Wails.
//
// The callbacks are assembled in main.go so this transport boundary does not
// depend on a concrete system tray implementation.
type SystemService struct {
	setMenuBarVisible  func(bool)
	setAutoSyncEnabled func(bool)
}

func NewSystemService(setMenuBarVisible, setAutoSyncEnabled func(bool)) *SystemService {
	return &SystemService{
		setMenuBarVisible:  setMenuBarVisible,
		setAutoSyncEnabled: setAutoSyncEnabled,
	}
}

// SetMenuBarVisible shows or hides the SyncNest status item immediately.
func (s *SystemService) SetMenuBarVisible(visible bool) {
	if s.setMenuBarVisible != nil {
		s.setMenuBarVisible(visible)
	}
}

// SetAutoSyncEnabled mirrors the auto-sync preference in the menu bar so the
// tray item and the in-app control always show the same state.
func (s *SystemService) SetAutoSyncEnabled(enabled bool) {
	if s.setAutoSyncEnabled != nil {
		s.setAutoSyncEnabled(enabled)
	}
}
