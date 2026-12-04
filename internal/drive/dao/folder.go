package dao

import (
	"database/sql"

	"github.com/samber/do/v2"
	"github.com/syncnest-io/syncnest-desktop/internal/drive"
	"github.com/syncnest-io/syncnest-desktop/internal/drive/model"
	"github.com/syncnest-io/syncnest-desktop/pkg/db"
)

type FolderDao struct {
	*db.BaseDAO[model.FolderRecord, model.FolderRecordFilter]
	store *localStore
}

var _ drive.FolderDAO = (*FolderDao)(nil)

func NewFolderDao(i do.Injector) (drive.FolderDAO, error) {
	store, err := do.Invoke[*localStore](i)
	if err != nil {
		return nil, err
	}
	return newFolderDao(store), nil
}

func newFolderDao(store *localStore) *FolderDao {
	return &FolderDao{
		BaseDAO: db.NewBaseDAO[model.FolderRecord, model.FolderRecordFilter](store.db.db),
		store:   store,
	}
}

func (d *FolderDao) Close() error { return d.store.Close() }

func (d *FolderDao) DB() *sql.DB { return d.store.DB() }
