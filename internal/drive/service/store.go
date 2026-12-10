package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/syncnest-io/syncnest-desktop/internal/drive"
	"github.com/syncnest-io/syncnest-desktop/internal/drive/model"
	dbkit "github.com/syncnest-io/syncnest-desktop/pkg/db"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type folderStore struct {
	dao drive.FolderDAO
}

type fileEntryStore struct {
	dao drive.FileEntryDAO
}

type indexedEntry struct {
	relativePath string
	parentPath   string
	name         string
	entryType    string
	size         int64
	modifiedAt   string
}

type indexedEntryDetails struct {
	contentHash string
	syncStatus  string
	indexedAt   string
}

type deletedEntrySyncState struct {
	relativePath string
	name         string
	entryType    string
}

type folderMountChange struct {
	id   int64
	path string
}

var scanSequence atomic.Uint64

func newFolderStore(dao drive.FolderDAO) *folderStore {
	return &folderStore{dao: dao}
}

func newFileEntryStore(dao drive.FileEntryDAO) *fileEntryStore {
	return &fileEntryStore{dao: dao}
}

func (s *folderStore) Close() error {
	return s.dao.Close()
}

func (s *folderStore) DB() *sql.DB {
	provider, ok := s.dao.(interface{ DB() *sql.DB })
	if !ok {
		return nil
	}
	return provider.DB()
}

func (s *folderStore) ListFolders() ([]Folder, error) {
	records, err := s.dao.Find(
		context.Background(),
		nil,
		dbkit.WithOrder("-added_at", []string{"added_at"}),
	)
	if err != nil {
		return nil, fmt.Errorf("读取文件夹列表: %w", err)
	}

	folders := make([]Folder, 0, len(records))
	for _, folder := range records {
		folders = append(folders, *folder)
	}
	return folders, nil
}

func (s *folderStore) ListFoldersWithAvailability() ([]Folder, error) {
	folders, err := s.ListFolders()
	if err != nil {
		return nil, err
	}
	for index := range folders {
		if !folders[index].IsMounted() {
			continue
		}
		info, statErr := os.Stat(folders[index].Path)
		folders[index].Available = statErr == nil && info.IsDir()
	}
	return folders, nil
}

func (s *folderStore) FindFolder(path string) (Folder, int64, error) {
	record, err := s.dao.FindOne(context.Background(), &model.FolderFilter{Path: dbkit.Eq(path)})
	if dbkit.IsRecordNotFound(err) {
		return Folder{}, 0, os.ErrNotExist
	}
	if err != nil {
		return Folder{}, 0, fmt.Errorf("读取文件夹: %w", err)
	}
	return *record, record.ID, nil
}

func (s *folderStore) FindFolderByRemoteID(remoteFolderID string) (Folder, int64, error) {
	record, err := s.dao.FindOne(context.Background(), &model.FolderFilter{RemoteFolderID: dbkit.Eq(remoteFolderID)})
	if dbkit.IsRecordNotFound(err) {
		return Folder{}, 0, os.ErrNotExist
	}
	if err != nil {
		return Folder{}, 0, fmt.Errorf("读取远程文件夹: %w", err)
	}
	return *record, record.ID, nil
}

func (s *folderStore) UpsertFolder(folder Folder) (int64, error) {
	err := s.dao.Create(
		context.Background(),
		&folder,
		dbkit.WithClauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "path"}},
			DoNothing: true,
		}),
	)
	if err != nil {
		return 0, fmt.Errorf("保存文件夹: %w", err)
	}

	_, id, err := s.FindFolder(folder.Path)
	return id, err
}

func (s *folderStore) RenameFolder(id int64, folder remoteFolder) error {
	updated, err := s.dao.Update(context.Background(), &model.FolderFilter{ID: dbkit.Eq(id)}, map[string]any{
		"name":               folder.Name,
		"remote_revision":    folder.Revision,
		"remote_modified_at": nullableTime(folder.ModifiedAt),
	})
	if err != nil {
		return fmt.Errorf("修改文件夹名称: %w", err)
	}
	if updated == 0 {
		return os.ErrNotExist
	}
	return nil
}

func (s *folderStore) DeleteFolder(id int64) error {
	if _, err := s.dao.Delete(context.Background(), &model.FolderFilter{ID: dbkit.Eq(id)}); err != nil {
		return fmt.Errorf("删除文件夹记录: %w", err)
	}
	return nil
}

func (s *folderStore) MountFolder(remoteFolderID, path string) (Folder, int64, error) {
	updated, err := s.dao.Update(context.Background(), &model.FolderFilter{RemoteFolderID: dbkit.Eq(remoteFolderID)}, map[string]any{
		"path":       path,
		"indexed_at": nil,
	})
	if err != nil {
		return Folder{}, 0, fmt.Errorf("关联本地文件夹: %w", err)
	}
	if updated == 0 {
		return Folder{}, 0, os.ErrNotExist
	}
	return s.FindFolderByRemoteID(remoteFolderID)
}

func (s *folderStore) DetachFolder(id int64) error {
	updated, err := s.dao.Update(context.Background(), &model.FolderFilter{ID: dbkit.Eq(id)}, map[string]any{
		"path":       nil,
		"indexed_at": nil,
	})
	if err != nil {
		return fmt.Errorf("解除文件夹关联: %w", err)
	}
	if updated == 0 {
		return os.ErrNotExist
	}
	return nil
}

func (s *folderStore) SetIndexedAt(id int64, indexedAt string) error {
	updated, err := s.dao.Update(context.Background(), &model.FolderFilter{ID: dbkit.Eq(id)}, map[string]any{
		"indexed_at": indexedAt,
	})
	if err != nil {
		return fmt.Errorf("更新索引时间: %w", err)
	}
	if updated == 0 {
		return os.ErrNotExist
	}
	return nil
}

func (s *folderStore) SetRemoteChangeCursor(id int64, cursor uint64) error {
	updated, err := s.dao.Update(context.Background(), &model.FolderFilter{ID: dbkit.Eq(id)}, map[string]any{
		"remote_change_cursor": cursor,
	})
	if err != nil {
		return fmt.Errorf("保存远程变更游标: %w", err)
	}
	if updated == 0 {
		return os.ErrNotExist
	}
	return nil
}

func (s *folderStore) DeleteFolderByRemoteID(remoteFolderID string) (folderMountChange, error) {
	record, err := s.dao.FindOne(context.Background(), &model.FolderFilter{RemoteFolderID: dbkit.Eq(remoteFolderID)})
	if dbkit.IsRecordNotFound(err) {
		return folderMountChange{}, os.ErrNotExist
	}
	if err != nil {
		return folderMountChange{}, fmt.Errorf("读取本地挂载: %w", err)
	}
	if err := s.DeleteFolder(record.ID); err != nil {
		return folderMountChange{}, err
	}
	return folderMountChange{id: record.ID, path: record.Path}, nil
}

func (s *folderStore) ReconcileRemoteFolders(remoteFolders []remoteFolder) ([]folderMountChange, error) {
	removed := make([]folderMountChange, 0)
	err := s.dao.Transaction(context.Background(), func(tx *gorm.DB) error {
		type storedFolder struct {
			ID   int64
			Path sql.NullString
		}
		stored := make(map[string]storedFolder)
		rows, err := tx.Raw(`SELECT id, path, remote_folder_id FROM folders WHERE remote_folder_id <> ''`).Rows()
		if err != nil {
			return fmt.Errorf("读取本地同步文件夹: %w", err)
		}
		for rows.Next() {
			var item storedFolder
			var remoteFolderID string
			if err := rows.Scan(&item.ID, &item.Path, &remoteFolderID); err != nil {
				rows.Close()
				return fmt.Errorf("读取本地同步文件夹: %w", err)
			}
			stored[remoteFolderID] = item
		}
		if err := rows.Close(); err != nil {
			return fmt.Errorf("关闭本地同步文件夹结果: %w", err)
		}

		seen := make(map[string]struct{}, len(remoteFolders))
		for _, folder := range remoteFolders {
			if folder.ID == "" || folder.Revision == 0 {
				return errors.New("SyncNest Server 返回了无效的同步文件夹")
			}
			seen[folder.ID] = struct{}{}
			if item, ok := stored[folder.ID]; ok {
				result := tx.Model(&model.Folder{}).Where("id = ?", item.ID).Updates(map[string]any{
					"name": folder.Name, "remote_revision": folder.Revision,
					"remote_modified_at": nullableTime(folder.ModifiedAt),
				})
				if result.Error != nil {
					return fmt.Errorf("更新同步文件夹: %w", result.Error)
				}
				continue
			}
			addedAt := folder.ModifiedAt
			if addedAt.IsZero() {
				addedAt = time.Now()
			}
			result := tx.Exec(
				`INSERT INTO folders(name, path, added_at, remote_folder_id, remote_revision, remote_modified_at)
				 VALUES(?, NULL, ?, ?, ?, ?)`,
				folder.Name, addedAt.Format(time.RFC3339), folder.ID, folder.Revision, nullableTime(folder.ModifiedAt),
			)
			if result.Error != nil {
				return fmt.Errorf("添加远程同步文件夹: %w", result.Error)
			}
		}

		for remoteFolderID, item := range stored {
			if _, ok := seen[remoteFolderID]; ok {
				continue
			}
			if err := tx.Delete(&model.Folder{}, item.ID).Error; err != nil {
				return fmt.Errorf("移除已删除的同步文件夹: %w", err)
			}
			removed = append(removed, folderMountChange{id: item.ID, path: item.Path.String})
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("同步文件夹列表: %w", err)
	}
	return removed, nil
}

func nullableTime(value time.Time) any {
	if value.IsZero() {
		return nil
	}
	return value.Format(time.RFC3339Nano)
}

func (s *fileEntryStore) EntryDetails(folderID int64, relativePath string) (indexedEntryDetails, error) {
	record, err := s.dao.FindOne(context.Background(), activeEntryFilter(folderID, relativePath))
	if dbkit.IsRecordNotFound(err) {
		return indexedEntryDetails{}, os.ErrNotExist
	}
	if err != nil {
		return indexedEntryDetails{}, fmt.Errorf("读取文件索引详情: %w", err)
	}
	return indexedEntryDetails{
		contentHash: record.ContentHash.String,
		syncStatus:  record.SyncStatus,
		indexedAt:   record.LastSeenAt,
	}, nil
}

func (s *fileEntryStore) DirectorySize(folderID int64, relativePath string) (int64, error) {
	query := `SELECT COALESCE(SUM(size), 0) FROM file_entries
		WHERE folder_id = ? AND entry_type = 'file' AND deleted_at IS NULL`
	args := []any{folderID}
	if relativePath != "" {
		query += ` AND substr(relative_path, 1, length(?) + 1) = ? || '/'`
		args = append(args, relativePath, relativePath)
	}

	var size int64
	err := s.dao.Transaction(context.Background(), func(tx *gorm.DB) error {
		return tx.Raw(query, args...).Scan(&size).Error
	})
	if err != nil {
		return 0, fmt.Errorf("计算文件夹大小: %w", err)
	}
	return size, nil
}

func (s *fileEntryStore) UpdateEntryHash(folderID int64, relativePath, contentHash string) error {
	if _, err := s.dao.Update(context.Background(), activeEntryFilter(folderID, relativePath), map[string]any{"content_hash": contentHash}); err != nil {
		return fmt.Errorf("保存文件哈希: %w", err)
	}
	return nil
}

func (s *fileEntryStore) EntrySyncBaseline(folderID int64, relativePath string) (entrySyncBaseline, bool, error) {
	record, err := s.dao.FindOne(context.Background(), activeEntryFilter(folderID, relativePath))
	if dbkit.IsRecordNotFound(err) {
		return entrySyncBaseline{}, false, nil
	}
	if err != nil {
		return entrySyncBaseline{}, false, fmt.Errorf("读取同步基线: %w", err)
	}
	baseline := syncBaseline(record)
	if baseline.RemoteEntryID == "" || baseline.RemoteRevision == 0 {
		return entrySyncBaseline{}, false, nil
	}
	return baseline, true, nil
}

func (s *fileEntryStore) ActiveEntrySyncBaseline(folderID int64, relativePath string) (entrySyncBaseline, string, bool, error) {
	record, err := s.dao.FindOne(context.Background(), activeEntryFilter(folderID, relativePath))
	if dbkit.IsRecordNotFound(err) {
		return entrySyncBaseline{}, "", false, nil
	}
	if err != nil {
		return entrySyncBaseline{}, "", false, fmt.Errorf("读取活动条目同步基线: %w", err)
	}
	baseline := syncBaseline(record)
	if baseline.RemoteEntryID == "" || baseline.RemoteRevision == 0 {
		return entrySyncBaseline{}, record.EntryType, false, nil
	}
	return baseline, record.EntryType, true, nil
}

func (s *fileEntryStore) DeletedEntrySyncBaseline(folderID int64, relativePath string) (entrySyncBaseline, string, string, bool, error) {
	record, err := s.dao.FindOne(context.Background(), &model.FileEntryFilter{
		FolderID:     dbkit.Eq(folderID),
		RelativePath: dbkit.Eq(relativePath),
		DeletedAt:    dbkit.NewF[string]([]string{"%s IS NOT NULL"}),
	})
	if dbkit.IsRecordNotFound(err) {
		return entrySyncBaseline{}, "", "", false, nil
	}
	if err != nil {
		return entrySyncBaseline{}, "", "", false, fmt.Errorf("读取已删除条目同步基线: %w", err)
	}
	baseline := syncBaseline(record)
	if baseline.RemoteEntryID == "" || baseline.RemoteRevision == 0 {
		return entrySyncBaseline{}, record.EntryType, record.SyncStatus, false, nil
	}
	return baseline, record.EntryType, record.SyncStatus, true, nil
}

func (s *fileEntryStore) DeletedEntriesInDirectory(folderID int64, parentPath string) ([]deletedEntrySyncState, error) {
	var records []model.FileEntry
	err := s.dao.Transaction(context.Background(), func(tx *gorm.DB) error {
		return tx.Where(
			"folder_id = ? AND parent_path = ? AND deleted_at IS NOT NULL AND remote_entry_id <> '' AND remote_revision > 0",
			folderID,
			parentPath,
		).Find(&records).Error
	})
	if err != nil {
		return nil, fmt.Errorf("读取待确认删除条目: %w", err)
	}

	states := make([]deletedEntrySyncState, 0, len(records))
	for _, record := range records {
		states = append(states, deletedEntrySyncState{
			relativePath: record.RelativePath,
			name:         record.Name,
			entryType:    record.EntryType,
		})
	}
	return states, nil
}

func (s *fileEntryStore) SetDeletedEntrySyncStatus(folderID int64, relativePath, status string) error {
	filter := &model.FileEntryFilter{
		FolderID:     dbkit.Eq(folderID),
		RelativePath: dbkit.Eq(relativePath),
		DeletedAt:    dbkit.NewF[string]([]string{"%s IS NOT NULL"}),
	}
	if _, err := s.dao.Update(context.Background(), filter, map[string]any{"sync_status": status}); err != nil {
		return fmt.Errorf("更新已删除条目同步状态: %w", err)
	}
	return nil
}

func (s *fileEntryStore) AcknowledgeEntryDeletion(folderID int64, relativePath string, directory bool) error {
	return s.dao.Transaction(context.Background(), func(tx *gorm.DB) error {
		query := tx.Where("folder_id = ? AND relative_path = ? AND deleted_at IS NOT NULL", folderID, relativePath)
		if directory {
			query = tx.Where(
				"folder_id = ? AND deleted_at IS NOT NULL AND (relative_path = ? OR substr(relative_path, 1, length(?) + 1) = ? || '/')",
				folderID, relativePath, relativePath, relativePath,
			)
		}
		if err := query.Delete(&model.FileEntry{}).Error; err != nil {
			return fmt.Errorf("清理已同步删除条目: %w", err)
		}
		return nil
	})
}

func (s *fileEntryStore) RemoveRemoteDeletedEntry(folderID int64, relativePath string, directory bool) error {
	return s.dao.Transaction(context.Background(), func(tx *gorm.DB) error {
		query := tx.Where("folder_id = ? AND relative_path = ?", folderID, relativePath)
		if directory {
			query = tx.Where(
				"folder_id = ? AND (relative_path = ? OR substr(relative_path, 1, length(?) + 1) = ? || '/')",
				folderID, relativePath, relativePath, relativePath,
			)
		}
		if err := query.Delete(&model.FileEntry{}).Error; err != nil {
			return fmt.Errorf("清理远程已删除条目: %w", err)
		}
		return nil
	})
}

func (s *fileEntryStore) SaveEntrySyncBaseline(
	folderID int64,
	relativePath string,
	remoteEntryID string,
	remoteRevision uint64,
	contentHash string,
	size int64,
	modifiedAt string,
) error {
	updated, err := s.dao.Update(context.Background(), activeEntryFilter(folderID, relativePath), map[string]any{
		"remote_entry_id": remoteEntryID, "remote_revision": remoteRevision,
		"synced_content_hash": contentHash, "synced_size": size,
		"synced_modified_at": modifiedAt, "sync_status": "synced",
	})
	if err != nil {
		return fmt.Errorf("保存同步基线: %w", err)
	}
	if updated == 0 {
		return os.ErrNotExist
	}
	return nil
}

func (s *fileEntryStore) SetEntrySyncStatus(folderID int64, relativePath, status string) error {
	if _, err := s.dao.Update(context.Background(), activeEntryFilter(folderID, relativePath), map[string]any{"sync_status": status}); err != nil {
		return fmt.Errorf("更新同步状态: %w", err)
	}
	return nil
}

func (s *fileEntryStore) UploadBaselines(folderID int64) (map[string]entrySyncBaseline, error) {
	records, err := s.dao.Find(
		context.Background(),
		&model.FileEntryFilter{
			FolderID:       dbkit.Eq(folderID),
			DeletedAt:      dbkit.NewF[string]([]string{"%s IS NULL"}),
			RemoteEntryID:  dbkit.NotEq(""),
			RemoteRevision: dbkit.Gt(uint64(0)),
		},
	)
	if err != nil {
		return nil, fmt.Errorf("读取上传同步基线: %w", err)
	}

	baselines := make(map[string]entrySyncBaseline, len(records))
	for _, record := range records {
		baselines[record.RelativePath] = syncBaseline(record)
	}
	return baselines, nil
}

func syncBaseline(record *model.FileEntry) entrySyncBaseline {
	return entrySyncBaseline{
		RemoteEntryID: record.RemoteEntryID, RemoteRevision: record.RemoteRevision,
		ContentHash: record.SyncedContentHash, SyncedSize: record.SyncedSize.Int64,
		SyncedModifiedAt: record.SyncedModifiedAt.String,
	}
}

func (s *fileEntryStore) DeleteFolderEntries(folderID int64) error {
	if _, err := s.dao.Delete(context.Background(), &model.FileEntryFilter{FolderID: dbkit.Eq(folderID)}); err != nil {
		return fmt.Errorf("清理文件夹索引: %w", err)
	}
	return nil
}

func (s *fileEntryStore) MarkFolderEntriesDeleted(folderID int64) (string, error) {
	deletedAt := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := s.dao.Update(context.Background(), activeFolderEntriesFilter(folderID), map[string]any{
		"sync_status": "deleted", "deleted_at": deletedAt,
	})
	if err != nil {
		return "", fmt.Errorf("标记文件夹内容已删除: %w", err)
	}
	return deletedAt, nil
}

func activeEntryFilter(folderID int64, relativePath string) *model.FileEntryFilter {
	filter := activeFolderEntriesFilter(folderID)
	filter.RelativePath = dbkit.Eq(relativePath)
	return filter
}

func activeFolderEntriesFilter(folderID int64) *model.FileEntryFilter {
	return &model.FileEntryFilter{
		FolderID:  dbkit.Eq(folderID),
		DeletedAt: dbkit.NewF[string]([]string{"%s IS NULL"}),
	}
}

func (s *fileEntryStore) ReplaceFolderIndex(folderID int64, rootPath string) (string, error) {
	scanID, indexedAt := newScanMarker()
	err := s.dao.Transaction(context.Background(), func(tx *gorm.DB) error {
		err := filepath.WalkDir(rootPath, func(path string, item os.DirEntry, walkErr error) error {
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
			if isSyncNestInternalPath(rootPath, path) {
				if item.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			entry, err := indexedEntryFromPath(rootPath, path, item)
			if err != nil {
				return nil
			}
			return upsertIndexedEntry(tx, folderID, entry, scanID)
		})
		if err != nil {
			return fmt.Errorf("扫描文件夹: %w", err)
		}
		result := tx.Exec(
			`UPDATE file_entries SET sync_status = 'deleted', deleted_at = ?
			 WHERE folder_id = ? AND last_seen_at <> ? AND deleted_at IS NULL`,
			indexedAt, folderID, scanID,
		)
		if result.Error != nil {
			return fmt.Errorf("标记已删除文件: %w", result.Error)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return indexedAt, nil
}

func (s *fileEntryStore) RefreshDirectory(folderID int64, rootPath, directoryPath string, items []os.DirEntry) (string, error) {
	parentPath, err := filepath.Rel(rootPath, directoryPath)
	if err != nil {
		return "", fmt.Errorf("解析目录路径: %w", err)
	}
	if parentPath == "." {
		parentPath = ""
	} else {
		parentPath = filepath.ToSlash(parentPath)
	}

	scanID, indexedAt := newScanMarker()
	err = s.dao.Transaction(context.Background(), func(tx *gorm.DB) error {
		for _, item := range items {
			if isSyncNestInternalName(item.Name()) {
				continue
			}
			path := filepath.Join(directoryPath, item.Name())
			entry, err := indexedEntryFromPath(rootPath, path, item)
			if err != nil {
				continue
			}
			if err := upsertIndexedEntry(tx, folderID, entry, scanID); err != nil {
				return err
			}
		}

		missingDirectories, err := missingDirectoryPaths(tx, folderID, parentPath, scanID)
		if err != nil {
			return err
		}
		for _, relativePath := range missingDirectories {
			result := tx.Exec(
				`UPDATE file_entries SET sync_status = 'deleted', deleted_at = ?
				 WHERE folder_id = ? AND deleted_at IS NULL
				 AND (relative_path = ? OR substr(relative_path, 1, length(?) + 1) = ? || '/')`,
				indexedAt, folderID, relativePath, relativePath, relativePath,
			)
			if result.Error != nil {
				return fmt.Errorf("标记已删除目录: %w", result.Error)
			}
		}
		result := tx.Exec(
			`UPDATE file_entries SET sync_status = 'deleted', deleted_at = ?
			 WHERE folder_id = ? AND parent_path = ? AND last_seen_at <> ? AND deleted_at IS NULL`,
			indexedAt, folderID, parentPath, scanID,
		)
		if result.Error != nil {
			return fmt.Errorf("标记已删除文件: %w", result.Error)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return indexedAt, nil
}

func missingDirectoryPaths(tx *gorm.DB, folderID int64, parentPath, scanID string) ([]string, error) {
	rows, err := tx.Raw(
		`SELECT relative_path FROM file_entries
		 WHERE folder_id = ? AND parent_path = ? AND entry_type = 'directory'
		 AND last_seen_at <> ? AND deleted_at IS NULL`,
		folderID, parentPath, scanID,
	).Rows()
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

func upsertIndexedEntry(tx *gorm.DB, folderID int64, entry indexedEntry, scanID string) error {
	result := tx.Exec(`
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
				THEN file_entries.content_hash ELSE NULL END,
			sync_status = CASE
				WHEN file_entries.deleted_at IS NULL
				 AND file_entries.size = excluded.size
				 AND file_entries.modified_at = excluded.modified_at
				THEN file_entries.sync_status ELSE 'pending' END,
			last_seen_at = excluded.last_seen_at,
			deleted_at = NULL`,
		folderID, entry.relativePath, entry.parentPath, entry.name, entry.entryType,
		entry.size, entry.modifiedAt, scanID,
	)
	if result.Error != nil {
		return fmt.Errorf("保存文件索引 %q: %w", entry.relativePath, result.Error)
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
		relativePath: filepath.ToSlash(relativePath),
		parentPath:   filepath.ToSlash(parentPath),
		name:         item.Name(), entryType: entryType, size: size,
		modifiedAt: info.ModTime().UTC().Format(time.RFC3339Nano),
	}, nil
}
