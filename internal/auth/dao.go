package auth

import "errors"

var ErrSecretNotFound = errors.New("未找到已保存的登录信息")

type RefreshTokenDAO interface {
	Get(serverURL string) (string, error)
	Set(serverURL, refreshToken string) error
	Delete(serverURL string) error
}
