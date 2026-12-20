package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	devicecrypto "github.com/syncnest-io/syncnest-desktop/internal/crypto"
	desktopv1 "github.com/syncnest-io/syncnest-desktop/pkg/proto/syncnest/desktop/v1"
)

type pairedFolderKeyBundle struct {
	Version uint32            `json:"version"`
	Folders []pairedFolderKey `json:"folders"`
}

type pairedFolderKey struct {
	FolderID string `json:"folder_id"`
	Key      []byte `json:"key"`
}

func (r *serverFolderRegistrar) authClient() (desktopv1.DesktopAuthServiceClient, string, error) {
	serverURL := r.credentials.ServerURL()
	if serverURL == "" {
		return nil, "", errNotAuthenticated
	}
	token, err := r.credentials.AccessToken(context.Background())
	if err != nil {
		return nil, "", err
	}
	transport := connecthttp.NewTransport(r.httpClient, serverURL)
	return desktopv1.NewDesktopAuthServiceClient(connect.NewClient(transport)), token, nil
}

func (r *serverFolderRegistrar) deviceKeys() (*devicecrypto.KeyPair, error) {
	return devicecrypto.LoadOrCreate(r.credentials.ServerURL())
}

func (r *serverFolderRegistrar) beginDevicePairing(ctx context.Context) (string, time.Time, error) {
	client, token, err := r.authClient()
	if err != nil {
		return "", time.Time{}, err
	}
	keys, err := r.deviceKeys()
	if err != nil {
		return "", time.Time{}, err
	}
	requestContext, cancel := context.WithTimeout(ctx, serverRequestTimeout)
	defer cancel()
	callContext, callInfo := connect.NewClientContext(requestContext)
	callInfo.RequestHeader().Set("Authorization", "Bearer "+token)
	response, err := client.BeginDevicePairing(callContext, &desktopv1.BeginDevicePairingRequest{
		DeviceEncryptionPublicKey: keys.EncryptionPublicKey(),
		DeviceSigningPublicKey:    keys.SigningPublicKey(),
	})
	if err != nil {
		return "", time.Time{}, mapDevicePairingError(err)
	}
	return response.GetPairingId(), response.GetExpiresAt().AsTime(), nil
}

func (r *serverFolderRegistrar) approveDevicePairing(ctx context.Context, pairingID string) error {
	client, token, err := r.authClient()
	if err != nil {
		return err
	}
	keys, err := r.deviceKeys()
	if err != nil {
		return err
	}
	requestContext, cancel := context.WithTimeout(ctx, serverRequestTimeout)
	defer cancel()
	callContext, callInfo := connect.NewClientContext(requestContext)
	callInfo.RequestHeader().Set("Authorization", "Bearer "+token)
	target, err := client.GetDevicePairing(callContext, &desktopv1.GetDevicePairingRequest{PairingId: pairingID})
	if err != nil {
		return mapDevicePairingError(err)
	}
	folders := r.vault.exportDeviceKeys()
	bundle := pairedFolderKeyBundle{Version: 1, Folders: make([]pairedFolderKey, 0, len(folders))}
	for folderID, key := range folders {
		bundle.Folders = append(bundle.Folders, pairedFolderKey{FolderID: folderID, Key: key})
	}
	plain, err := json.Marshal(bundle)
	if err != nil {
		return err
	}
	encrypted, err := devicecrypto.Seal(target.GetTargetEncryptionPublicKey(), plain, []byte("syncnest/device-pairing/"+pairingID))
	if err != nil {
		return err
	}
	signature := devicecrypto.Sign(keys.SigningPrivate, append([]byte(pairingID+"\x00"), encrypted...))
	callContext, callInfo = connect.NewClientContext(requestContext)
	callInfo.RequestHeader().Set("Authorization", "Bearer "+token)
	_, err = client.ApproveDevicePairing(callContext, &desktopv1.ApproveDevicePairingRequest{
		PairingId: pairingID, EncryptedBundle: encrypted, SourceSignature: signature,
		SourceEncryptionPublicKey: keys.EncryptionPublicKey(), SourceSigningPublicKey: keys.SigningPublicKey(),
	})
	return mapDevicePairingError(err)
}

func (r *serverFolderRegistrar) completeDevicePairing(ctx context.Context, pairingID string) error {
	client, token, err := r.authClient()
	if err != nil {
		return err
	}
	keys, err := r.deviceKeys()
	if err != nil {
		return err
	}
	requestContext, cancel := context.WithTimeout(ctx, serverRequestTimeout)
	defer cancel()
	callContext, callInfo := connect.NewClientContext(requestContext)
	callInfo.RequestHeader().Set("Authorization", "Bearer "+token)
	response, err := client.CompleteDevicePairing(callContext, &desktopv1.CompleteDevicePairingRequest{PairingId: pairingID})
	if err != nil {
		return mapDevicePairingError(err)
	}
	encrypted := response.GetEncryptedBundle()
	if !devicecrypto.Verify(response.GetSourceSigningPublicKey(), append([]byte(pairingID+"\x00"), encrypted...), response.GetSourceSignature()) {
		return errors.New("配对签名验证失败，已拒绝密钥包")
	}
	plain, err := devicecrypto.Open(keys.EncryptionPrivate, encrypted, []byte("syncnest/device-pairing/"+pairingID))
	if err != nil {
		return errors.New("无法解密设备配对密钥包")
	}
	var bundle pairedFolderKeyBundle
	if json.Unmarshal(plain, &bundle) != nil || bundle.Version != 1 {
		return errors.New("设备配对密钥包格式无效")
	}
	for _, item := range bundle.Folders {
		if err := r.vault.pinDeviceKey(item.FolderID, item.Key); err != nil {
			return err
		}
	}
	return nil
}

func mapDevicePairingError(err error) error {
	if err == nil {
		return nil
	}
	switch connect.CodeOf(err) {
	case connect.CodeUnauthenticated:
		return errNotAuthenticated
	case connect.CodeNotFound, connect.CodeInvalidArgument, connect.CodeFailedPrecondition:
		return errors.New("设备配对不存在、已过期或已被使用")
	default:
		return fmt.Errorf("设备配对失败: %w", err)
	}
}

func (s *FolderService) BeginDevicePairing() (string, error) {
	r, ok := s.remote.(*serverFolderRegistrar)
	if !ok {
		return "", errors.New("未配置 SyncNest Server")
	}
	id, _, err := r.beginDevicePairing(context.Background())
	return id, err
}

func (s *FolderService) ApproveDevicePairing(pairingID string) error {
	r, ok := s.remote.(*serverFolderRegistrar)
	if !ok {
		return errors.New("未配置 SyncNest Server")
	}
	if pairingID == "" {
		return errors.New("请输入配对码")
	}
	return r.approveDevicePairing(context.Background(), pairingID)
}

func (s *FolderService) CompleteDevicePairing(pairingID string) error {
	r, ok := s.remote.(*serverFolderRegistrar)
	if !ok {
		return errors.New("未配置 SyncNest Server")
	}
	if pairingID == "" {
		return errors.New("请输入配对码")
	}
	return r.completeDevicePairing(context.Background(), pairingID)
}

func (s *FolderService) RotateDeviceKeys() error {
	r, ok := s.remote.(*serverFolderRegistrar)
	if !ok {
		return errors.New("未配置 SyncNest Server")
	}
	folders, err := s.folders.ListFolders()
	if err != nil {
		return err
	}
	for _, local := range folders {
		if local.RemoteFolderID == "" || len(local.KeyEnvelope) == 0 {
			continue
		}
		envelope, err := r.vault.rotate(local.RemoteFolderID)
		if err != nil {
			if errors.Is(err, errLocked) {
				return errors.New("有加密文件夹尚未解锁，无法轮换密钥")
			}
			return err
		}
		remote, err := r.rotateFolderKey(context.Background(), local.RemoteFolderID, local.RemoteRevision, envelope)
		if err != nil {
			return err
		}
		if err := s.folders.UpdateRemoteFolderKey(local.ID, remote); err != nil {
			return err
		}
	}
	return nil
}
