package dao

import (
	"github.com/samber/do/v2"
	"github.com/syncnest-io/syncnest-desktop/internal/drive"
	"github.com/syncnest-io/syncnest-desktop/internal/drive/model"
	"github.com/syncnest-io/syncnest-desktop/pkg/db"
)

type TransferRecordDao struct {
	*db.BaseDAO[model.TransferRecord, model.TransferRecordFilter]
}

var _ drive.TransferRecordDAO = (*TransferRecordDao)(nil)

func NewTransferRecordDao(i do.Injector) (drive.TransferRecordDAO, error) {
	store, err := do.Invoke[*localStore](i)
	if err != nil {
		return nil, err
	}
	return newTransferRecordDao(store), nil
}

func newTransferRecordDao(store *localStore) *TransferRecordDao {
	return &TransferRecordDao{
		BaseDAO: db.NewBaseDAO[model.TransferRecord, model.TransferRecordFilter](store.db.db),
	}
}
