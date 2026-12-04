package dao

import (
	"crypto/sha256"
	"errors"
	"fmt"

	"github.com/samber/do/v2"
	"github.com/syncnest-io/syncnest-desktop/internal/auth"
	"github.com/zalando/go-keyring"
)

const keyringService = "io.syncnest.desktop"

type keyringRefreshTokenDAO struct{}

func (keyringRefreshTokenDAO) Get(serverURL string) (string, error) {
	token, err := keyring.Get(keyringService, keyringAccount(serverURL))
	if errors.Is(err, keyring.ErrNotFound) {
		return "", auth.ErrSecretNotFound
	}
	return token, err
}

func (keyringRefreshTokenDAO) Set(serverURL, refreshToken string) error {
	return keyring.Set(keyringService, keyringAccount(serverURL), refreshToken)
}

func (keyringRefreshTokenDAO) Delete(serverURL string) error {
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

func Init(i do.Injector) {
	do.ProvideValue[auth.RefreshTokenDAO](i, keyringRefreshTokenDAO{})
}
