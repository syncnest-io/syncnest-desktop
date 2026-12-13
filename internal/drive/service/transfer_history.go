package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/syncnest-io/syncnest-desktop/internal/drive"
	"github.com/syncnest-io/syncnest-desktop/internal/drive/model"
	dbkit "github.com/syncnest-io/syncnest-desktop/pkg/db"
)

const (
	transferHistoryDefaultLimit = 100
	transferHistoryMaxLimit     = 500
)

type transferStore struct {
	dao drive.TransferRecordDAO
}

func newTransferStore(dao drive.TransferRecordDAO) *transferStore {
	return &transferStore{dao: dao}
}

func (s *transferStore) Create(record *model.TransferRecord) error {
	if err := s.dao.Create(context.Background(), record); err != nil {
		return fmt.Errorf("保存传输记录: %w", err)
	}
	return nil
}

func (s *transferStore) List(direction, state string, limit, offset int) ([]model.TransferRecord, error) {
	if direction != "" && direction != "upload" && direction != "download" {
		return nil, errors.New("无效的传输方向")
	}
	if state != "" && state != "success" && state != "error" {
		return nil, errors.New("无效的传输状态")
	}
	if limit <= 0 {
		limit = transferHistoryDefaultLimit
	}
	if limit > transferHistoryMaxLimit {
		limit = transferHistoryMaxLimit
	}
	if offset < 0 {
		offset = 0
	}

	filter := &model.TransferRecordFilter{
		Direction: dbkit.Eq(direction, dbkit.OmitIfEqual("")),
		State:     dbkit.Eq(state, dbkit.OmitIfEqual("")),
	}
	records, err := s.dao.Find(
		context.Background(),
		filter,
		dbkit.WithOrder("-finished_at,-id", []string{"finished_at", "id"}),
		dbkit.WithLimit(int64(limit)),
		dbkit.WithOffset(int64(offset)),
	)
	if err != nil {
		return nil, fmt.Errorf("读取传输记录: %w", err)
	}
	result := make([]model.TransferRecord, len(records))
	for index, record := range records {
		result[index] = *record
	}
	return result, nil
}

func (s *transferStore) Delete(id int64) (int64, error) {
	if id <= 0 {
		return 0, errors.New("传输记录无效")
	}
	deleted, err := s.dao.Delete(context.Background(), &model.TransferRecordFilter{
		ID: dbkit.Eq(id),
	})
	if err != nil {
		return 0, fmt.Errorf("删除传输记录: %w", err)
	}
	if deleted == 0 {
		return 0, errors.New("传输记录不存在")
	}
	return deleted, nil
}

func (s *transferStore) Clear() (int64, error) {
	deleted, err := s.dao.Delete(context.Background(), &model.TransferRecordFilter{
		ID: dbkit.Gt[int64](0),
	})
	if err != nil {
		return 0, fmt.Errorf("清空传输记录: %w", err)
	}
	return deleted, nil
}

// ListTransferRecords returns persisted transfer outcomes, newest first.
func (s *FolderService) ListTransferRecords(direction, state string, limit, offset int) ([]TransferRecord, error) {
	return s.transfers.List(direction, state, limit, offset)
}

// ClearTransferRecords removes all persisted transfer history.
func (s *FolderService) ClearTransferRecords() (int64, error) {
	return s.transfers.Clear()
}

// DeleteTransferRecord removes one persisted transfer history entry.
func (s *FolderService) DeleteTransferRecord(id int64) (int64, error) {
	return s.transfers.Delete(id)
}
