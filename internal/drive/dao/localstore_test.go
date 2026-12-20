package dao

import (
	"database/sql"
	"path/filepath"
	"reflect"
	"testing"

	dbkit "github.com/syncnest-io/syncnest-desktop/pkg/db"
)

func TestOpenLocalStoreInitializesCurrentSchema(t *testing.T) {
	store, err := openLocalStore(filepath.Join(t.TempDir(), "syncnest.db"))
	if err != nil {
		t.Fatalf("open local store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	assertTableColumns(t, store.DB(), "app_metadata", []string{"key", "value"})
	assertTableColumns(t, store.DB(), "folders", []string{
		"id", "name", "path", "added_at", "indexed_at", "remote_folder_id",
		"remote_revision", "remote_modified_at", "remote_change_cursor", "key_envelope",
	})
	assertTableColumns(t, store.DB(), "file_entries", []string{
		"id", "folder_id", "relative_path", "parent_path", "name", "entry_type",
		"size", "modified_at", "content_hash", "last_seen_at", "deleted_at",
		"sync_status", "remote_entry_id", "remote_revision", "synced_content_hash",
		"synced_size", "synced_modified_at",
	})
	assertTableColumns(t, store.DB(), "transfer_records", []string{
		"id", "direction", "root_path", "path", "relative_path", "name",
		"is_directory", "size", "transferred", "file_count", "folder_count",
		"existing_count", "state", "detail", "started_at", "finished_at",
	})
	assertIndexExists(t, store.DB(), "file_entries_parent_idx")
	assertIndexExists(t, store.DB(), "folders_remote_id_idx")
	assertIndexExists(t, store.DB(), "transfer_records_finished_at_idx")
	assertIndexExists(t, store.DB(), "transfer_records_filter_idx")
}

func TestOpenLocalStoreMigratesRemoteFolderColumns(t *testing.T) {
	dbConn, err := dbkit.OpenSQLite(filepath.Join(t.TempDir(), "syncnest.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := dbConn.Exec(`CREATE TABLE folders (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL,
		path TEXT UNIQUE,
		added_at TEXT NOT NULL,
		indexed_at TEXT,
		remote_folder_id TEXT NOT NULL DEFAULT '',
		remote_revision INTEGER NOT NULL DEFAULT 0
	)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := dbConn.Exec(`INSERT INTO folders(name, path, added_at, remote_folder_id, remote_revision)
		VALUES('Projects', '/tmp/projects', '2026-12-05T00:00:00Z', 'remote-projects', 7)`).Error; err != nil {
		t.Fatal(err)
	}

	store, err := newLocalStore(dbConn)
	if err != nil {
		t.Fatalf("migrate local store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	var remoteModifiedAt sql.NullString
	var cursor, revision uint64
	if err := store.DB().QueryRow(
		`SELECT remote_modified_at, remote_change_cursor, remote_revision FROM folders WHERE id = 1`,
	).Scan(&remoteModifiedAt, &cursor, &revision); err != nil {
		t.Fatal(err)
	}
	if remoteModifiedAt.Valid {
		t.Fatalf("remote modified at = %q, want NULL", remoteModifiedAt.String)
	}
	if cursor != 0 {
		t.Fatalf("remote change cursor = %d, want 0", cursor)
	}
	if revision != 7 {
		t.Fatalf("remote revision = %d, want 7", revision)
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

func assertIndexExists(t *testing.T, database *sql.DB, index string) {
	t.Helper()
	var got string
	if err := database.QueryRow(
		`SELECT name FROM sqlite_master WHERE type = 'index' AND name = ?`,
		index,
	).Scan(&got); err != nil {
		t.Fatalf("index %s not found: %v", index, err)
	}
}
