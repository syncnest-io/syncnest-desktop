package dao

import (
	"github.com/samber/do/v2"
	"github.com/syncnest-io/syncnest-desktop/internal/drive"
	dbkit "github.com/syncnest-io/syncnest-desktop/pkg/db"
	"gorm.io/gorm"
)

func Init(i do.Injector) {
	do.Provide(i, func(i do.Injector) (*gorm.DB, error) {
		config, err := do.Invoke[drive.StoreConfig](i)
		if err != nil {
			return nil, err
		}
		return dbkit.OpenSQLite(config.DatabasePath)
	})
	do.Provide(i, newStore)
	do.Provide(i, NewFolderDao)
	do.Provide(i, NewFileEntryDao)
	do.Provide(i, NewAppMetadataDao)
}

func newStore(i do.Injector) (*localStore, error) {
	dbConn, err := do.Invoke[*gorm.DB](i)
	if err != nil {
		return nil, err
	}
	return newLocalStore(dbConn)
}

func Open(databasePath, legacyConfigPath string) (drive.FolderDAO, drive.FileEntryDAO, drive.AppMetadataDAO, error) {
	store, err := openLocalStore(databasePath)
	if err != nil {
		return nil, nil, nil, err
	}
	folders := newFolderDao(store)
	entries := newFileEntryDao(store)
	metadata := newAppMetadataDao(store.db.db)
	if err := MigrateFoldersJSON(legacyConfigPath, folders, entries, metadata); err != nil {
		_ = store.Close()
		return nil, nil, nil, err
	}
	return folders, entries, metadata, nil
}
