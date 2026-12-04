package config

import (
	"github.com/samber/do/v2"
	dbkit "github.com/syncnest-io/syncnest-desktop/pkg/db"
	"gorm.io/gorm"
)

func registerSQLite(i do.Injector) {
	do.Provide(i, func(i do.Injector) (*gorm.DB, error) {
		store, err := do.Invoke[StoreConfig](i)
		if err != nil {
			return nil, err
		}
		return dbkit.OpenSQLite(store.DatabasePath)
	})
}
