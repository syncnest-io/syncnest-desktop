package dao

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/syncnest-io/syncnest-desktop/internal/drive/model"
	_ "modernc.org/sqlite"
)

type Folder = model.Folder
type indexedEntryDetails = model.IndexedEntryDetails
type EntrySyncBaseline = model.EntrySyncBaseline
type folderMountChange = model.FolderMountChange

const schemaVersion = 7

var scanSequence atomic.Uint64

type FolderStore struct {
	db *sql.DB
}

type indexedEntry struct {
	RelativePath string
	parentPath   string
	name         string
	entryType    string
	size         int64
	modifiedAt   string
}

func OpenFolderStore(databasePath string) (*FolderStore, error) {
	if err := os.MkdirAll(filepath.Dir(databasePath), 0o700); err != nil {
		return nil, fmt.Errorf("创建数据库目录: %w", err)
	}

	db, err := sql.Open("sqlite", databasePath)
	if err != nil {
		return nil, fmt.Errorf("打开本地数据库: %w", err)
	}
	db.SetMaxOpenConns(1)

	store := &FolderStore{db: db}
	if err := store.initialize(); err != nil {
		db.Close()
		return nil, err
	}
	return store, nil
}

func (s *FolderStore) Close() error {
	return s.db.Close()
}

// DB exposes the module-owned connection for integration tests and migrations.
func (s *FolderStore) DB() *sql.DB {
	return s.db
}

func (s *FolderStore) initialize() error {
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
			remote_modified_at TEXT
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
	}
	for _, statement := range statements {
		if _, err := s.db.Exec(statement); err != nil {
			return fmt.Errorf("初始化本地数据库: %w", err)
		}
	}
	return s.migrateSchema()
}

func (s *FolderStore) migrateSchema() error {
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("开始数据库迁移: %w", err)
	}
	defer tx.Rollback()

	var version int
	if err := tx.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return fmt.Errorf("读取数据库版本: %w", err)
	}
	if version > schemaVersion {
		return fmt.Errorf("数据库版本 %d 高于当前支持的版本 %d", version, schemaVersion)
	}

	hasDeletedAt, err := tableHasColumn(tx, "file_entries", "deleted_at")
	if err != nil {
		return err
	}
	if !hasDeletedAt {
		if _, err := tx.Exec(`ALTER TABLE file_entries ADD COLUMN deleted_at TEXT`); err != nil {
			return fmt.Errorf("迁移文件删除状态: %w", err)
		}
	}
	baselineColumns := []struct {
		name       string
		definition string
	}{
		{name: "remote_entry_id", definition: "TEXT NOT NULL DEFAULT ''"},
		{name: "remote_revision", definition: "INTEGER NOT NULL DEFAULT 0"},
		{name: "synced_content_hash", definition: "TEXT NOT NULL DEFAULT ''"},
		{name: "synced_size", definition: "INTEGER"},
		{name: "synced_modified_at", definition: "TEXT"},
	}
	for _, column := range baselineColumns {
		exists, err := tableHasColumn(tx, "file_entries", column.name)
		if err != nil {
			return err
		}
		if !exists {
			if _, err := tx.Exec(fmt.Sprintf(`ALTER TABLE file_entries ADD COLUMN %s %s`, column.name, column.definition)); err != nil {
				return fmt.Errorf("迁移同步基线字段 %s: %w", column.name, err)
			}
		}
	}
	hasLegacyRemoteID, err := tableHasColumn(tx, "folders", "remote_id")
	if err != nil {
		return err
	}
	hasRemoteFolderID, err := tableHasColumn(tx, "folders", "remote_folder_id")
	if err != nil {
		return err
	}
	if !hasRemoteFolderID {
		if _, err := tx.Exec(`ALTER TABLE folders ADD COLUMN remote_folder_id TEXT NOT NULL DEFAULT ''`); err != nil {
			return fmt.Errorf("迁移服务器目录标识: %w", err)
		}
	}
	if hasLegacyRemoteID {
		// The matching server migration promotes each root Entry ID to the Folder
		// primary key, so the stored value keeps identifying the same root.
		if _, err := tx.Exec(`UPDATE folders SET remote_folder_id = remote_id WHERE remote_folder_id = ''`); err != nil {
			return fmt.Errorf("转换服务器目录标识: %w", err)
		}
		if _, err := tx.Exec(`ALTER TABLE folders DROP COLUMN remote_id`); err != nil {
			return fmt.Errorf("移除旧服务器目录标识: %w", err)
		}
	}
	if version < 6 {
		if err := rebuildSchemaV6(tx); err != nil {
			return err
		}
	}
	if version < 7 {
		if err := rebuildSchemaV7(tx); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, schemaVersion)); err != nil {
		return fmt.Errorf("更新数据库版本: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交数据库迁移: %w", err)
	}
	return nil
}

func rebuildSchemaV6(tx *sql.Tx) error {
	statements := []string{
		`CREATE TABLE folders_v6 (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL,
			path TEXT NOT NULL UNIQUE,
			added_at TEXT NOT NULL,
			indexed_at TEXT,
			remote_folder_id TEXT NOT NULL DEFAULT ''
		)`,
		`INSERT INTO folders_v6(id, name, path, added_at, indexed_at, remote_folder_id)
		 SELECT id, name, path, added_at, indexed_at, remote_folder_id FROM folders`,
		`CREATE TABLE file_entries_v6 (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			folder_id INTEGER NOT NULL REFERENCES folders_v6(id) ON DELETE CASCADE,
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
		`INSERT INTO file_entries_v6(
			id, folder_id, relative_path, parent_path, name, entry_type,
			size, modified_at, content_hash, last_seen_at, deleted_at,
			sync_status, remote_entry_id, remote_revision, synced_content_hash,
			synced_size, synced_modified_at
		)
		SELECT id, folder_id, relative_path, parent_path, name, entry_type,
		       size, modified_at, content_hash, last_seen_at, deleted_at,
		       sync_status, remote_entry_id, remote_revision, synced_content_hash,
		       synced_size, synced_modified_at
		FROM file_entries`,
		`DROP TABLE file_entries`,
		`DROP TABLE folders`,
		`ALTER TABLE folders_v6 RENAME TO folders`,
		`ALTER TABLE file_entries_v6 RENAME TO file_entries`,
		`CREATE INDEX file_entries_parent_idx ON file_entries(folder_id, parent_path)`,
	}
	for _, statement := range statements {
		if _, err := tx.Exec(statement); err != nil {
			return fmt.Errorf("统一数据库字段顺序: %w", err)
		}
	}
	return nil
}

func rebuildSchemaV7(tx *sql.Tx) error {
	statements := []string{
		`CREATE TABLE folders_v7 (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL,
			path TEXT UNIQUE,
			added_at TEXT NOT NULL,
			indexed_at TEXT,
			remote_folder_id TEXT NOT NULL DEFAULT '',
			remote_revision INTEGER NOT NULL DEFAULT 0,
			remote_modified_at TEXT
		)`,
		`INSERT INTO folders_v7(id, name, path, added_at, indexed_at, remote_folder_id)
		 SELECT id, name, path, added_at, indexed_at, remote_folder_id FROM folders`,
		`CREATE TABLE file_entries_v7 (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			folder_id INTEGER NOT NULL REFERENCES folders_v7(id) ON DELETE CASCADE,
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
		`INSERT INTO file_entries_v7(
			id, folder_id, relative_path, parent_path, name, entry_type,
			size, modified_at, content_hash, last_seen_at, deleted_at,
			sync_status, remote_entry_id, remote_revision, synced_content_hash,
			synced_size, synced_modified_at
		)
		SELECT id, folder_id, relative_path, parent_path, name, entry_type,
		       size, modified_at, content_hash, last_seen_at, deleted_at,
		       sync_status, remote_entry_id, remote_revision, synced_content_hash,
		       synced_size, synced_modified_at
		FROM file_entries`,
		`DROP TABLE file_entries`,
		`DROP TABLE folders`,
		`ALTER TABLE folders_v7 RENAME TO folders`,
		`ALTER TABLE file_entries_v7 RENAME TO file_entries`,
		`CREATE INDEX file_entries_parent_idx ON file_entries(folder_id, parent_path)`,
		`CREATE UNIQUE INDEX folders_remote_id_idx
		 ON folders(remote_folder_id) WHERE remote_folder_id <> ''`,
	}
	for _, statement := range statements {
		if _, err := tx.Exec(statement); err != nil {
			return fmt.Errorf("迁移远程文件夹挂载: %w", err)
		}
	}
	return nil
}

func tableHasColumn(tx *sql.Tx, table, column string) (bool, error) {
	rows, err := tx.Query(fmt.Sprintf(`PRAGMA table_info(%s)`, table))
	if err != nil {
		return false, fmt.Errorf("读取数据表结构: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var id, notNull, primaryKey int
		var name, columnType string
		var defaultValue sql.NullString
		if err := rows.Scan(&id, &name, &columnType, &notNull, &defaultValue, &primaryKey); err != nil {
			return false, fmt.Errorf("读取数据表结构: %w", err)
		}
		if name == column {
			return true, nil
		}
	}
	if err := rows.Err(); err != nil {
		return false, fmt.Errorf("读取数据表结构: %w", err)
	}
	return false, nil
}

func (s *FolderStore) ListFolders() ([]Folder, error) {
	rows, err := s.db.Query(`
		SELECT name, path, added_at, remote_folder_id, remote_revision, remote_modified_at
		FROM folders
		ORDER BY added_at DESC`)
	if err != nil {
		return nil, fmt.Errorf("读取文件夹列表: %w", err)
	}
	defer rows.Close()

	folders := make([]Folder, 0)
	for rows.Next() {
		var folder Folder
		var path, remoteModifiedAt sql.NullString
		if err := rows.Scan(
			&folder.Name,
			&path,
			&folder.AddedAt,
			&folder.RemoteFolderID,
			&folder.RemoteRevision,
			&remoteModifiedAt,
		); err != nil {
			return nil, fmt.Errorf("读取文件夹: %w", err)
		}
		folder.Path = path.String
		folder.Mounted = path.Valid && path.String != ""
		folder.RemoteModifiedAt = remoteModifiedAt.String
		folders = append(folders, folder)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("读取文件夹列表: %w", err)
	}
	return folders, nil
}

func (s *FolderStore) FindFolder(path string) (Folder, int64, error) {
	var folder Folder
	var id int64
	var remoteModifiedAt sql.NullString
	err := s.db.QueryRow(
		`SELECT id, name, path, added_at, remote_folder_id, remote_revision, remote_modified_at
		 FROM folders WHERE path = ?`,
		path,
	).Scan(
		&id,
		&folder.Name,
		&folder.Path,
		&folder.AddedAt,
		&folder.RemoteFolderID,
		&folder.RemoteRevision,
		&remoteModifiedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return Folder{}, 0, os.ErrNotExist
	}
	if err != nil {
		return Folder{}, 0, fmt.Errorf("读取文件夹: %w", err)
	}
	folder.Mounted = true
	folder.RemoteModifiedAt = remoteModifiedAt.String
	return folder, id, nil
}

func (s *FolderStore) FindFolderByRemoteID(remoteFolderID string) (Folder, int64, error) {
	var folder Folder
	var id int64
	var path, remoteModifiedAt sql.NullString
	err := s.db.QueryRow(
		`SELECT id, name, path, added_at, remote_folder_id, remote_revision, remote_modified_at
		 FROM folders WHERE remote_folder_id = ?`,
		remoteFolderID,
	).Scan(
		&id,
		&folder.Name,
		&path,
		&folder.AddedAt,
		&folder.RemoteFolderID,
		&folder.RemoteRevision,
		&remoteModifiedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return Folder{}, 0, os.ErrNotExist
	}
	if err != nil {
		return Folder{}, 0, fmt.Errorf("读取远程文件夹: %w", err)
	}
	folder.Path = path.String
	folder.Mounted = path.Valid && path.String != ""
	folder.RemoteModifiedAt = remoteModifiedAt.String
	return folder, id, nil
}

func (s *FolderStore) UpsertFolder(folder Folder) (int64, error) {
	_, err := s.db.Exec(
		`INSERT INTO folders(name, path, added_at, remote_folder_id, remote_revision, remote_modified_at)
		 VALUES(?, ?, ?, ?, ?, ?)
		 ON CONFLICT(path) DO NOTHING`,
		folder.Name,
		folder.Path,
		folder.AddedAt,
		folder.RemoteFolderID,
		folder.RemoteRevision,
		nullableString(folder.RemoteModifiedAt),
	)
	if err != nil {
		return 0, fmt.Errorf("保存文件夹: %w", err)
	}

	_, id, err := s.FindFolder(folder.Path)
	return id, err
}

func (s *FolderStore) RenameFolder(id int64, folder remoteFolder) error {
	result, err := s.db.Exec(
		`UPDATE folders
		 SET name = ?, remote_revision = ?, remote_modified_at = ?
		 WHERE id = ?`,
		folder.Name,
		folder.Revision,
		nullableTime(folder.ModifiedAt),
		id,
	)
	if err != nil {
		return fmt.Errorf("修改文件夹名称: %w", err)
	}
	updated, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("确认文件夹名称修改: %w", err)
	}
	if updated == 0 {
		return os.ErrNotExist
	}
	return nil
}

func (s *FolderStore) DeleteFolder(id int64) error {
	if _, err := s.db.Exec(`DELETE FROM folders WHERE id = ?`, id); err != nil {
		return fmt.Errorf("删除文件夹记录: %w", err)
	}
	return nil
}

func (s *FolderStore) MountFolder(remoteFolderID, path string) (Folder, int64, error) {
	result, err := s.db.Exec(
		`UPDATE folders SET path = ?, indexed_at = NULL WHERE remote_folder_id = ?`,
		path,
		remoteFolderID,
	)
	if err != nil {
		return Folder{}, 0, fmt.Errorf("关联本地文件夹: %w", err)
	}
	updated, err := result.RowsAffected()
	if err != nil {
		return Folder{}, 0, fmt.Errorf("确认本地文件夹关联: %w", err)
	}
	if updated == 0 {
		return Folder{}, 0, os.ErrNotExist
	}
	return s.FindFolderByRemoteID(remoteFolderID)
}

func (s *FolderStore) DetachFolder(id int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("开始解除文件夹关联: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM file_entries WHERE folder_id = ?`, id); err != nil {
		return fmt.Errorf("清理文件夹索引: %w", err)
	}
	result, err := tx.Exec(`UPDATE folders SET path = NULL, indexed_at = NULL WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("解除文件夹关联: %w", err)
	}
	updated, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("确认文件夹关联: %w", err)
	}
	if updated == 0 {
		return os.ErrNotExist
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交文件夹关联: %w", err)
	}
	return nil
}

func (s *FolderStore) DeleteFolderByRemoteID(remoteFolderID string) (folderMountChange, error) {
	_, id, err := s.FindFolderByRemoteID(remoteFolderID)
	if err != nil {
		return folderMountChange{}, err
	}
	var path sql.NullString
	if err := s.db.QueryRow(`SELECT path FROM folders WHERE id = ?`, id).Scan(&path); err != nil {
		return folderMountChange{}, fmt.Errorf("读取本地挂载: %w", err)
	}
	if err := s.DeleteFolder(id); err != nil {
		return folderMountChange{}, err
	}
	return folderMountChange{ID: id, Path: path.String}, nil
}

func (s *FolderStore) ReconcileRemoteFolders(remoteFolders []remoteFolder) ([]folderMountChange, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, fmt.Errorf("开始同步文件夹列表: %w", err)
	}
	defer tx.Rollback()

	type storedFolder struct {
		ID   int64
		Path sql.NullString
	}
	stored := make(map[string]storedFolder)
	rows, err := tx.Query(`SELECT id, path, remote_folder_id FROM folders WHERE remote_folder_id <> ''`)
	if err != nil {
		return nil, fmt.Errorf("读取本地同步文件夹: %w", err)
	}
	for rows.Next() {
		var item storedFolder
		var remoteFolderID string
		if err := rows.Scan(&item.ID, &item.Path, &remoteFolderID); err != nil {
			rows.Close()
			return nil, fmt.Errorf("读取本地同步文件夹: %w", err)
		}
		stored[remoteFolderID] = item
	}
	if err := rows.Close(); err != nil {
		return nil, fmt.Errorf("关闭本地同步文件夹结果: %w", err)
	}

	seen := make(map[string]struct{}, len(remoteFolders))
	for _, folder := range remoteFolders {
		if folder.ID == "" || folder.Revision == 0 {
			return nil, errors.New("SyncNest Server 返回了无效的同步文件夹")
		}
		seen[folder.ID] = struct{}{}
		if item, ok := stored[folder.ID]; ok {
			if _, err := tx.Exec(
				`UPDATE folders
				 SET name = ?, remote_revision = ?, remote_modified_at = ?
				 WHERE id = ?`,
				folder.Name,
				folder.Revision,
				nullableTime(folder.ModifiedAt),
				item.ID,
			); err != nil {
				return nil, fmt.Errorf("更新同步文件夹: %w", err)
			}
			continue
		}
		addedAt := folder.ModifiedAt
		if addedAt.IsZero() {
			addedAt = time.Now()
		}
		if _, err := tx.Exec(
			`INSERT INTO folders(
				name, path, added_at, remote_folder_id, remote_revision, remote_modified_at
			) VALUES(?, NULL, ?, ?, ?, ?)`,
			folder.Name,
			addedAt.Format(time.RFC3339),
			folder.ID,
			folder.Revision,
			nullableTime(folder.ModifiedAt),
		); err != nil {
			return nil, fmt.Errorf("添加远程同步文件夹: %w", err)
		}
	}

	removed := make([]folderMountChange, 0)
	for remoteFolderID, item := range stored {
		if _, ok := seen[remoteFolderID]; ok {
			continue
		}
		if _, err := tx.Exec(`DELETE FROM folders WHERE id = ?`, item.ID); err != nil {
			return nil, fmt.Errorf("移除已删除的同步文件夹: %w", err)
		}
		removed = append(removed, folderMountChange{ID: item.ID, Path: item.Path.String})
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("提交同步文件夹列表: %w", err)
	}
	return removed, nil
}

func nullableString(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func nullableTime(value time.Time) any {
	if value.IsZero() {
		return nil
	}
	return value.Format(time.RFC3339Nano)
}

func (s *FolderStore) EntryDetails(folderID int64, relativePath string) (indexedEntryDetails, error) {
	var details indexedEntryDetails
	var contentHash sql.NullString
	err := s.db.QueryRow(
		`SELECT content_hash, sync_status, last_seen_at
		 FROM file_entries
		 WHERE folder_id = ? AND relative_path = ? AND deleted_at IS NULL`,
		folderID,
		relativePath,
	).Scan(&contentHash, &details.SyncStatus, &details.IndexedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return indexedEntryDetails{}, os.ErrNotExist
	}
	if err != nil {
		return indexedEntryDetails{}, fmt.Errorf("读取文件索引详情: %w", err)
	}
	if contentHash.Valid {
		details.ContentHash = contentHash.String
	}
	return details, nil
}

func (s *FolderStore) DirectorySize(folderID int64, relativePath string) (int64, error) {
	query := `SELECT COALESCE(SUM(size), 0)
		FROM file_entries
		WHERE folder_id = ? AND entry_type = 'file' AND deleted_at IS NULL`
	args := []any{folderID}
	if relativePath != "" {
		query += ` AND substr(relative_path, 1, length(?) + 1) = ? || '/'`
		args = append(args, relativePath, relativePath)
	}

	var size int64
	if err := s.db.QueryRow(query, args...).Scan(&size); err != nil {
		return 0, fmt.Errorf("计算文件夹大小: %w", err)
	}
	return size, nil
}

func (s *FolderStore) UpdateEntryHash(folderID int64, relativePath, contentHash string) error {
	if _, err := s.db.Exec(
		`UPDATE file_entries SET content_hash = ?
		 WHERE folder_id = ? AND relative_path = ? AND deleted_at IS NULL`,
		contentHash,
		folderID,
		relativePath,
	); err != nil {
		return fmt.Errorf("保存文件哈希: %w", err)
	}
	return nil
}

func (s *FolderStore) EntrySyncBaseline(folderID int64, relativePath string) (EntrySyncBaseline, bool, error) {
	var baseline EntrySyncBaseline
	var syncedSize sql.NullInt64
	var syncedModifiedAt sql.NullString
	err := s.db.QueryRow(
		`SELECT remote_entry_id, remote_revision, synced_content_hash, synced_size, synced_modified_at
		 FROM file_entries
		 WHERE folder_id = ? AND relative_path = ? AND deleted_at IS NULL`,
		folderID,
		relativePath,
	).Scan(
		&baseline.RemoteEntryID,
		&baseline.RemoteRevision,
		&baseline.ContentHash,
		&syncedSize,
		&syncedModifiedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return EntrySyncBaseline{}, false, nil
	}
	if err != nil {
		return EntrySyncBaseline{}, false, fmt.Errorf("读取同步基线: %w", err)
	}
	if baseline.RemoteEntryID == "" || baseline.RemoteRevision == 0 {
		return EntrySyncBaseline{}, false, nil
	}
	if syncedSize.Valid {
		baseline.SyncedSize = syncedSize.Int64
	}
	if syncedModifiedAt.Valid {
		baseline.SyncedModifiedAt = syncedModifiedAt.String
	}
	return baseline, true, nil
}

func (s *FolderStore) SaveEntrySyncBaseline(
	folderID int64,
	relativePath string,
	remoteEntryID string,
	remoteRevision uint64,
	contentHash string,
	size int64,
	modifiedAt string,
) error {
	result, err := s.db.Exec(
		`UPDATE file_entries
		 SET remote_entry_id = ?, remote_revision = ?, synced_content_hash = ?,
		     synced_size = ?, synced_modified_at = ?, sync_status = 'synced'
		 WHERE folder_id = ? AND relative_path = ? AND deleted_at IS NULL`,
		remoteEntryID,
		remoteRevision,
		contentHash,
		size,
		modifiedAt,
		folderID,
		relativePath,
	)
	if err != nil {
		return fmt.Errorf("保存同步基线: %w", err)
	}
	updated, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("确认同步基线: %w", err)
	}
	if updated == 0 {
		return os.ErrNotExist
	}
	return nil
}

func (s *FolderStore) SetEntrySyncStatus(folderID int64, relativePath, status string) error {
	if _, err := s.db.Exec(
		`UPDATE file_entries SET sync_status = ?
		 WHERE folder_id = ? AND relative_path = ? AND deleted_at IS NULL`,
		status,
		folderID,
		relativePath,
	); err != nil {
		return fmt.Errorf("更新同步状态: %w", err)
	}
	return nil
}

func (s *FolderStore) UploadBaselines(folderID int64) (map[string]EntrySyncBaseline, error) {
	rows, err := s.db.Query(
		`SELECT relative_path, remote_entry_id, remote_revision, synced_content_hash,
		        synced_size, synced_modified_at
		 FROM file_entries
		 WHERE folder_id = ? AND deleted_at IS NULL
		   AND remote_entry_id <> '' AND remote_revision > 0`,
		folderID,
	)
	if err != nil {
		return nil, fmt.Errorf("读取上传同步基线: %w", err)
	}
	defer rows.Close()

	baselines := make(map[string]EntrySyncBaseline)
	for rows.Next() {
		var relativePath string
		var baseline EntrySyncBaseline
		var syncedSize sql.NullInt64
		var syncedModifiedAt sql.NullString
		if err := rows.Scan(
			&relativePath,
			&baseline.RemoteEntryID,
			&baseline.RemoteRevision,
			&baseline.ContentHash,
			&syncedSize,
			&syncedModifiedAt,
		); err != nil {
			return nil, fmt.Errorf("读取上传同步基线: %w", err)
		}
		if syncedSize.Valid {
			baseline.SyncedSize = syncedSize.Int64
		}
		if syncedModifiedAt.Valid {
			baseline.SyncedModifiedAt = syncedModifiedAt.String
		}
		baselines[relativePath] = baseline
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("读取上传同步基线: %w", err)
	}
	return baselines, nil
}

func (s *FolderStore) MarkFolderEntriesDeleted(folderID int64) error {
	deletedAt := time.Now().UTC().Format(time.RFC3339Nano)
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("开始文件夹删除事务: %w", err)
	}
	defer tx.Rollback()

	_, err = tx.Exec(
		`UPDATE file_entries
		 SET sync_status = 'deleted', deleted_at = ?
		 WHERE folder_id = ? AND deleted_at IS NULL`,
		deletedAt,
		folderID,
	)
	if err != nil {
		return fmt.Errorf("标记文件夹内容已删除: %w", err)
	}
	if _, err := tx.Exec(
		`UPDATE folders SET indexed_at = ? WHERE id = ?`,
		deletedAt,
		folderID,
	); err != nil {
		return fmt.Errorf("更新索引时间: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交文件夹删除状态: %w", err)
	}
	return nil
}

func (s *FolderStore) ReplaceFolderIndex(folderID int64, rootPath string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("开始文件索引事务: %w", err)
	}
	defer tx.Rollback()

	scanID, indexedAt := newScanMarker()
	statement, err := prepareEntryUpsert(tx)
	if err != nil {
		return err
	}
	defer statement.Close()

	err = filepath.WalkDir(rootPath, func(path string, item os.DirEntry, walkErr error) error {
		if walkErr != nil {
			if path == rootPath {
				return walkErr
			}
			if item != nil && item.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if path == rootPath {
			return nil
		}

		entry, err := indexedEntryFromPath(rootPath, path, item)
		if err != nil {
			return nil
		}
		return upsertIndexedEntry(statement, folderID, entry, scanID)
	})
	if err != nil {
		return fmt.Errorf("扫描文件夹: %w", err)
	}

	if _, err := tx.Exec(
		`UPDATE file_entries
		 SET sync_status = 'deleted', deleted_at = ?
		 WHERE folder_id = ? AND last_seen_at <> ? AND deleted_at IS NULL`,
		indexedAt,
		folderID,
		scanID,
	); err != nil {
		return fmt.Errorf("标记已删除文件: %w", err)
	}
	if _, err := tx.Exec(
		`UPDATE folders SET indexed_at = ? WHERE id = ?`,
		indexedAt,
		folderID,
	); err != nil {
		return fmt.Errorf("更新索引时间: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交文件索引: %w", err)
	}
	return nil
}

func (s *FolderStore) RefreshDirectory(folderID int64, rootPath, directoryPath string, items []os.DirEntry) error {
	parentPath, err := filepath.Rel(rootPath, directoryPath)
	if err != nil {
		return fmt.Errorf("解析目录路径: %w", err)
	}
	if parentPath == "." {
		parentPath = ""
	} else {
		parentPath = filepath.ToSlash(parentPath)
	}

	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("开始目录索引事务: %w", err)
	}
	defer tx.Rollback()

	scanID, indexedAt := newScanMarker()
	statement, err := prepareEntryUpsert(tx)
	if err != nil {
		return err
	}
	defer statement.Close()

	for _, item := range items {
		path := filepath.Join(directoryPath, item.Name())
		entry, err := indexedEntryFromPath(rootPath, path, item)
		if err != nil {
			continue
		}
		if err := upsertIndexedEntry(statement, folderID, entry, scanID); err != nil {
			return err
		}
	}

	missingDirectories, err := missingDirectoryPaths(tx, folderID, parentPath, scanID)
	if err != nil {
		return err
	}
	for _, relativePath := range missingDirectories {
		if _, err := tx.Exec(
			`UPDATE file_entries
			 SET sync_status = 'deleted', deleted_at = ?
			 WHERE folder_id = ? AND deleted_at IS NULL
			   AND (relative_path = ? OR substr(relative_path, 1, length(?) + 1) = ? || '/')`,
			indexedAt,
			folderID,
			relativePath,
			relativePath,
			relativePath,
		); err != nil {
			return fmt.Errorf("标记已删除目录: %w", err)
		}
	}
	if _, err := tx.Exec(
		`UPDATE file_entries
		 SET sync_status = 'deleted', deleted_at = ?
		 WHERE folder_id = ? AND parent_path = ?
		   AND last_seen_at <> ? AND deleted_at IS NULL`,
		indexedAt,
		folderID,
		parentPath,
		scanID,
	); err != nil {
		return fmt.Errorf("标记已删除文件: %w", err)
	}
	if _, err := tx.Exec(
		`UPDATE folders SET indexed_at = ? WHERE id = ?`,
		indexedAt,
		folderID,
	); err != nil {
		return fmt.Errorf("更新索引时间: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交目录索引: %w", err)
	}
	return nil
}

func prepareEntryUpsert(tx *sql.Tx) (*sql.Stmt, error) {
	statement, err := tx.Prepare(`
		INSERT INTO file_entries(
			folder_id, relative_path, parent_path, name, entry_type,
			size, modified_at, sync_status, last_seen_at
		) VALUES(?, ?, ?, ?, ?, ?, ?, 'pending', ?)
		ON CONFLICT(folder_id, relative_path) DO UPDATE SET
			parent_path = excluded.parent_path,
			name = excluded.name,
			entry_type = excluded.entry_type,
			size = excluded.size,
			modified_at = excluded.modified_at,
			content_hash = CASE
				WHEN file_entries.deleted_at IS NULL
				 AND file_entries.size = excluded.size
				 AND file_entries.modified_at = excluded.modified_at
				THEN file_entries.content_hash
				ELSE NULL
			END,
			sync_status = CASE
				WHEN file_entries.deleted_at IS NULL
				 AND file_entries.size = excluded.size
				 AND file_entries.modified_at = excluded.modified_at
				THEN file_entries.sync_status
				ELSE 'pending'
			END,
			last_seen_at = excluded.last_seen_at,
			deleted_at = NULL
	`)
	if err != nil {
		return nil, fmt.Errorf("准备文件索引: %w", err)
	}
	return statement, nil
}

func missingDirectoryPaths(tx *sql.Tx, folderID int64, parentPath, scanID string) ([]string, error) {
	rows, err := tx.Query(
		`SELECT relative_path FROM file_entries
		 WHERE folder_id = ? AND parent_path = ? AND entry_type = 'directory'
		   AND last_seen_at <> ? AND deleted_at IS NULL`,
		folderID,
		parentPath,
		scanID,
	)
	if err != nil {
		return nil, fmt.Errorf("读取已删除目录: %w", err)
	}
	defer rows.Close()

	var paths []string
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err != nil {
			return nil, fmt.Errorf("读取已删除目录: %w", err)
		}
		paths = append(paths, path)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("读取已删除目录: %w", err)
	}
	return paths, nil
}

func newScanMarker() (string, string) {
	indexedAt := time.Now().UTC().Format(time.RFC3339Nano)
	marker := indexedAt + "-" + strconv.FormatUint(scanSequence.Add(1), 10)
	return marker, indexedAt
}

func upsertIndexedEntry(statement *sql.Stmt, folderID int64, entry indexedEntry, scanID string) error {
	_, err := statement.Exec(
		folderID,
		entry.RelativePath,
		entry.parentPath,
		entry.name,
		entry.entryType,
		entry.size,
		entry.modifiedAt,
		scanID,
	)
	if err != nil {
		return fmt.Errorf("保存文件索引 %q: %w", entry.RelativePath, err)
	}
	return nil
}

func indexedEntryFromPath(rootPath, path string, item os.DirEntry) (indexedEntry, error) {
	info, err := item.Info()
	if err != nil {
		return indexedEntry{}, err
	}
	relativePath, err := filepath.Rel(rootPath, path)
	if err != nil {
		return indexedEntry{}, err
	}
	parentPath := filepath.Dir(relativePath)
	if parentPath == "." {
		parentPath = ""
	}

	entryType := "file"
	size := info.Size()
	if item.Type()&os.ModeSymlink != 0 {
		entryType = "symlink"
	} else if item.IsDir() {
		entryType = "directory"
		size = 0
	}

	return indexedEntry{
		RelativePath: filepath.ToSlash(relativePath),
		parentPath:   filepath.ToSlash(parentPath),
		name:         item.Name(),
		entryType:    entryType,
		size:         size,
		modifiedAt:   info.ModTime().UTC().Format(time.RFC3339Nano),
	}, nil
}

func (s *FolderStore) MigrateFoldersJSON(configPath string) error {
	var migrated string
	err := s.db.QueryRow(
		`SELECT value FROM app_metadata WHERE key = 'folders_json_migrated'`,
	).Scan(&migrated)
	if err == nil {
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("读取迁移状态: %w", err)
	}

	data, err := os.ReadFile(configPath)
	if errors.Is(err, os.ErrNotExist) {
		return s.markFoldersJSONMigrated()
	}
	if err != nil {
		return fmt.Errorf("读取旧文件夹配置: %w", err)
	}

	var folders []Folder
	if err := json.Unmarshal(data, &folders); err != nil {
		return fmt.Errorf("解析旧文件夹配置: %w", err)
	}
	for _, folder := range folders {
		folder.Path = filepath.Clean(folder.Path)
		folderID, err := s.UpsertFolder(folder)
		if err != nil {
			return err
		}
		if info, err := os.Stat(folder.Path); err == nil && info.IsDir() {
			resolvedPath, err := filepath.EvalSymlinks(folder.Path)
			if err != nil {
				return fmt.Errorf("解析旧文件夹路径: %w", err)
			}
			if err := s.ReplaceFolderIndex(folderID, resolvedPath); err != nil {
				return err
			}
		}
	}
	return s.markFoldersJSONMigrated()
}

func (s *FolderStore) markFoldersJSONMigrated() error {
	_, err := s.db.Exec(
		`INSERT INTO app_metadata(key, value) VALUES('folders_json_migrated', '1')
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
	)
	if err != nil {
		return fmt.Errorf("保存迁移状态: %w", err)
	}
	return nil
}
