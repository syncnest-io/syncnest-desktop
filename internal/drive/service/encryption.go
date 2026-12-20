package service

import (
	"bytes"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/tink-crypto/tink-go/v2/daead/subtle"
	"github.com/zalando/go-keyring"
	"golang.org/x/crypto/chacha20poly1305"
)

const keyService = "io.syncnest.desktop.e2ee.v1"

var errLocked = errors.New("加密文件夹已锁定，请输入恢复密钥")
var errIntegrity = errors.New("加密数据验证失败，已停止同步")
var nameEncoding = base32.StdEncoding.WithPadding(base32.NoPadding)

type folderCipher struct {
	key   []byte
	names *subtle.AESSIV
}

func newCipher(key []byte) (*folderCipher, error) {
	if len(key) != 32 {
		return nil, errIntegrity
	}
	material, err := hkdf.Key(sha256.New, key, nil, "syncnest/v1/names", 64)
	if err != nil {
		return nil, err
	}
	names, err := subtle.NewAESSIV(material)
	if err != nil {
		return nil, err
	}
	return &folderCipher{key: key, names: names}, nil
}

func randomKey() []byte { b := make([]byte, 32); rand.Read(b); return b }

func seal(key []byte, domain string, plain []byte) ([]byte, error) {
	a, err := chacha20poly1305.NewX(key)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, a.NonceSize())
	rand.Read(nonce)
	return a.Seal(nonce, nonce, plain, []byte("syncnest/v1/"+domain)), nil
}

func unseal(key []byte, domain string, data []byte) ([]byte, error) {
	a, err := chacha20poly1305.NewX(key)
	if err != nil || len(data) < a.NonceSize()+a.Overhead() {
		return nil, errIntegrity
	}
	out, err := a.Open(nil, data[:a.NonceSize()], data[a.NonceSize():], []byte("syncnest/v1/"+domain))
	if err != nil {
		return nil, errIntegrity
	}
	return out, nil
}

func (c *folderCipher) version() uint32 {
	if c == nil {
		return 0
	}
	return 1
}

// AES-SIV preserves path lookup and sibling uniqueness without sending plaintext names.
func (c *folderCipher) path(path string, decrypt bool) (string, error) {
	if c == nil || path == "" {
		return path, nil
	}
	parts := strings.Split(path, "/")
	for i, part := range parts {
		if decrypt {
			if !strings.HasPrefix(part, "sn1_") {
				return "", errIntegrity
			}
			raw, err := nameEncoding.DecodeString(part[4:])
			if err != nil {
				return "", errIntegrity
			}
			plain, err := c.names.DecryptDeterministically(raw, []byte("syncnest/v1/name"))
			if err != nil {
				return "", errIntegrity
			}
			part = string(plain)
		}
		if part == "" || part == "." || part == ".." || strings.ContainsAny(part, "/\\\x00") || !utf8.ValidString(part) {
			return "", errIntegrity
		}
		if !decrypt {
			raw, err := c.names.EncryptDeterministically([]byte(part), []byte("syncnest/v1/name"))
			if err != nil {
				return "", err
			}
			part = "sn1_" + nameEncoding.EncodeToString(raw)
			if len(part) > 512 {
				return "", errors.New("加密后的名称过长")
			}
		}
		parts[i] = part
	}
	return strings.Join(parts, "/"), nil
}

type keyVault struct {
	mu         sync.Mutex
	roots      map[string][]byte
	unlocked   map[string]*folderCipher
	deviceKeys map[string][]byte
}

func masterID(envelope []byte) string { return fmt.Sprintf("%x", sha256.Sum256(envelope[:73])) }

// Root envelope: version || recovery-wrapped master || master-wrapped folder key.
// Each wrapped 32-byte key includes a 24-byte nonce and 16-byte tag.
func (v *keyVault) pin(id string, envelope []byte) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if old, ok := v.roots[id]; ok && !bytes.Equal(old, envelope) {
		if len(old) != 145 || len(envelope) != 145 || old[0] != 1 || envelope[0] != 1 {
			return errIntegrity
		}
		master, err := loadMaster(old)
		if err != nil {
			return errLocked
		}
		if _, err := unseal(master, "folder", envelope[73:]); err != nil {
			return errIntegrity
		}
		v.roots[id] = bytes.Clone(envelope)
		delete(v.unlocked, id)
		delete(v.deviceKeys, id)
		return nil
	}
	if len(envelope) == 0 {
		return nil
	}
	if len(envelope) != 145 || envelope[0] != 1 {
		return errIntegrity
	}
	if v.roots == nil {
		v.roots = make(map[string][]byte)
		v.unlocked = make(map[string]*folderCipher)
		v.deviceKeys = make(map[string][]byte)
	}
	v.roots[id] = bytes.Clone(envelope)
	return nil
}

func (v *keyVault) rotate(id string) ([]byte, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	envelope := v.roots[id]
	if len(envelope) != 145 || envelope[0] != 1 {
		return nil, errIntegrity
	}
	master, err := loadMaster(envelope)
	if err != nil {
		return nil, errLocked
	}
	key := randomKey()
	wrapped, err := seal(master, "folder", key)
	if err != nil {
		return nil, err
	}
	updated := append(append([]byte(nil), envelope[:73]...), wrapped...)
	v.roots[id] = updated
	if v.unlocked == nil {
		v.unlocked = make(map[string]*folderCipher)
	}
	cipher, err := newCipher(key)
	if err != nil {
		return nil, err
	}
	v.unlocked[id] = cipher
	delete(v.deviceKeys, id)
	return updated, nil
}

func (v *keyVault) cipher(id string) (*folderCipher, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	envelope := v.roots[id]
	if len(envelope) == 0 {
		return nil, nil
	}
	if c := v.unlocked[id]; c != nil {
		return c, nil
	}
	if key := v.deviceKeys[id]; len(key) == 32 {
		c, err := newCipher(key)
		if err == nil {
			v.unlocked[id] = c
		}
		return c, err
	}
	master, err := loadMaster(envelope)
	if err != nil {
		return nil, err
	}
	key, err := unseal(master, "folder", envelope[73:])
	if err != nil {
		return nil, err
	}
	c, err := newCipher(key)
	if err == nil {
		v.unlocked[id] = c
	}
	return c, err
}

func (v *keyVault) pinDeviceKey(id string, key []byte) error {
	if len(key) != 32 || id == "" {
		return errIntegrity
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.deviceKeys == nil {
		v.deviceKeys = make(map[string][]byte)
	}
	if old := v.deviceKeys[id]; len(old) > 0 && !bytes.Equal(old, key) {
		return errIntegrity
	}
	v.deviceKeys[id] = bytes.Clone(key)
	delete(v.unlocked, id)
	return nil
}

func (v *keyVault) exportDeviceKeys() map[string][]byte {
	v.mu.Lock()
	defer v.mu.Unlock()
	result := make(map[string][]byte, len(v.unlocked)+len(v.deviceKeys))
	for id, cipher := range v.unlocked {
		if cipher != nil && len(cipher.key) == 32 {
			result[id] = bytes.Clone(cipher.key)
		}
	}
	for id, key := range v.deviceKeys {
		if len(key) == 32 {
			result[id] = bytes.Clone(key)
		}
	}
	return result
}

func loadMaster(envelope []byte) ([]byte, error) {
	raw, err := keyring.Get(keyService, masterID(envelope))
	if err != nil {
		return nil, errLocked
	}
	master, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil || len(master) != 32 {
		return nil, errLocked
	}
	return master, nil
}

func saveMaster(envelope, master []byte) error {
	if err := keyring.Set(keyService, masterID(envelope), base64.RawURLEncoding.EncodeToString(master)); err != nil {
		return errors.New("无法保存到系统钥匙串，请检查访问权限")
	}
	return nil
}

func decodeRecovery(code string) ([]byte, error) {
	key, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(code))
	if err != nil || len(key) != 32 {
		return nil, errors.New("恢复密钥格式错误")
	}
	return key, nil
}

func (v *keyVault) unlock(id, code string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	env := v.roots[id]
	if len(env) != 145 {
		return errIntegrity
	}
	recovery, err := decodeRecovery(code)
	if err != nil {
		return err
	}
	master, err := unseal(recovery, "master", env[1:73])
	if err != nil {
		return errors.New("恢复密钥不匹配")
	}
	if _, err = unseal(master, "folder", env[73:]); err != nil {
		return err
	}
	return saveMaster(env, master)
}

func makeEnvelope(existing []byte, code string) ([]byte, *folderCipher, error) {
	var master, header []byte
	var err error
	if len(existing) == 0 {
		recovery, err := decodeRecovery(code)
		if err != nil {
			return nil, nil, err
		}
		master = randomKey()
		wrapped, err := seal(recovery, "master", master)
		if err != nil {
			return nil, nil, err
		}
		header = append([]byte{1}, wrapped...)
		if err = saveMaster(header, master); err != nil {
			return nil, nil, err
		}
	} else {
		if len(existing) != 145 || existing[0] != 1 {
			return nil, nil, errIntegrity
		}
		master, err = loadMaster(existing)
		if err != nil {
			return nil, nil, err
		}
		header = bytes.Clone(existing[:73])
	}
	key := randomKey()
	wrapped, err := seal(master, "folder", key)
	if err != nil {
		return nil, nil, err
	}
	c, err := newCipher(key)
	return append(header, wrapped...), c, err
}
