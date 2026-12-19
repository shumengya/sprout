package main

import (
	"context"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"

	"github.com/shumengya/sprout/internal/agent/config"
	"github.com/shumengya/sprout/internal/provider/catalog"
	"github.com/shumengya/sprout/internal/rpc"
)

type modelCatalog struct{ a *app }

func modelRevision(path string) string {
	st, _ := stampOf(path)
	return st.revision()
}

func (st fileStamp) revision() string {
	return fmt.Sprintf("%d:%d", st.mod, st.size)
}

func (c modelCatalog) Index() rpc.ModelIndex {
	a := c.a
	a.mu.Lock()
	defer a.mu.Unlock()
	return rpc.ModelIndex{
		Providers: slices.Sorted(maps.Keys(a.cfg.Providers)), Revision: a.modelsLoaded.revision(),
		Default: a.cfg.Default, FastModel: a.cfg.FastModel,
	}
}

func validModelBase(base string) bool {
	u, err := url.Parse(base)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil && u.RawQuery == "" && u.Fragment == ""
}

func (c modelCatalog) Provider(name string) (rpc.ProviderSettings, error) {
	path := config.ModelsPath(c.a.dataDir)
	rev := modelRevision(path)
	cfg, err := config.Load(path)
	if err != nil {
		return rpc.ProviderSettings{}, err
	}
	p, ok := cfg.Providers[name]
	if !ok {
		return rpc.ProviderSettings{}, fmt.Errorf("没有这个供应商，请重新打开模型页")
	}
	if !validModelBase(p.BaseURL) {
		return rpc.ProviderSettings{}, fmt.Errorf("此供应商的地址带有凭据、查询参数或片段，不能在页面中编辑")
	}
	_, keyErr := (config.Selection{Provider: p}).APIKey(c.a.env.getenv)
	result := rpc.ProviderSettings{
		Name: name, BaseURL: p.BaseURL, Protocol: p.Protocol, Revision: rev, HasKey: keyErr == nil,
		UsesEnv: p.APIKeyEnv != "" && strings.TrimSpace(c.a.env.getenv(p.APIKeyEnv)) != "",
		Models:  map[string]config.ModelParams{}, Locked: map[string]string{},
	}
	for id, m := range p.Models {
		result.Models[id] = m.Params()
		switch name + "/" + id {
		case c.a.sel.Ref():
			result.Locked[id] = "当前模型"
		case cfg.Default:
			result.Locked[id] = "默认模型"
		case cfg.FastModel:
			result.Locked[id] = "快捷模型"
		}
	}
	return result, nil
}

func (c modelCatalog) credentials(p rpc.ProviderChange) (string, error) {
	if !validModelBase(p.BaseURL) || !slices.Contains(config.Protocols, p.Protocol) {
		return "", fmt.Errorf("请检查协议和 API 地址（http 或 https，不含凭据、查询参数和片段）")
	}
	path := config.ModelsPath(c.a.dataDir)
	cfg, err := config.Load(path)
	if err != nil {
		return "", err
	}
	old, exists := cfg.Providers[p.Name]
	if p.Revision == "" && exists {
		return "", fmt.Errorf("供应商名称已存在，请从列表里编辑")
	}
	if p.Revision != "" && (!exists || p.Revision != modelRevision(path)) {
		return "", fmt.Errorf("模型配置已在其他位置更改，请重新打开后再试")
	}
	key := strings.TrimSpace(p.APIKey)
	if exists {
		same := strings.TrimRight(p.BaseURL, "/") == strings.TrimRight(old.BaseURL, "/")
		// 不能借更改地址把原密钥或环境变量送到另一个服务。
		if !same && (old.APIKeyEnv != "" || key == "") {
			return "", fmt.Errorf("原密钥不能用于新地址，请重新填写密钥；绑定环境变量时请新增供应商")
		}
		if key == "" {
			return (config.Selection{ProviderName: p.Name, Provider: old}).APIKey(c.a.env.getenv)
		}
		if old.APIKeyEnv != "" && strings.TrimSpace(c.a.env.getenv(old.APIKeyEnv)) != "" {
			return "", fmt.Errorf("此供应商正在使用环境变量中的密钥")
		}
	}
	if key == "" {
		return "", fmt.Errorf("请填写 API Key")
	}
	return key, nil
}

func (c modelCatalog) Discover(ctx context.Context, p rpc.ProviderChange) (map[string]config.ModelParams, error) {
	key, err := c.credentials(p)
	if err != nil {
		return nil, err
	}
	return catalog.Discover(ctx, p.BaseURL, p.Protocol, key, config.LoadModelsDev(c.a.dataDir))
}

func (c modelCatalog) Save(p rpc.ProviderChange) (string, error) {
	key, err := c.credentials(p)
	if err != nil {
		return "", err
	}
	a := c.a
	if p.Name == a.sel.ProviderName {
		if _, ok := p.Models[a.sel.ModelName]; !ok {
			return "", fmt.Errorf("请先切换到其他模型，再移除当前模型")
		}
	}
	path := config.ModelsPath(a.dataDir)
	if err := config.SaveProvider(path, p.Name, p.Protocol, p.BaseURL, strings.TrimSpace(p.APIKey), p.Models); err != nil {
		return "", err
	}
	if a.ag == nil && len(p.Models) > 0 {
		// 首次启动没有密钥时，还没有可供热切换的会话记录器。
		st, _ := stampOf(path)
		cfg, err := config.Load(path)
		if err != nil {
			return "", err
		}
		applyModelsDev(cfg, config.LoadModelsDev(a.dataDir), a.log)
		a.mu.Lock()
		a.cfg, a.modelsLoaded = cfg, st
		a.mu.Unlock()
		ref := a.sel.Ref()
		if p.Name != a.sel.ProviderName {
			ref = p.Name + "/" + slices.Sorted(maps.Keys(p.Models))[0]
		}
		sel, err := cfg.Select(ref)
		if err != nil {
			return "", err
		}
		if _, _, err := a.useModel(sel, key, false); err != nil {
			return "", err
		}
		a.remember()
		return "已保存，当前使用 " + ref, nil
	}
	_, notes := a.reloadModels()
	return strings.Join(notes, "；"), nil
}

func (c modelCatalog) Delete(d rpc.ModelDeletion) (string, error) {
	a := c.a
	path := config.ModelsPath(a.dataDir)
	if d.Revision != modelRevision(path) {
		a.reloadModels()
		return "", fmt.Errorf("模型配置已更改，请核对列表后再删除")
	}
	if d.Name == a.sel.ProviderName && (d.Kind == "provider" || d.Model == a.sel.ModelName) {
		return "", fmt.Errorf("不能删除正在使用的模型或渠道商，请先切换模型")
	}
	if d.Replacement != "" && d.Replacement != a.sel.Ref() {
		return "", fmt.Errorf("当前模型已切换，请重新确认替代模型")
	}
	if err := config.RemoveModel(path, d.Name, d.Model, d.Replacement); err != nil {
		return "", err
	}
	_, notes := a.reloadModels()
	return strings.Join(notes, "；"), nil
}
