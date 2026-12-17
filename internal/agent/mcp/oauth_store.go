package mcp

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/zalando/go-keyring"
)

const keyService = "sprout.mcp.oauth"

// AuthStore 按服务端名保存登录。钥匙串只存随机密钥，不受各系统的令牌长度限制。
type AuthStore struct {
	path string
	mu   sync.Mutex
}

// NewAuthStore 返回读写 path 的令牌存储。文件不存在视为没有任何登录。
func NewAuthStore(path string) *AuthStore { return &AuthStore{path: path} }

// authEntry 是一个服务端的登录状态。URL 用来发现配置改过：换了端点就不能再用旧令牌。
type authEntry struct {
	KeyID         string `json:"keyId,omitempty"`
	Sealed        []byte `json:"sealed,omitempty"`
	protected     bool
	URL           string    `json:"url"`
	Issuer        string    `json:"issuer"`
	TokenEndpoint string    `json:"tokenEndpoint"`
	ClientID      string    `json:"clientId"`
	AccessToken   string    `json:"accessToken"`
	RefreshToken  string    `json:"refreshToken,omitempty"`
	Expiry        time.Time `json:"expiry,omitzero"`
	Scope         string    `json:"scope,omitempty"`
}

type authFile struct {
	Servers map[string]authEntry `json:"servers"`
}

// load 读文件。内容损坏时报错而不是当作空：静默丢掉用户的登录状态比提示更糟。
func (s *AuthStore) load() (authFile, error) {
	var f authFile
	data, err := os.ReadFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return authFile{Servers: map[string]authEntry{}}, nil
	}
	if err != nil {
		return f, err
	}
	if err := json.Unmarshal(data, &f); err != nil {
		return f, fmt.Errorf("%s 不是合法的 JSON，删除它后重新登录: %w", s.path, err)
	}
	if f.Servers == nil {
		f.Servers = map[string]authEntry{}
	}
	return f, nil
}

// get 返回 name 的登录状态；URL 与登录时不同则视为没登录过。
func (s *AuthStore) get(name, url string) (authEntry, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.load()
	if err != nil {
		return authEntry{}, false, err
	}
	e, ok := f.Servers[name]
	if ok && e.KeyID != "" {
		aead, err := authCipher(e.KeyID, false)
		if err != nil {
			return authEntry{}, false, err
		}
		data, err := aead.Open(nil, nil, e.Sealed, []byte(name))
		e = authEntry{}
		if err != nil || json.Unmarshal(data, &e) != nil {
			return authEntry{}, false, fmt.Errorf("无法解密 MCP 登录，请退出后重新登录")
		}
		e.protected = true
	}
	if !ok || e.URL != url {
		return authEntry{}, false, nil
	}
	return e, true, nil
}

func authCipher(id string, create bool) (cipher.AEAD, error) {
	var key []byte
	var err error
	if create {
		key = make([]byte, 32)
		rand.Read(key)
		err = keyring.Set(keyService, id, base64.StdEncoding.EncodeToString(key))
	} else {
		var v string
		v, err = keyring.Get(keyService, id)
		if err == nil {
			key, err = base64.StdEncoding.DecodeString(v)
		}
	}
	if err != nil || len(key) != 32 {
		return nil, fmt.Errorf("无法访问 MCP 系统钥匙串，请确认已解锁并允许访问")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func (s *AuthStore) save(f authFile) error {
	data, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	// 先写临时文件再改名：进程在写到一半时被杀，不会留下半截的令牌文件。
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func (s *AuthStore) put(name string, e authEntry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.load()
	if err != nil {
		return err
	}
	id := f.Servers[name].KeyID
	// 一旦启用保护，刷新或项目配置覆盖都不能把令牌降级成明文。
	if e.protected || id != "" {
		data, err := json.Marshal(e)
		if err != nil {
			return err
		}
		create := id == ""
		if create {
			id = rand.Text()
		}
		aead, err := authCipher(id, create)
		if err != nil {
			return err
		}
		f.Servers[name] = authEntry{KeyID: id, Sealed: aead.Seal(nil, nil, data, []byte(name))}
		err = s.save(f)
		if err != nil && create {
			_ = keyring.Delete(keyService, id)
		}
		return err
	}
	f.Servers[name] = e
	return s.save(f)
}

// Logout 删除 name 的登录状态，返回之前是否登录过。
func (s *AuthStore) Logout(name string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.load()
	if err != nil {
		return false, err
	}
	e, had := f.Servers[name]
	if !had {
		return false, nil
	}
	if e.KeyID != "" {
		if err := keyring.Delete(keyService, e.KeyID); err != nil && !errors.Is(err, keyring.ErrNotFound) {
			return false, fmt.Errorf("无法删除 MCP 钥匙串密钥")
		}
	}
	delete(f.Servers, name)
	return true, s.save(f)
}

// LoggedIn 报告 name 在 url 上是否有已保存的登录状态（不检查令牌是否过期）。
func (s *AuthStore) LoggedIn(name, url string) bool {
	_, ok, _ := s.get(name, url)
	return ok
}
