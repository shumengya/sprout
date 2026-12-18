package config

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/tailscale/hujson"
)

// Plugin 的来源与开关由所在目录决定，不能由清单指定。
type Plugin struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	Description string `json:"description"`
	Author      string `json:"author"`
	Kind        string `json:"kind"`
	Root        string `json:"-"`
	Data        string `json:"-"`
	Registry    string `json:"-"`
	Project     bool   `json:"-"`
	Enabled     bool   `json:"-"`
}

// DiscoverPlugins 先按 ID 选定来源，再加载内容，避免同名包的组件混在一起。
func DiscoverPlugins(global, project string) ([]Plugin, []string, error) {
	var problems []string
	byID := map[string]Plugin{}
	for _, dir := range []string{global, project} {
		if dir == "" {
			continue
		}
		registry := filepath.Join(dir, "plugins.jsonc")
		var switches map[string]bool
		if err := decodeJSONC(registry, &switches); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, nil, err
		}
		root := filepath.Join(dir, "plugins")
		entries, err := os.ReadDir(root)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			p := Plugin{Root: filepath.Join(root, entry.Name()), Registry: registry, Project: dir == project}
			path := filepath.Join(p.Root, "plugin.jsonc")
			if err := decodeJSONC(path, &p); err != nil {
				if !errors.Is(err, fs.ErrNotExist) {
					problems = append(problems, err.Error())
				}
				continue
			}
			if !MCPServerNamePattern.MatchString(p.ID) || p.Kind != "bundle" {
				problems = append(problems, fmt.Sprintf("%s：id 应为 1–32 位字母、数字、连字符或下划线，以字母或数字开头；kind 应为 bundle", path))
				continue
			}
			if other, ok := byID[p.ID]; ok && other.Registry == registry {
				problems = append(problems, fmt.Sprintf("%s：插件 ID %s 重复，已使用 %s", path, p.ID, other.Root))
				continue
			}
			if p.Name == "" {
				p.Name = p.ID
			}
			on, exists := switches[p.ID]
			p.Enabled = !exists || on
			p.Data = filepath.Join(dir, "plugin-data", p.ID)
			byID[p.ID] = p
		}
	}
	var list []Plugin
	for _, id := range slices.Sorted(maps.Keys(byID)) {
		list = append(list, byID[id])
	}
	return list, problems, nil
}

func SetPluginEnabled(path, id string, on bool) error {
	return editJSONC(path, "plugins.jsonc", []byte("{\n}\n"), func(text []byte, v *hujson.Value) ([]byte, error) {
		if !isJSONObject(v) {
			return nil, fmt.Errorf("%s：需要插件 ID 到开关的对象", path)
		}
		return setMember(text, v, id, boolLiteral(on)), nil
	}, func(path string) error {
		var switches map[string]bool
		return decodeJSONC(path, &switches)
	})
}
