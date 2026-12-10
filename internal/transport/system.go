package transport

// SystemService adapts application-level desktop controls for Wails.
//
// The callback is assembled in main.go so this transport boundary does not
// depend on a concrete system tray implementation.
type SystemService struct {
	setMenuBarVisible func(bool)
}

func NewSystemService(setMenuBarVisible func(bool)) *SystemService {
	return &SystemService{setMenuBarVisible: setMenuBarVisible}
}

// SetMenuBarVisible shows or hides the SyncNest status item immediately.
func (s *SystemService) SetMenuBarVisible(visible bool) {
	if s.setMenuBarVisible != nil {
		s.setMenuBarVisible(visible)
	}
}
