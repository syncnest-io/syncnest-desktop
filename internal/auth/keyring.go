package auth

import (
	"crypto/sha256"
	"errors"
	"fmt"

	"github.com/zalando/go-keyring"
)

type keyringRefreshTokenStore struct {
	service string
}

func (s keyringRefreshTokenStore) Get(serverURL string) (string, error) {
	token, err := keyring.Get(s.service, keyringAccount(serverURL))
	if errors.Is(err, keyring.ErrNotFound) {
		return "", errSecretNotFound
	}
	return token, err
}

func (s keyringRefreshTokenStore) Set(serverURL, refreshToken string) error {
	return keyring.Set(s.service, keyringAccount(serverURL), refreshToken)
}

func (s keyringRefreshTokenStore) Delete(serverURL string) error {
	err := keyring.Delete(s.service, keyringAccount(serverURL))
	if errors.Is(err, keyring.ErrNotFound) {
		return nil
	}
	return err
}

func keyringAccount(serverURL string) string {
	hash := sha256.Sum256([]byte(serverURL))
	return fmt.Sprintf("refresh-token-%x", hash[:])
}
