package dao

import (
	"github.com/samber/do/v2"
	"github.com/syncnest-io/syncnest-desktop/internal/drive"
	"github.com/syncnest-io/syncnest-desktop/internal/drive/model"
	"github.com/syncnest-io/syncnest-desktop/pkg/db"
)

type FileEntryDao struct {
	*db.BaseDAO[model.FileEntryRecord, model.FileEntryRecordFilter]
	store *localStore
}

var _ drive.FileEntryDAO = (*FileEntryDao)(nil)

func NewFileEntryDao(i do.Injector) (drive.FileEntryDAO, error) {
	store, err := do.Invoke[*localStore](i)
	if err != nil {
		return nil, err
	}
	return newFileEntryDao(store), nil
}

func newFileEntryDao(store *localStore) *FileEntryDao {
	return &FileEntryDao{
		BaseDAO: db.NewBaseDAO[model.FileEntryRecord, model.FileEntryRecordFilter](store.db.db),
		store:   store,
	}
}
