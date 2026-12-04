package dao

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/syncnest-io/syncnest-desktop/internal/drive"
	"github.com/syncnest-io/syncnest-desktop/internal/drive/model"
)

const foldersJSONMigratedKey = "folders_json_migrated"

func MigrateFoldersJSON(configPath string, folders drive.FolderDAO, entries drive.FileEntryDAO, metadata drive.AppMetadataDAO) error {
	if _, migrated, err := metadata.Value(foldersJSONMigratedKey); err != nil {
		return err
	} else if migrated {
		return nil
	}

	data, err := os.ReadFile(configPath)
	if errors.Is(err, os.ErrNotExist) {
		return metadata.Set(foldersJSONMigratedKey, "1")
	}
	if err != nil {
		return fmt.Errorf("读取旧文件夹配置: %w", err)
	}

	var legacyFolders []model.Folder
	if err := json.Unmarshal(data, &legacyFolders); err != nil {
		return fmt.Errorf("解析旧文件夹配置: %w", err)
	}
	for _, folder := range legacyFolders {
		folder.Path = filepath.Clean(folder.Path)
		folderID, err := folders.UpsertFolder(folder)
		if err != nil {
			return err
		}
		if info, err := os.Stat(folder.Path); err == nil && info.IsDir() {
			resolvedPath, err := filepath.EvalSymlinks(folder.Path)
			if err != nil {
				return fmt.Errorf("解析旧文件夹路径: %w", err)
			}
			indexedAt, err := entries.ReplaceFolderIndex(folderID, resolvedPath)
			if err != nil {
				return err
			}
			if err := folders.SetIndexedAt(folderID, indexedAt); err != nil {
				return err
			}
		}
	}
	return metadata.Set(foldersJSONMigratedKey, "1")
}
