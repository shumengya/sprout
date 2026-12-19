// Package catalog 查询供应商的模型列表，不发送对话请求。
package catalog

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/shumengya/sprout/internal/agent/config"
	"github.com/shumengya/sprout/internal/provider/anthropic"
)

type model struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Context      int      `json:"context_length"`
	Window       int      `json:"context_window"`
	MaxInput     int      `json:"max_input_tokens"`
	MaxOutput    int      `json:"max_output_tokens"`
	MaxTokens    int      `json:"max_tokens"`
	InputLimit   int      `json:"inputTokenLimit"`
	OutputLimit  int      `json:"outputTokenLimit"`
	Methods      []string `json:"supportedGenerationMethods"`
	Tools        *bool    `json:"supports_tools"`
	Vision       *bool    `json:"supports_vision"`
	Supported    []string `json:"supported_parameters"`
	Architecture struct {
		Inputs []string `json:"input_modalities"`
	} `json:"architecture"`
	Top struct {
		Output int `json:"max_completion_tokens"`
	} `json:"top_provider"`
	Capabilities struct {
		Image struct {
			Supported *bool `json:"supported"`
		} `json:"image_input"`
	} `json:"capabilities"`
}

type page struct {
	Data    []model `json:"data"`
	Models  []model `json:"models"`
	Next    string  `json:"nextPageToken"`
	HasMore bool    `json:"has_more"`
	LastID  string  `json:"last_id"`
}

func (m model) params(spec config.ModelSpec) config.ModelParams {
	tools, vision := m.Tools, cmp.Or(m.Vision, m.Capabilities.Image.Supported)
	if tools == nil && len(m.Supported) > 0 {
		v := slices.Contains(m.Supported, "tools")
		tools = &v
	}
	if vision == nil && len(m.Architecture.Inputs) > 0 {
		v := slices.Contains(m.Architecture.Inputs, "image")
		vision = &v
	}
	return config.ModelParams{
		ContextWindow: cmp.Or(m.Context, m.Window, m.MaxInput, m.InputLimit, spec.ContextWindow),
		MaxOutput:     cmp.Or(m.MaxOutput, m.OutputLimit, m.Top.Output, m.MaxTokens, spec.MaxOutput),
		Tools:         cmp.Or(tools, spec.Tools), Vision: cmp.Or(vision, spec.Vision),
	}
}

func fetch(ctx context.Context, client *http.Client, endpoint, protocol, key string) (page, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return page{}, fmt.Errorf("模型接口地址无效")
	}
	switch protocol {
	case config.ProtocolAnthropic:
		req.Header.Set("x-api-key", key)
		req.Header.Set("anthropic-version", anthropic.APIVersion)
	case config.ProtocolGoogle:
		req.Header.Set("x-goog-api-key", key)
	default:
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := client.Do(req)
	if err != nil {
		return page{}, fmt.Errorf("无法连接模型接口，请检查地址、网络和证书")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return page{}, fmt.Errorf("拉取模型失败：HTTP %d，请检查接口地址和密钥", resp.StatusCode)
	}
	var p page
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(&p); err != nil {
		return page{}, fmt.Errorf("模型接口未返回有效的模型列表，请检查 API 地址和协议")
	}
	return p, nil
}

func Discover(ctx context.Context, base, protocol, key string, dev config.ModelsDev) (map[string]config.ModelParams, error) {
	// 不能把供应商的自定义鉴权头带到重定向目标。
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	result := map[string]config.ModelParams{}
	endpoint := strings.TrimRight(base, "/") + "/models"
	query := ""
	for {
		p, err := fetch(ctx, client, endpoint+query, protocol, key)
		if err != nil {
			return nil, err
		}
		before := len(result)
		rows := p.Data
		if protocol == config.ProtocolGoogle {
			rows = p.Models
		}
		for _, m := range rows {
			id := m.ID
			if protocol == config.ProtocolGoogle {
				if len(m.Methods) > 0 && !slices.Contains(m.Methods, "generateContent") {
					continue
				}
				id = strings.TrimPrefix(m.Name, "models/")
			}
			if strings.TrimSpace(id) == "" {
				continue
			}
			spec, _ := dev.Lookup(id, base)
			result[id] = m.params(spec)
		}
		prev := query
		switch {
		case protocol == config.ProtocolGoogle && p.Next != "":
			query = "?pageToken=" + url.QueryEscape(p.Next)
		case protocol == config.ProtocolAnthropic && p.HasMore && p.LastID != "":
			query = "?after_id=" + url.QueryEscape(p.LastID)
		default:
			if len(result) == 0 {
				return nil, fmt.Errorf("没有找到可用模型，请检查协议或手动添加模型 ID")
			}
			return result, nil
		}
		if query == prev || (len(result) == before && protocol == config.ProtocolAnthropic) {
			return nil, fmt.Errorf("模型接口返回了重复的分页")
		}
	}
}
