package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/tailscale/hujson"
)

type Memory struct {
	Enable bool   `json:"enable"`
	Auto   bool   `json:"auto"`
	Model  string `json:"model"`
}

func LoadMemory(dir string) (Memory, error) {
	cfg := Memory{Enable: true}
	err := decodeJSONC(filepath.Join(dir, "memory.jsonc"), &cfg)
	if errors.Is(err, fs.ErrNotExist) {
		return cfg, nil
	}
	return cfg, err
}

func SetMemorySwitch(dir, key string, on bool) error {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	path := filepath.Join(dir, "memory.jsonc")
	return editJSONC(path, "memory.jsonc", []byte("{\n}\n"), func(text []byte, v *hujson.Value) ([]byte, error) {
		if !isJSONObject(v) {
			return nil, fmt.Errorf("%s：需要配置对象", path)
		}
		return setMember(text, v, key, boolLiteral(on)), nil
	}, func(string) error { _, err := LoadMemory(dir); return err })
}
