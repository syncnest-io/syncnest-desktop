package service

import (
	"context"
	"fmt"

	"github.com/samber/do/v2"
	"github.com/syncnest-io/syncnest-desktop/internal/update"
	updatedao "github.com/syncnest-io/syncnest-desktop/internal/update/dao"
	"github.com/syncnest-io/syncnest-desktop/internal/update/model"
)

type UpdateStatus = model.Status

type UpdateService struct {
	updates update.DAO
}

func New(i do.Injector) (*UpdateService, error) {
	updates, err := do.Invoke[update.DAO](i)
	if err != nil {
		return nil, err
	}
	return &UpdateService{updates: updates}, nil
}

func Init(i do.Injector) {
	updatedao.Init(i)
	do.Provide(i, New)
}

func (s *UpdateService) GetStatus() UpdateStatus {
	return UpdateStatus{
		CurrentVersion: s.updates.CurrentVersion(),
		State:          s.updates.State(),
		Automatic:      true,
	}
}

func (s *UpdateService) CheckForUpdates() (UpdateStatus, error) {
	latestVersion, available, err := s.updates.Check(context.Background())
	status := s.GetStatus()
	if err != nil {
		return status, fmt.Errorf("检查更新失败: %w", err)
	}
	status.LatestVersion = latestVersion
	status.UpdateAvailable = available
	return status, nil
}

func (s *UpdateService) InstallUpdate() error {
	if err := s.updates.Install(context.Background()); err != nil {
		return fmt.Errorf("安装更新失败: %w", err)
	}
	return nil
}

func (s *UpdateService) RestartToUpdate() error {
	if err := s.updates.Restart(context.Background()); err != nil {
		return fmt.Errorf("重启更新失败: %w", err)
	}
	return nil
}
