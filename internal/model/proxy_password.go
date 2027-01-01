package model

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync"
)

const (
	proxyPasswordLegacy = 0 // 旧文档没有 password_version 字段。
	proxyPasswordShared = 1
	proxyPasswordLocal  = 2
)

// ProxyPasswords 每次操作复用同一份密钥，批量导入和并发读取都只需初始化一次。
type ProxyPasswords struct {
	version int
	write   func() (cipher.AEAD, error)
	local   func() (cipher.AEAD, error)
	legacy  func() (cipher.AEAD, error)
}

// NewProxyPasswords 使用 API 和 Worker 已共享的 Redis 认证信息派生专用密钥。
// 无密码的本地开发环境使用当前用户的持久化随机密钥。旧密钥只用于读取旧记录。
func NewProxyPasswords(redisPassword string) ProxyPasswords {
	p := ProxyPasswords{
		version: proxyPasswordLocal,
		local:   localProxyCipher(false),
		legacy: sync.OnceValues(func() (cipher.AEAD, error) {
			key, err := hex.DecodeString(os.Getenv("CSCAN_PROXY_KEY"))
			if err != nil {
				return nil, errProxyPassword
			}
			return nodeCipher(key)
		}),
	}
	if redisPassword == "" {
		p.write = localProxyCipher(true)
	} else {
		p.version = proxyPasswordShared
		p.write = sync.OnceValues(func() (cipher.AEAD, error) {
			key, err := hkdf.Key(sha256.New, []byte(redisPassword), nil, "cscan/proxy/node/v1", 32)
			if err != nil {
				return nil, errProxyPassword
			}
			return nodeCipher(key)
		})
	}
	return p
}

func (p ProxyPasswords) reader(version int) (cipher.AEAD, error) {
	if p.write == nil {
		return nil, errProxyPassword
	}
	switch version {
	case proxyPasswordLegacy:
		return p.legacy()
	case proxyPasswordShared:
		if p.version == proxyPasswordShared {
			return p.write()
		}
	case proxyPasswordLocal:
		return p.local()
	}
	return nil, errProxyPassword
}

func localProxyCipher(create bool) func() (cipher.AEAD, error) {
	return sync.OnceValues(func() (cipher.AEAD, error) {
		key, err := localProxyKey(create)
		if err != nil {
			return nil, errProxyPassword
		}
		return nodeCipher(key)
	})
}

func nodeCipher(key []byte) (cipher.AEAD, error) {
	if len(key) != 32 {
		return nil, errProxyPassword
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, errProxyPassword
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func localProxyKey(create bool) ([]byte, error) {
	return localConfigKey("proxy-node.key", create)
}

// Each consumer uses its own filename and independent random key.
func localConfigKey(filename string, create bool) ([]byte, error) {
	root, err := os.UserConfigDir()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(root, "cscan")
	path := filepath.Join(dir, filename)
	info, err := os.Lstat(path)
	if create && errors.Is(err, os.ErrNotExist) {
		if err := createLocalConfigKey(dir, path); err != nil {
			return nil, err
		}
		info, err = os.Lstat(path)
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() != 32 ||
		(runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0) {
		return nil, errProxyPassword
	}
	return os.ReadFile(path)
}

// 先写完整的私有临时文件，再原子发布。首次并发写入只使用胜出者的密钥。
func createLocalConfigKey(dir, path string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".config-key-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	key := make([]byte, 32)
	rand.Read(key)
	if _, err = tmp.Write(key); err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err != nil || closeErr != nil {
		return errProxyPassword
	}
	if err := os.Link(tmp.Name(), path); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	return nil
}
