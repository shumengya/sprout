package main

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/shumengya/sprout/internal/agent/config"
	"github.com/shumengya/sprout/internal/rpc"
)

func TestCatalogSavesAndReloads(t *testing.T) {
	a, _ := reloadApp(t)
	c := modelCatalog{a}
	cfg, err := c.Provider(a.sel.ProviderName)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.HasKey || !cfg.UsesEnv || cfg.Locked[a.sel.ModelName] == "" {
		t.Fatal("应标记环境变量和当前模型")
	}
	p := rpc.ProviderChange{Name: cfg.Name, Revision: cfg.Revision, BaseURL: "https://another.test", Protocol: cfg.Protocol, Models: cfg.Models}
	if _, err := c.credentials(p); err == nil {
		t.Fatal("不能把原密钥转发到其他地址")
	}
	p.BaseURL = cfg.BaseURL
	p.Models["new/model"] = config.ModelParams{ContextWindow: 98765}
	prev := a.ag
	if _, err := c.Save(p); err != nil {
		t.Fatal(err)
	}
	if a.cfg.Providers[p.Name].Models["new/model"].ContextWindow != 98765 || a.ag != prev {
		t.Fatal("应重新加载列表，且不影响当前模型")
	}
	if _, err := c.Save(p); err == nil {
		t.Fatal("旧版本不应覆盖新配置")
	}
	cfg, _ = c.Provider(p.Name)
	p.Revision = cfg.Revision
	m := p.Models[a.sel.ModelName]
	m.MaxOutput = 4096
	p.Models[a.sel.ModelName] = m
	if _, err := c.Save(p); err != nil || a.ag == prev || a.sel.Model.MaxOutput != 4096 {
		t.Fatalf("当前模型未热更新：%v", err)
	}
}

func TestCatalogFirstProviderEnablesChat(t *testing.T) {
	a, err := buildApp(t.TempDir(), testEnv(nil, shellSet(true, true)), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	if a.ag != nil {
		t.Fatal("预期缺少密钥")
	}
	c := modelCatalog{a}
	p := rpc.ProviderChange{Name: "test", Protocol: config.ProtocolChat, BaseURL: "https://example.test/v1", APIKey: "private-value", Models: map[string]config.ModelParams{"test/model": {}}}
	if _, err := c.Save(p); err != nil {
		t.Fatal(err)
	}
	if a.ag == nil || a.rec == nil || a.sel.Ref() != "test/test/model" || a.disabled != "" {
		t.Fatal("新配置没有直接启用对话")
	}
	cfg, err := c.Provider("test")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(cfg)
	if strings.Contains(string(raw), "private-value") || !cfg.HasKey {
		t.Fatal("不得返回已保存的 API Key")
	}
	p.APIKey = ""
	p.Revision = cfg.Revision
	p.BaseURL = "https://other.test/v1"
	if _, err := c.credentials(p); err == nil {
		t.Fatal("变化地址必须重新输入密钥")
	}
}

func TestCatalogEmptyProviderAndDeletion(t *testing.T) {
	a, err := buildApp(t.TempDir(), testEnv(nil, shellSet(true, true)), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	c := modelCatalog{a}
	p := rpc.ProviderChange{Name: "empty", Protocol: config.ProtocolChat, BaseURL: "https://example.test/v1", APIKey: "key", Models: map[string]config.ModelParams{}}
	if _, err := c.Save(p); err != nil {
		t.Fatal(err)
	}
	index := c.Index()
	if a.ag != nil || !slices.Contains(index.Providers, p.Name) {
		t.Fatal("空渠道应可见，不能启动对话")
	}
	d := rpc.ModelDeletion{Kind: "model", Name: "openai-responses", Model: "gpt-5", Revision: index.Revision}
	if _, err := c.Delete(d); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Delete(rpc.ModelDeletion{Kind: "provider", Name: p.Name, Revision: index.Revision}); err == nil {
		t.Fatal("过期列表不能删除渠道商")
	}
	cfg, err := c.Provider(d.Name)
	if err != nil || len(cfg.Models) != 0 || !slices.Contains(c.Index().Providers, d.Name) {
		t.Fatalf("删除最后一个模型应保留无密钥渠道：%v", err)
	}
	if _, err := c.Delete(rpc.ModelDeletion{Kind: "provider", Name: d.Name, Revision: cfg.Revision}); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(c.Index().Providers, d.Name) {
		t.Fatal("仍然显示已删除渠道商")
	}
	p.APIKey, p.Revision = "", c.Index().Revision
	p.Models["model"] = config.ModelParams{}
	if _, err := c.Save(p); err != nil || a.ag == nil || a.sel.Ref() != "empty/model" {
		t.Fatalf("空渠道添加模型失败：%v", err)
	}
	d = rpc.ModelDeletion{Kind: "provider", Name: "deepseek", Revision: c.Index().Revision, Replacement: a.sel.Ref()}
	if _, err := c.Delete(d); err != nil || a.cfg.Default != a.sel.Ref() {
		t.Fatalf("默认渠道删除失败：%v", err)
	}
	d.Name, d.Revision = p.Name, c.Index().Revision
	if _, err := c.Delete(d); err == nil {
		t.Fatal("不能删除当前渠道商")
	}
	d.Kind, d.Model = "model", a.sel.ModelName
	if _, err := c.Delete(d); err == nil {
		t.Fatal("不能删除当前模型")
	}
}
