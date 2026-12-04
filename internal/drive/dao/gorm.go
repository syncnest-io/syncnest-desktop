package dao

import (
	"database/sql"

	"gorm.io/gorm"
)

// gormExecutor keeps the explicit SQLite schema while routing all database
// operations and transactions through GORM.
type gormExecutor struct {
	db *gorm.DB
}

func newGormExecutor(db *gorm.DB) *gormExecutor {
	return &gormExecutor{db: db}
}

func (e *gormExecutor) Exec(query string, args ...any) (gormResult, error) {
	result := e.db.Exec(query, args...)
	return gormResult{rowsAffected: result.RowsAffected}, result.Error
}

func (e *gormExecutor) Close() error {
	db, err := e.db.DB()
	if err != nil {
		return err
	}
	return db.Close()
}

func (e *gormExecutor) SQLDB() (*sql.DB, error) {
	return e.db.DB()
}

type gormResult struct {
	rowsAffected int64
}

func (r gormResult) RowsAffected() (int64, error) {
	return r.rowsAffected, nil
}
