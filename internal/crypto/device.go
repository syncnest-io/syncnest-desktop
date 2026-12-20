package devicecrypto

import (
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"

	"github.com/zalando/go-keyring"
	"golang.org/x/crypto/chacha20poly1305"
)

const (
	keyringService = "io.syncnest.desktop"
	envelopeMagic  = "SNP1"
)

type KeyPair struct {
	EncryptionPrivate *ecdh.PrivateKey
	SigningPrivate    ed25519.PrivateKey
}

func (k *KeyPair) EncryptionPublicKey() []byte {
	return k.EncryptionPrivate.PublicKey().Bytes()
}

func (k *KeyPair) SigningPublicKey() []byte {
	return k.SigningPrivate.Public().(ed25519.PublicKey)
}

func LoadOrCreate(serverURL string) (*KeyPair, error) {
	account := accountName(serverURL)
	if encoded, err := keyring.Get(keyringService, account); err == nil {
		raw, decodeErr := base64.RawURLEncoding.DecodeString(encoded)
		if decodeErr == nil && len(raw) == 32+ed25519.PrivateKeySize {
			encryptionPrivate, privateErr := ecdh.X25519().NewPrivateKey(raw[:32])
			if privateErr == nil {
				return &KeyPair{EncryptionPrivate: encryptionPrivate, SigningPrivate: ed25519.PrivateKey(raw[32:])}, nil
			}
		}
		return nil, errors.New("设备密钥存储损坏")
	} else if !errors.Is(err, keyring.ErrNotFound) {
		return nil, fmt.Errorf("读取设备密钥: %w", err)
	}

	encryptionPrivate, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("生成设备加密密钥: %w", err)
	}
	_, signingPrivate, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("生成设备签名密钥: %w", err)
	}
	raw := append(append([]byte(nil), encryptionPrivate.Bytes()...), signingPrivate...)
	if err := keyring.Set(keyringService, account, base64.RawURLEncoding.EncodeToString(raw)); err != nil {
		return nil, fmt.Errorf("保存设备密钥: %w", err)
	}
	return &KeyPair{EncryptionPrivate: encryptionPrivate, SigningPrivate: signingPrivate}, nil
}

func Seal(recipientPublicKey, plaintext, associatedData []byte) ([]byte, error) {
	if len(recipientPublicKey) != 32 {
		return nil, errors.New("目标设备公钥无效")
	}
	recipient, err := ecdh.X25519().NewPublicKey(recipientPublicKey)
	if err != nil {
		return nil, err
	}
	ephemeral, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	shared, err := ephemeral.ECDH(recipient)
	if err != nil {
		return nil, err
	}
	key, err := hkdf.Key(sha256.New, shared, nil, "syncnest/device-pairing/v1", chacha20poly1305.KeySize)
	if err != nil {
		return nil, err
	}
	aead, err := chacha20poly1305.NewX(key)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	ciphertext := aead.Seal(nil, nonce, plaintext, associatedData)
	result := append([]byte(envelopeMagic), ephemeral.PublicKey().Bytes()...)
	result = append(result, nonce...)
	return append(result, ciphertext...), nil
}

func Open(privateKey *ecdh.PrivateKey, envelope, associatedData []byte) ([]byte, error) {
	if privateKey == nil || len(envelope) < len(envelopeMagic)+32+chacha20poly1305.NonceSizeX+chacha20poly1305.Overhead {
		return nil, errors.New("配对密文无效")
	}
	if string(envelope[:len(envelopeMagic)]) != envelopeMagic {
		return nil, errors.New("配对密文版本不支持")
	}
	ephemeral, err := ecdh.X25519().NewPublicKey(envelope[4:36])
	if err != nil {
		return nil, err
	}
	shared, err := privateKey.ECDH(ephemeral)
	if err != nil {
		return nil, err
	}
	key, err := hkdf.Key(sha256.New, shared, nil, "syncnest/device-pairing/v1", chacha20poly1305.KeySize)
	if err != nil {
		return nil, err
	}
	aead, err := chacha20poly1305.NewX(key)
	if err != nil {
		return nil, err
	}
	nonce := envelope[36 : 36+aead.NonceSize()]
	return aead.Open(nil, nonce, envelope[36+aead.NonceSize():], associatedData)
}

func Sign(privateKey ed25519.PrivateKey, data []byte) []byte {
	return ed25519.Sign(privateKey, data)
}

func Verify(publicKey, data, signature []byte) bool {
	return len(publicKey) == ed25519.PublicKeySize && len(signature) == ed25519.SignatureSize &&
		ed25519.Verify(ed25519.PublicKey(publicKey), data, signature)
}

func Fingerprint(publicKey []byte) string {
	sum := sha256.Sum256(publicKey)
	return base64.RawURLEncoding.EncodeToString(sum[:])[:16]
}

func accountName(serverURL string) string {
	sum := sha256.Sum256([]byte(serverURL))
	return fmt.Sprintf("device-key-%x", sum[:])
}
