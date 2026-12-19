package rpc

import (
	"context"
	"encoding/json"
	"time"

	"github.com/shumengya/sprout/internal/agent/config"
)

// 读取结果与写入参数分开，已保存的密钥不发给客户端。
type ProviderSettings struct {
	Name     string                        `json:"name"`
	Protocol string                        `json:"protocol"`
	BaseURL  string                        `json:"baseUrl"`
	HasKey   bool                          `json:"hasKey"`
	UsesEnv  bool                          `json:"usesEnv"`
	Revision string                        `json:"revision"`
	Models   map[string]config.ModelParams `json:"models"`
	Locked   map[string]string             `json:"locked"`
}

type ProviderChange struct {
	Name     string                        `json:"name"`
	Protocol string                        `json:"protocol"`
	BaseURL  string                        `json:"baseUrl"`
	APIKey   string                        `json:"apiKey"`
	Revision string                        `json:"revision"`
	Models   map[string]config.ModelParams `json:"models"`
}

type ModelIndex struct {
	Providers []string `json:"providers"`
	Revision  string   `json:"revision"`
	Default   string   `json:"default"`
	FastModel string   `json:"fastModel"`
}

type ModelDeletion struct {
	Kind        string `json:"kind"`
	Name        string `json:"name"`
	Model       string `json:"model"`
	Revision    string `json:"revision"`
	Replacement string `json:"replacement"`
}

type ModelCatalog interface {
	Index() ModelIndex
	Delete(ModelDeletion) (string, error)
	Provider(string) (ProviderSettings, error)
	Discover(context.Context, ProviderChange) (map[string]config.ModelParams, error)
	Save(ProviderChange) (string, error)
}

func (s *Server) modelCatalog(id json.RawMessage, method string, params json.RawMessage) (any, func(), *Error) {
	c := s.Catalog
	if c == nil {
		return nil, nil, errorf(CodeUnavailable, "当前不支持管理模型")
	}
	if method == "model/delete" {
		if s.busy() {
			return nil, nil, errBusy()
		}
		var d ModelDeletion
		if err := decodeParams(params, &d); err != nil {
			return nil, nil, err
		}
		if d.Name == "" || d.Revision == "" || !(d.Kind == "model" && d.Model != "" || d.Kind == "provider" && d.Model == "") {
			return nil, nil, errorf(CodeInvalidParams, "请指定渠道商、配置版本和明确的删除目标")
		}
		notice, err := c.Delete(d)
		if err != nil {
			return nil, nil, errorf(CodeSettings, "%v", err)
		}
		return map[string]string{"notice": notice}, nil, nil
	}
	var p ProviderChange
	if err := decodeParams(params, &p); err != nil {
		return nil, nil, err
	}
	switch method {
	case "model/provider":
		res, err := c.Provider(p.Name)
		if err != nil {
			return nil, nil, errorf(CodeSettings, "%v", err)
		}
		return res, nil, nil
	case "model/discover":
		if len(id) == 0 {
			return nil, nil, nil
		}
		// 网络请求不能堵住取消、排队和会话切换。只读取绑定时的目录和环境，不访问运行中的 agent。
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			models, err := c.Discover(ctx, p)
			select {
			case <-s.closed:
				return
			default:
			}
			if err != nil {
				s.reply(id, nil, errorf(CodeSettings, "%v", err))
				return
			}
			s.reply(id, map[string]any{"models": models}, nil)
		}()
		return pending{}, nil, nil
	default:
		if s.busy() {
			return nil, nil, errBusy()
		}
		notice, err := c.Save(p)
		if err != nil {
			return nil, nil, errorf(CodeSettings, "%v", err)
		}
		return map[string]string{"notice": notice}, nil, nil
	}
}
