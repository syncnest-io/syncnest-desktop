package transport

import (
	"github.com/samber/do/v2"
	"github.com/syncnest-io/syncnest-desktop/internal/update"
)

// UpdateService adapts application update operations for Wails.
type UpdateService struct {
	service *update.UpdateService
}

func NewUpdateService(i do.Injector) (*UpdateService, error) {
	service, err := do.Invoke[*update.UpdateService](i)
	if err != nil {
		return nil, err
	}
	return &UpdateService{service: service}, nil
}

func (s *UpdateService) GetStatus() UpdateStatus {
	return updateStatusFromModel(s.service.GetStatus())
}

func (s *UpdateService) CheckForUpdates() (UpdateStatus, error) {
	status, err := s.service.CheckForUpdates()
	return updateStatusFromModel(status), err
}

func (s *UpdateService) InstallUpdate() error {
	return s.service.InstallUpdate()
}

func (s *UpdateService) RestartToUpdate() error {
	return s.service.RestartToUpdate()
}
