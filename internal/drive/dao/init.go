package dao

import (
	"github.com/samber/do/v2"
	"github.com/syncnest-io/syncnest-desktop/internal/drive"
	"gorm.io/gorm"
)

func Init(i do.Injector) {
	do.Provide(i, newStore)
	do.Provide(i, NewFolderDao)
	do.Provide(i, NewFileEntryDao)
	do.Provide(i, NewAppMetadataDao)
	do.Provide(i, NewTransferRecordDao)
}

func newStore(i do.Injector) (*localStore, error) {
	dbConn, err := do.Invoke[*gorm.DB](i)
	if err != nil {
		return nil, err
	}
	return newLocalStore(dbConn)
}

func Open(databasePath string) (drive.FolderDAO, drive.FileEntryDAO, drive.AppMetadataDAO, drive.TransferRecordDAO, error) {
	store, err := openLocalStore(databasePath)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	folders := newFolderDao(store)
	entries := newFileEntryDao(store)
	metadata := newAppMetadataDao(store.db.db)
	transfers := newTransferRecordDao(store)
	return folders, entries, metadata, transfers, nil
}
