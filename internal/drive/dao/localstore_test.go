package dao

import (
	"database/sql"
	"path/filepath"
	"reflect"
	"testing"
)

func TestOpenLocalStoreMigratesVersionOneDatabase(t *testing.T) {
	databasePath := filepath.Join(t.TempDir(), "syncnest.db")
	db, err := sql.Open("sqlite", databasePath)
	if err != nil {
		t.Fatal(err)
	}
	statements := []string{
		`CREATE TABLE folders (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL,
			path TEXT NOT NULL UNIQUE,
			added_at TEXT NOT NULL,
			indexed_at TEXT
		)`,
		`CREATE TABLE file_entries (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			folder_id INTEGER NOT NULL REFERENCES folders(id) ON DELETE CASCADE,
			relative_path TEXT NOT NULL,
			parent_path TEXT NOT NULL,
			name TEXT NOT NULL,
			entry_type TEXT NOT NULL,
			size INTEGER NOT NULL,
			modified_at TEXT NOT NULL,
			content_hash TEXT,
			sync_status TEXT NOT NULL DEFAULT 'pending',
			last_seen_at TEXT NOT NULL,
			UNIQUE(folder_id, relative_path)
		)`,
		`PRAGMA user_version = 1`,
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			db.Close()
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	store, err := openLocalStore(databasePath)
	if err != nil {
		t.Fatalf("open migrated store: %v", err)
	}
	t.Cleanup(func() {
		if err := store.DB().Close(); err != nil {
			t.Errorf("close database: %v", err)
		}
	})

	var version int
	if err := store.DB().QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != schemaVersion {
		t.Fatalf("schema version = %d, want %d", version, schemaVersion)
	}
	if _, err := store.DB().Exec(`SELECT deleted_at FROM file_entries LIMIT 1`); err != nil {
		t.Fatalf("deleted_at column was not added: %v", err)
	}
	if _, err := store.DB().Exec(`SELECT remote_entry_id, remote_revision, synced_content_hash, synced_size, synced_modified_at FROM file_entries LIMIT 1`); err != nil {
		t.Fatalf("sync baseline columns were not added: %v", err)
	}
	var remoteFolderID string
	if err := store.DB().QueryRow(`SELECT remote_folder_id FROM folders LIMIT 1`).Scan(&remoteFolderID); err != sql.ErrNoRows {
		t.Fatalf("remote_folder_id column was not added: %v", err)
	}
	assertTableColumns(t, store.DB(), "folders", []string{
		"id", "name", "path", "added_at", "indexed_at", "remote_folder_id",
		"remote_revision", "remote_modified_at",
	})
	assertTableColumns(t, store.DB(), "file_entries", []string{
		"id", "folder_id", "relative_path", "parent_path", "name", "entry_type",
		"size", "modified_at", "content_hash", "last_seen_at", "deleted_at",
		"sync_status", "remote_entry_id", "remote_revision", "synced_content_hash",
		"synced_size", "synced_modified_at",
	})
}

func TestOpenLocalStorePromotesLegacyRootEntryIDToFolderID(t *testing.T) {
	databasePath := filepath.Join(t.TempDir(), "syncnest.db")
	database, err := sql.Open("sqlite", databasePath)
	if err != nil {
		t.Fatal(err)
	}
	statements := []string{
		`CREATE TABLE folders (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL,
			path TEXT NOT NULL UNIQUE,
			added_at TEXT NOT NULL,
			remote_id TEXT NOT NULL DEFAULT '',
			indexed_at TEXT
		)`,
		`INSERT INTO folders(name, path, added_at, remote_id)
		 VALUES('Projects', '/tmp/projects', '2026-12-03T10:00:00Z', '42')`,
		`PRAGMA user_version = 3`,
	}
	for _, statement := range statements {
		if _, err := database.Exec(statement); err != nil {
			database.Close()
			t.Fatal(err)
		}
	}
	if err := database.Close(); err != nil {
		t.Fatal(err)
	}

	store, err := openLocalStore(databasePath)
	if err != nil {
		t.Fatalf("open migrated store: %v", err)
	}
	t.Cleanup(func() { _ = store.DB().Close() })
	folder, _, err := newFolderDao(store).FindFolder("/tmp/projects")
	if err != nil {
		t.Fatal(err)
	}
	if folder.RemoteFolderID != "42" {
		t.Fatalf("remote folder ID = %q, want 42", folder.RemoteFolderID)
	}
	if _, err := store.DB().Exec(`SELECT remote_id FROM folders LIMIT 1`); err == nil {
		t.Fatal("legacy remote_id column still exists")
	}
}

func TestOpenLocalStoreReordersVersionFiveSchemaWithoutLosingData(t *testing.T) {
	databasePath := filepath.Join(t.TempDir(), "syncnest.db")
	database, err := sql.Open("sqlite", databasePath)
	if err != nil {
		t.Fatal(err)
	}
	statements := []string{
		`PRAGMA foreign_keys = ON`,
		`CREATE TABLE folders (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL,
			path TEXT NOT NULL UNIQUE,
			added_at TEXT NOT NULL,
			remote_folder_id TEXT NOT NULL DEFAULT '',
			indexed_at TEXT
		)`,
		`CREATE TABLE file_entries (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			folder_id INTEGER NOT NULL REFERENCES folders(id) ON DELETE CASCADE,
			relative_path TEXT NOT NULL,
			parent_path TEXT NOT NULL,
			name TEXT NOT NULL,
			entry_type TEXT NOT NULL CHECK (entry_type IN ('file', 'directory', 'symlink')),
			size INTEGER NOT NULL,
			modified_at TEXT NOT NULL,
			content_hash TEXT,
			sync_status TEXT NOT NULL DEFAULT 'pending',
			remote_entry_id TEXT NOT NULL DEFAULT '',
			remote_revision INTEGER NOT NULL DEFAULT 0,
			synced_content_hash TEXT NOT NULL DEFAULT '',
			synced_size INTEGER,
			synced_modified_at TEXT,
			last_seen_at TEXT NOT NULL,
			deleted_at TEXT,
			UNIQUE(folder_id, relative_path)
		)`,
		`CREATE INDEX file_entries_parent_idx ON file_entries(folder_id, parent_path)`,
		`INSERT INTO folders(id, name, path, added_at, remote_folder_id, indexed_at)
		 VALUES(7, 'Projects', '/tmp/projects', '2026-12-01T10:00:00Z', 'remote-folder', '2026-12-01T11:00:00Z')`,
		`INSERT INTO file_entries(
			id, folder_id, relative_path, parent_path, name, entry_type, size,
			modified_at, content_hash, sync_status, remote_entry_id, remote_revision,
			synced_content_hash, synced_size, synced_modified_at, last_seen_at, deleted_at
		) VALUES(
			11, 7, 'notes.txt', '', 'notes.txt', 'file', 12,
			'2026-12-01T10:30:00Z', 'local-hash', 'synced', 'remote-entry', 3,
			'remote-hash', 10, '2026-12-01T10:20:00Z', 'scan-1', NULL
		)`,
		`PRAGMA user_version = 5`,
	}
	for _, statement := range statements {
		if _, err := database.Exec(statement); err != nil {
			database.Close()
			t.Fatal(err)
		}
	}
	if err := database.Close(); err != nil {
		t.Fatal(err)
	}

	store, err := openLocalStore(databasePath)
	if err != nil {
		t.Fatalf("open migrated store: %v", err)
	}
	t.Cleanup(func() { _ = store.DB().Close() })

	var folderID, entryID, remoteRevision, syncedSize int64
	var name, remoteFolderID, indexedAt, relativePath, contentHash, syncStatus string
	var remoteEntryID, syncedContentHash, syncedModifiedAt, lastSeenAt string
	var deletedAt sql.NullString
	if err := store.DB().QueryRow(
		`SELECT f.ID, f.name, f.remote_folder_id, f.indexed_at,
		        e.ID, e.relative_path, e.content_hash, e.sync_status,
		        e.remote_entry_id, e.remote_revision, e.synced_content_hash,
		        e.synced_size, e.synced_modified_at, e.last_seen_at, e.deleted_at
		 FROM folders f JOIN file_entries e ON e.folder_id = f.ID`,
	).Scan(
		&folderID, &name, &remoteFolderID, &indexedAt,
		&entryID, &relativePath, &contentHash, &syncStatus,
		&remoteEntryID, &remoteRevision, &syncedContentHash,
		&syncedSize, &syncedModifiedAt, &lastSeenAt, &deletedAt,
	); err != nil {
		t.Fatal(err)
	}
	if folderID != 7 || name != "Projects" || remoteFolderID != "remote-folder" || indexedAt != "2026-12-01T11:00:00Z" ||
		entryID != 11 || relativePath != "notes.txt" || contentHash != "local-hash" || syncStatus != "synced" ||
		remoteEntryID != "remote-entry" || remoteRevision != 3 || syncedContentHash != "remote-hash" ||
		syncedSize != 10 || syncedModifiedAt != "2026-12-01T10:20:00Z" || lastSeenAt != "scan-1" || deletedAt.Valid {
		t.Fatal("migration changed stored folder or entry data")
	}
	var parentIndex string
	if err := store.DB().QueryRow(
		`SELECT name FROM sqlite_master WHERE type = 'index' AND name = 'file_entries_parent_idx'`,
	).Scan(&parentIndex); err != nil {
		t.Fatalf("parent index was not recreated: %v", err)
	}
	if _, err := store.DB().Exec(`DELETE FROM folders WHERE id = 7`); err != nil {
		t.Fatal(err)
	}
	var entries int
	if err := store.DB().QueryRow(`SELECT COUNT(*) FROM file_entries`).Scan(&entries); err != nil {
		t.Fatal(err)
	}
	if entries != 0 {
		t.Fatalf("entries after folder delete = %d, want 0", entries)
	}
}

func assertTableColumns(t *testing.T, database *sql.DB, table string, want []string) {
	t.Helper()
	rows, err := database.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()

	var got []string
	for rows.Next() {
		var id, notNull, primaryKey int
		var name, columnType string
		var defaultValue sql.NullString
		if err := rows.Scan(&id, &name, &columnType, &notNull, &defaultValue, &primaryKey); err != nil {
			t.Fatal(err)
		}
		got = append(got, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s columns = %v, want %v", table, got, want)
	}
}
