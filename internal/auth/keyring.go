package auth

import (
	"crypto/sha256"
	"errors"
	"fmt"

	"github.com/zalando/go-keyring"
)

const keyringService = "io.syncnest.desktop"

type keyringRefreshTokenStore struct{}

func (keyringRefreshTokenStore) Get(serverURL string) (string, error) {
	token, err := keyring.Get(keyringService, keyringAccount(serverURL))
	if errors.Is(err, keyring.ErrNotFound) {
		return "", errSecretNotFound
	}
	return token, err
}

func (keyringRefreshTokenStore) Set(serverURL, refreshToken string) error {
	return keyring.Set(keyringService, keyringAccount(serverURL), refreshToken)
}

func (keyringRefreshTokenStore) Delete(serverURL string) error {
	err := keyring.Delete(keyringService, keyringAccount(serverURL))
	if errors.Is(err, keyring.ErrNotFound) {
		return nil
	}
	return err
}

func keyringAccount(serverURL string) string {
	hash := sha256.Sum256([]byte(serverURL))
	return fmt.Sprintf("refresh-token-%x", hash[:])
}
