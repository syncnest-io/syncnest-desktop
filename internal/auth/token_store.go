package auth

import "errors"

var errSecretNotFound = errors.New("未找到已保存的登录信息")

type refreshTokenStore interface {
	Get(serverURL string) (string, error)
	Set(serverURL, refreshToken string) error
	Delete(serverURL string) error
}
