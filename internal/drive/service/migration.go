package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/syncnest-io/syncnest-desktop/internal/drive"
	"github.com/syncnest-io/syncnest-desktop/internal/drive/model"
	dbkit "github.com/syncnest-io/syncnest-desktop/pkg/db"
)

const foldersJSONMigratedKey = "folders_json_migrated"

func (s *FolderService) migrateFoldersJSON(configPath string, metadata drive.AppMetadataDAO) error {
	if _, migrated, err := metadataValue(metadata, foldersJSONMigratedKey); err != nil {
		return err
	} else if migrated {
		return nil
	}

	data, err := os.ReadFile(configPath)
	if errors.Is(err, os.ErrNotExist) {
		return setMetadata(metadata, foldersJSONMigratedKey, "1")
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
		folderID, err := s.folders.UpsertFolder(folder)
		if err != nil {
			return err
		}
		if info, err := os.Stat(folder.Path); err == nil && info.IsDir() {
			resolvedPath, err := filepath.EvalSymlinks(folder.Path)
			if err != nil {
				return fmt.Errorf("解析旧文件夹路径: %w", err)
			}
			if err := s.replaceFolderIndex(folderID, resolvedPath); err != nil {
				return err
			}
		}
	}
	return setMetadata(metadata, foldersJSONMigratedKey, "1")
}

func metadataValue(metadata drive.AppMetadataDAO, key string) (string, bool, error) {
	record, err := metadata.FindOne(
		context.Background(),
		&model.AppMetadataFilter{Key: dbkit.Eq(key)},
	)
	if dbkit.IsRecordNotFound(err) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return record.Value, true, nil
}

func setMetadata(metadata drive.AppMetadataDAO, key, value string) error {
	return metadata.Save(context.Background(), &model.AppMetadata{Key: key, Value: value})
}
