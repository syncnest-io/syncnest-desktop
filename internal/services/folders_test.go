package services

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAddFolderPersistsAndDeduplicates(t *testing.T) {
	tempDir := t.TempDir()
	folderPath := filepath.Join(tempDir, "Documents")
	if err := os.Mkdir(folderPath, 0o755); err != nil {
		t.Fatal(err)
	}

	service := &FolderService{configPath: filepath.Join(tempDir, "config", "folders.json")}
	first, err := service.addFolder(folderPath)
	if err != nil {
		t.Fatalf("add folder: %v", err)
	}
	second, err := service.addFolder(folderPath)
	if err != nil {
		t.Fatalf("add duplicate folder: %v", err)
	}

	if first.Path != second.Path {
		t.Fatalf("duplicate returned another path: %q != %q", first.Path, second.Path)
	}
	folders, err := service.ListFolders()
	if err != nil {
		t.Fatalf("list folders: %v", err)
	}
	if len(folders) != 1 {
		t.Fatalf("got %d folders, want 1", len(folders))
	}
	if folders[0].Name != "Documents" {
		t.Fatalf("got name %q, want Documents", folders[0].Name)
	}
}

func TestAddFolderRejectsFile(t *testing.T) {
	tempDir := t.TempDir()
	filePath := filepath.Join(tempDir, "notes.txt")
	if err := os.WriteFile(filePath, []byte("notes"), 0o600); err != nil {
		t.Fatal(err)
	}

	service := &FolderService{configPath: filepath.Join(tempDir, "folders.json")}
	if _, err := service.addFolder(filePath); err == nil {
		t.Fatal("expected a file path to be rejected")
	}
}

func TestListDirectoryReturnsFoldersFirst(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	if err := os.Mkdir(rootPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(rootPath, "Sources"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rootPath, "README.md"), []byte("syncnest"), 0o600); err != nil {
		t.Fatal(err)
	}

	service := &FolderService{configPath: filepath.Join(tempDir, "folders.json")}
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	listing, err := service.ListDirectory(rootPath, rootPath)
	if err != nil {
		t.Fatalf("list directory: %v", err)
	}
	if len(listing.Entries) != 2 {
		t.Fatalf("got %d entries, want 2", len(listing.Entries))
	}
	if !listing.Entries[0].IsDirectory || listing.Entries[0].Name != "Sources" {
		t.Fatalf("first entry = %#v, want Sources directory", listing.Entries[0])
	}
	if listing.Entries[1].Name != "README.md" || listing.Entries[1].Size != 8 {
		t.Fatalf("second entry = %#v, want README.md", listing.Entries[1])
	}
}

func TestListDirectoryRejectsPathOutsideRegisteredRoot(t *testing.T) {
	tempDir := t.TempDir()
	rootPath := filepath.Join(tempDir, "Workspace")
	outsidePath := filepath.Join(tempDir, "Outside")
	if err := os.Mkdir(rootPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(outsidePath, 0o755); err != nil {
		t.Fatal(err)
	}

	service := &FolderService{configPath: filepath.Join(tempDir, "folders.json")}
	if _, err := service.addFolder(rootPath); err != nil {
		t.Fatalf("add folder: %v", err)
	}
	if _, err := service.ListDirectory(rootPath, outsidePath); err == nil {
		t.Fatal("expected a path outside the registered root to be rejected")
	}
}
