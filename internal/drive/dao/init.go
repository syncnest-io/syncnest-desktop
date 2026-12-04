package dao

import (
	"github.com/samber/do/v2"
	"github.com/syncnest-io/syncnest-desktop/internal/drive"
)

func Init(i do.Injector) {
	do.Provide(i, func(i do.Injector) (*FolderStore, error) {
		config, err := do.Invoke[drive.StoreConfig](i)
		if err != nil {
			return nil, err
		}
		store, err := OpenFolderStore(config.DatabasePath)
		if err != nil {
			return nil, err
		}
		if err := store.MigrateFoldersJSON(config.LegacyConfigPath); err != nil {
			store.Close()
			return nil, err
		}
		return store, nil
	})
	do.Provide(i, NewRemote)
}
