package service

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSyncNestInternalRelativePath(t *testing.T) {
	for _, path := range []string{
		".syncnest",
		".syncnest/download-123/file.bin",
		"Documents/.syncnest/preview.png",
	} {
		if !isSyncNestInternalRelativePath(path) {
			t.Fatalf("path %q was not recognized as internal", path)
		}
	}
	for _, path := range []string{"Documents", ".syncnested/file.bin", "notes.syncnest"} {
		if isSyncNestInternalRelativePath(path) {
			t.Fatalf("path %q was incorrectly recognized as internal", path)
		}
	}
}

func TestEnsureSyncNestInternalDirectoryRejectsSymlink(t *testing.T) {
	rootPath := t.TempDir()
	targetPath := t.TempDir()
	if err := os.Symlink(targetPath, filepath.Join(rootPath, syncNestInternalDirectoryName)); err != nil {
		t.Skipf("create symlink: %v", err)
	}
	if _, err := ensureSyncNestInternalDirectory(rootPath); err == nil {
		t.Fatal("expected internal directory symlink to be rejected")
	}
}
