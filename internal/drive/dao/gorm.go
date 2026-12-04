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

func (e *gormExecutor) Query(query string, args ...any) (*sql.Rows, error) {
	return e.db.Raw(query, args...).Rows()
}

func (e *gormExecutor) QueryRow(query string, args ...any) *sql.Row {
	return e.db.Raw(query, args...).Row()
}

func (e *gormExecutor) Begin() (*gormTransaction, error) {
	tx := e.db.Begin()
	if tx.Error != nil {
		return nil, tx.Error
	}
	return &gormTransaction{db: tx}, nil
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

type gormTransaction struct {
	db *gorm.DB
}

func (tx *gormTransaction) Exec(query string, args ...any) (gormResult, error) {
	result := tx.db.Exec(query, args...)
	return gormResult{rowsAffected: result.RowsAffected}, result.Error
}

func (tx *gormTransaction) Query(query string, args ...any) (*sql.Rows, error) {
	return tx.db.Raw(query, args...).Rows()
}

func (tx *gormTransaction) QueryRow(query string, args ...any) *sql.Row {
	return tx.db.Raw(query, args...).Row()
}

func (tx *gormTransaction) Prepare(query string) (*gormStatement, error) {
	return &gormStatement{db: tx.db, query: query}, nil
}

func (tx *gormTransaction) Commit() error {
	return tx.db.Commit().Error
}

func (tx *gormTransaction) Rollback() error {
	return tx.db.Rollback().Error
}

type gormStatement struct {
	db    *gorm.DB
	query string
}

func (s *gormStatement) Exec(args ...any) (gormResult, error) {
	result := s.db.Exec(s.query, args...)
	return gormResult{rowsAffected: result.RowsAffected}, result.Error
}

func (*gormStatement) Close() error {
	return nil
}

type gormResult struct {
	rowsAffected int64
}

func (r gormResult) RowsAffected() (int64, error) {
	return r.rowsAffected, nil
}
