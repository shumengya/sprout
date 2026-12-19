package config

import (
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/tailscale/hujson"
)

// ModelParams 只包含面板能编辑的字段。没有返回的能力不能当成 false 写回。
type ModelParams struct {
	ContextWindow  int    `json:"contextWindow,omitempty"`
	MaxOutput      int    `json:"maxOutput,omitempty"`
	Tools          *bool  `json:"tools,omitempty"`
	Vision         *bool  `json:"vision,omitempty"`
	MaxTokensParam string `json:"maxTokensParam,omitempty"`
}

func (m Model) Params() ModelParams {
	return ModelParams{m.ContextWindow, m.MaxOutput, m.Tools, m.Vision, m.MaxTokensParam}
}

// SaveProvider 只更新指定供应商。保留原有模型的 effort、扩展字段、注释和其他供应商的原文。
func SaveProvider(path, name, protocol, baseURL, key string, models map[string]ModelParams) error {
	if name == "" || strings.Contains(name, "/") || strings.TrimSpace(name) != name {
		return fmt.Errorf("供应商名称不能为空、含 / 或首尾空格")
	}
	if len(models) == 0 {
		return fmt.Errorf("请至少选择一个模型")
	}
	for id, m := range models {
		if id == "" || strings.TrimSpace(id) != id || strings.ContainsAny(id, "\r\n\t") {
			return fmt.Errorf("模型 ID 不能为空、包含换行或首尾空格")
		}
		if m.ContextWindow < 0 || m.MaxOutput < 0 {
			return fmt.Errorf("模型参数不能为负数")
		}
	}
	return editJSONC(path, "models.jsonc", nil, func(_ []byte, v *hujson.Value) ([]byte, error) {
		var old File
		raw, err := hujson.Standardize(v.Pack())
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(raw, &old); err != nil {
			return nil, err
		}
		for _, ref := range []string{old.Default, old.FastModel} {
			if pn, id, ok := splitRef(ref); ok && pn == name {
				if _, ok := models[id]; !ok {
					return nil, fmt.Errorf("不能移除 default 或 fastModel 引用的模型 %s", ref)
				}
			}
		}
		type patch struct {
			Op    string `json:"op"`
			Path  string `json:"path"`
			Value any    `json:"value,omitempty"`
		}
		var ops []patch
		add := func(ptr string, value any) { ops = append(ops, patch{"add", ptr, value}) }
		remove := func(ptr string) { ops = append(ops, patch{"remove", ptr, nil}) }
		prefix := "/providers/" + jsonPointerEscape(name)
		p, exists := old.Providers[name]
		if !exists {
			add(prefix, map[string]any{"protocol": protocol, "baseUrl": baseURL, "apiKey": key, "models": models})
		} else {
			if p.Protocol != protocol {
				add(prefix+"/protocol", protocol)
			}
			if p.BaseURL != baseURL {
				add(prefix+"/baseUrl", baseURL)
			}
			if key != "" && p.APIKey != key {
				add(prefix+"/apiKey", key)
			}
			mp := prefix + "/models"
			if p.Models == nil {
				add(mp, map[string]any{})
			}
			for id := range p.Models {
				if _, keep := models[id]; !keep {
					remove(mp + "/" + jsonPointerEscape(id))
				}
			}
			for _, id := range slices.Sorted(maps.Keys(models)) {
				next := models[id]
				ptr := mp + "/" + jsonPointerEscape(id)
				prev, ok := p.Models[id]
				if !ok {
					add(ptr, next)
					continue
				}
				previous := prev.Params()
				if reflect.DeepEqual(previous, next) {
					continue
				}
				update := func(field string, old, value any, unset bool) {
					if reflect.DeepEqual(old, value) {
						return
					}
					if unset {
						remove(ptr + "/" + field)
					} else {
						add(ptr+"/"+field, value)
					}
				}
				update("contextWindow", previous.ContextWindow, next.ContextWindow, next.ContextWindow == 0)
				update("maxOutput", previous.MaxOutput, next.MaxOutput, next.MaxOutput == 0)
				update("tools", previous.Tools, next.Tools, next.Tools == nil)
				update("vision", previous.Vision, next.Vision, next.Vision == nil)
				update("maxTokensParam", previous.MaxTokensParam, next.MaxTokensParam, next.MaxTokensParam == "")
			}
		}
		if len(ops) == 0 {
			return v.Pack(), nil
		}
		b, err := json.Marshal(ops)
		if err != nil {
			return nil, err
		}
		if err := v.Patch(b); err != nil {
			return nil, fmt.Errorf("更新模型配置失败: %w", err)
		}
		if !exists {
			v.Find(prefix).Format()
		}
		return v.Pack(), nil
	}, func(path string) error { _, err := Load(path); return err })
}
