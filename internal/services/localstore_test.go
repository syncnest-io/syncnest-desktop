package services

import (
	"database/sql"
	"path/filepath"
	"testing"
)

func TestOpenFolderStoreMigratesVersionOneDatabase(t *testing.T) {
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

	store, err := openFolderStore(databasePath)
	if err != nil {
		t.Fatalf("open migrated store: %v", err)
	}
	t.Cleanup(func() {
		if err := store.db.Close(); err != nil {
			t.Errorf("close database: %v", err)
		}
	})

	var version int
	if err := store.db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != schemaVersion {
		t.Fatalf("schema version = %d, want %d", version, schemaVersion)
	}
	if _, err := store.db.Exec(`SELECT deleted_at FROM file_entries LIMIT 1`); err != nil {
		t.Fatalf("deleted_at column was not added: %v", err)
	}
	if _, err := store.db.Exec(`SELECT remote_entry_id, remote_revision, synced_content_hash, synced_size, synced_modified_at FROM file_entries LIMIT 1`); err != nil {
		t.Fatalf("sync baseline columns were not added: %v", err)
	}
	var remoteFolderID string
	if err := store.db.QueryRow(`SELECT remote_folder_id FROM folders LIMIT 1`).Scan(&remoteFolderID); err != sql.ErrNoRows {
		t.Fatalf("remote_folder_id column was not added: %v", err)
	}
}

func TestOpenFolderStorePromotesLegacyRootEntryIDToFolderID(t *testing.T) {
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

	store, err := openFolderStore(databasePath)
	if err != nil {
		t.Fatalf("open migrated store: %v", err)
	}
	t.Cleanup(func() { _ = store.db.Close() })
	folder, _, err := store.findFolder("/tmp/projects")
	if err != nil {
		t.Fatal(err)
	}
	if folder.RemoteFolderID != "42" {
		t.Fatalf("remote folder ID = %q, want 42", folder.RemoteFolderID)
	}
	if _, err := store.db.Exec(`SELECT remote_id FROM folders LIMIT 1`); err == nil {
		t.Fatal("legacy remote_id column still exists")
	}
}
