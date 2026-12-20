package dao

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"

	"github.com/syncnest-io/syncnest-desktop/internal/drive/model"
	dbkit "github.com/syncnest-io/syncnest-desktop/pkg/db"
	"gorm.io/gorm"
)

type localStore struct {
	db *gormExecutor
}

func openLocalStore(databasePath string) (*localStore, error) {
	if err := os.MkdirAll(filepath.Dir(databasePath), 0o700); err != nil {
		return nil, fmt.Errorf("创建数据库目录: %w", err)
	}

	dbConn, err := dbkit.OpenSQLite(databasePath)
	if err != nil {
		return nil, fmt.Errorf("打开本地数据库: %w", err)
	}
	return newLocalStore(dbConn)
}

func newLocalStore(dbConn *gorm.DB) (*localStore, error) {
	store := &localStore{db: newGormExecutor(dbConn)}
	if err := store.initialize(); err != nil {
		_ = store.Close()
		return nil, err
	}
	return store, nil
}

func (s *localStore) Close() error {
	return s.db.Close()
}

// DB exposes the module-owned connection for integration tests.
func (s *localStore) DB() *sql.DB {
	db, err := s.db.SQLDB()
	if err != nil {
		return nil
	}
	return db
}

func (s *localStore) initialize() error {
	pragmas := []string{
		`PRAGMA journal_mode = WAL`,
		`PRAGMA foreign_keys = ON`,
		`PRAGMA busy_timeout = 5000`,
	}
	for _, statement := range pragmas {
		if _, err := s.db.Exec(statement); err != nil {
			return fmt.Errorf("配置本地数据库: %w", err)
		}
	}

	statements := []string{
		`CREATE TABLE IF NOT EXISTS app_metadata (
			key TEXT PRIMARY KEY,
			value TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS folders (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL,
			path TEXT UNIQUE,
			added_at TEXT NOT NULL,
			indexed_at TEXT,
			remote_folder_id TEXT NOT NULL DEFAULT '',
			remote_revision INTEGER NOT NULL DEFAULT 0,
			remote_modified_at TEXT,
			remote_change_cursor INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE TABLE IF NOT EXISTS file_entries (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			folder_id INTEGER NOT NULL REFERENCES folders(id) ON DELETE CASCADE,
			relative_path TEXT NOT NULL,
			parent_path TEXT NOT NULL,
			name TEXT NOT NULL,
			entry_type TEXT NOT NULL CHECK (entry_type IN ('file', 'directory', 'symlink')),
			size INTEGER NOT NULL,
			modified_at TEXT NOT NULL,
			content_hash TEXT,
			last_seen_at TEXT NOT NULL,
			deleted_at TEXT,
			sync_status TEXT NOT NULL DEFAULT 'pending',
			remote_entry_id TEXT NOT NULL DEFAULT '',
			remote_revision INTEGER NOT NULL DEFAULT 0,
			synced_content_hash TEXT NOT NULL DEFAULT '',
			synced_size INTEGER,
			synced_modified_at TEXT,
			UNIQUE(folder_id, relative_path)
		)`,
		`CREATE INDEX IF NOT EXISTS file_entries_parent_idx
			ON file_entries(folder_id, parent_path)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS folders_remote_id_idx
			ON folders(remote_folder_id) WHERE remote_folder_id <> ''`,
		`CREATE TABLE IF NOT EXISTS transfer_records (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			direction TEXT NOT NULL CHECK (direction IN ('upload', 'download')),
			root_path TEXT NOT NULL,
			path TEXT NOT NULL,
			relative_path TEXT NOT NULL,
			name TEXT NOT NULL,
			is_directory INTEGER NOT NULL DEFAULT 0,
			size INTEGER NOT NULL DEFAULT 0,
			transferred INTEGER NOT NULL DEFAULT 0,
			file_count INTEGER NOT NULL DEFAULT 0,
			folder_count INTEGER NOT NULL DEFAULT 0,
			existing_count INTEGER NOT NULL DEFAULT 0,
			state TEXT NOT NULL CHECK (state IN ('success', 'error')),
			detail TEXT NOT NULL DEFAULT '',
			started_at TEXT NOT NULL,
			finished_at TEXT NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS transfer_records_finished_at_idx
			ON transfer_records(finished_at DESC)`,
		`CREATE INDEX IF NOT EXISTS transfer_records_filter_idx
			ON transfer_records(direction, state, finished_at DESC)`,
	}
	for _, statement := range statements {
		if _, err := s.db.Exec(statement); err != nil {
			return fmt.Errorf("初始化本地数据库: %w", err)
		}
	}
	folderColumns := []struct {
		field       string
		description string
	}{
		{field: "KeyEnvelope", description: "加密密钥封装"},
		{field: "RemoteModifiedAt", description: "远程修改时间"},
		{field: "RemoteChangeCursor", description: "远程变更游标"},
	}
	for _, column := range folderColumns {
		if s.db.db.Migrator().HasColumn(&model.Folder{}, column.field) {
			continue
		}
		if err := s.db.db.Migrator().AddColumn(&model.Folder{}, column.field); err != nil {
			return fmt.Errorf("添加%s字段: %w", column.description, err)
		}
	}
	return nil
}
