package service

import (
	"context"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"time"

	desktopv1 "github.com/syncnest-io/syncnest-desktop/pkg/proto/syncnest/desktop/v1"
)

func (r *serverFolderRegistrar) readRoot(root *desktopv1.Folder) (remoteFolder, error) {
	if root == nil || root.GetId() == "" {
		return remoteFolder{}, errIntegrity
	}
	result := remoteFolderFromProto(root)
	result.KeyEnvelope = root.GetKeyEnvelope()
	if err := r.vault.pin(result.ID, result.KeyEnvelope); err != nil {
		return remoteFolder{}, err
	}
	c, err := r.vault.cipher(result.ID)
	if errors.Is(err, errLocked) {
		result.Name = "已锁定的加密文件夹"
		return result, nil
	}
	if err != nil {
		return remoteFolder{}, err
	}
	result.Name, err = c.path(result.Name, true)
	return result, err
}

func (r *serverFolderRegistrar) accountEnvelope() ([]byte, error) {
	roots, err := r.listRoots(context.Background(), true)
	if err != nil {
		return nil, err
	}
	for _, root := range roots {
		if len(root.KeyEnvelope) > 0 {
			if _, err = r.vault.cipher(root.ID); err != nil {
				return nil, err
			}
			return root.KeyEnvelope, nil
		}
	}
	return nil, nil
}

func (s *FolderService) PrepareEncryption() (string, error) {
	r, ok := s.remote.(*serverFolderRegistrar)
	if !ok {
		return "", errors.New("未配置 SyncNest Server")
	}
	env, err := r.accountEnvelope()
	if err != nil || env != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(randomKey()), nil
}

func (s *FolderService) UnlockFolder(id, code string) error {
	r, ok := s.remote.(*serverFolderRegistrar)
	if !ok {
		return errors.New("未配置 SyncNest Server")
	}
	return r.vault.unlock(id, code)
}

func (s *FolderService) listedFolders() ([]Folder, error) {
	roots, err := s.folders.ListFoldersWithAvailability()
	if err != nil {
		return nil, err
	}
	if r, ok := s.remote.(*serverFolderRegistrar); ok {
		for i := range roots {
			if len(roots[i].KeyEnvelope) > 0 {
				_, err := r.vault.cipher(roots[i].RemoteFolderID)
				roots[i].Locked = err != nil
			}
		}
	}
	return roots, nil
}

func (r *serverFolderRegistrar) addEncryptedRoot(name, code string) (remoteFolder, error) {
	existing, err := r.accountEnvelope()
	if err != nil {
		return remoteFolder{}, err
	}
	if (existing == nil) != (code != "") {
		return remoteFolder{}, errors.New("密钥状态已变化，请重新添加")
	}
	env, c, err := makeEnvelope(existing, code)
	if err != nil {
		return remoteFolder{}, err
	}
	encrypted, err := c.path(name, false)
	if err != nil {
		return remoteFolder{}, err
	}
	return r.createRoot(context.Background(), encrypted, time.Time{}, env)
}

// A plaintext ancestor would upload every file of a nested encrypted root.
func (s *FolderService) checkRootOverlap(resolved, id string, encrypted bool) error {
	roots, err := s.folders.ListFolders()
	if err != nil {
		return err
	}
	for _, root := range roots {
		if !root.IsMounted() || (id != "" && root.RemoteFolderID == id) || (!encrypted && len(root.KeyEnvelope) == 0) {
			continue
		}
		existing, err := filepath.EvalSymlinks(root.Path)
		if errors.Is(err, os.ErrNotExist) {
			existing = filepath.Clean(root.Path)
		} else if err != nil {
			return err
		}
		if containsRoot(existing, resolved) || containsRoot(resolved, existing) {
			return errors.New("加密同步目录不能与其他同步目录重叠，请选择独立目录")
		}
	}
	return nil
}
func containsRoot(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	if err == nil && filepath.IsLocal(rel) {
		return true
	}
	info, err := os.Stat(parent)
	if err != nil {
		return false
	}
	for {
		current, err := os.Stat(child)
		if err == nil && os.SameFile(info, current) {
			return true
		}
		next := filepath.Dir(child)
		if next == child {
			return false
		}
		child = next
	}
}
