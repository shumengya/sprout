package config

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestSaveProviderPreservesJSONC(t *testing.T) {
	path := filepath.Join(t.TempDir(), "models.jsonc")
	raw := []byte("\xef\xbb\xbf" + `{
  "default":"p/a", "fastModel":"p/b",
  "providers": {
    "p": { "protocol":"openai-chat", "baseUrl":"https://example.test/v1", "apiKey":"existing", "apiKeyEnv":"API_ENV",
      "models":{
        // 保留说明
        "a":{"contextWindow":123, "vision":true, "effort":{"levels":["low","high"]},"private":1},
        "b":{},"old/one":{},
      }
    },
    "other":{"baseUrl":"https://other.test","protocol":"google-generate","models":{}},
  }
}`)
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	off := false
	models := map[string]ModelParams{"a": {ContextWindow: 456, Tools: &off}, "b": {}, "x/~beta": {MaxOutput: 321}}
	if err := SaveProvider(path, "p", ProtocolChat, "https://example.test/v1", "", models); err != nil {
		t.Fatal(err)
	}
	got, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	p := got.Providers["p"]
	if p.APIKey != "existing" || p.APIKeyEnv != "API_ENV" || len(p.Models) != 3 || p.Models["a"].Effort == nil || p.Models["a"].Vision != nil || p.Models["a"].SupportsTools() || p.Models["a"].ContextWindow != 456 || p.Models["x/~beta"].MaxOutput != 321 {
		t.Fatalf("保存不完整: %+v", p.Models)
	}
	contents, _ := os.ReadFile(path)
	for _, want := range []string{"\xef\xbb\xbf", "// 保留说明", `"private":1`, `"other":{"baseUrl":"https://other.test","protocol":"google-generate","models":{}}`} {
		if !bytes.Contains(contents, []byte(want)) {
			t.Fatalf("丢失 %s: %s", want, contents)
		}
	}
	for _, id := range []string{"a", "b"} {
		if err := SaveProvider(path, "p", ProtocolChat, p.BaseURL, "", map[string]ModelParams{id: {}}); err == nil {
			t.Fatal("不应删除被引用的模型")
		}
	}
	if err := SaveProvider(path, "p", ProtocolChat, p.BaseURL, "", map[string]ModelParams{"a": {}, "b": {MaxTokensParam: "bad"}}); err == nil {
		t.Fatal("应拒绝非法参数")
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(contents, after) {
		t.Fatal("失败后没有回滚")
	}
	if err := SaveProvider(path, "new", ProtocolResponses, "https://example.test/v1", "new-key", models); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil || cfg.Providers["new"].APIKey != "new-key" || len(cfg.Providers) != 3 {
		t.Fatalf("添加供应商失败: %v", err)
	}
}

func TestRemoveModelAndProvider(t *testing.T) {
	path := filepath.Join(t.TempDir(), "models.jsonc")
	raw := []byte("\xef\xbb\xbf" + `{
      "default":"p~/org/a~b", "fastModel":"p~/other",
      "providers":{
        "p~":{"protocol":"openai-chat","baseUrl":"https://example.test","apiKey":"old-key","models":{"org/a~b":{},"other":{}}},
        // 保留说明
        "keep":{"protocol":"openai-chat","baseUrl":"https://keep.test","models":{"org/a~b":{"private":1}}},
      }
    }`)
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	for _, replacement := range []string{"", "missing/id"} {
		if err := RemoveModel(path, "p~", "org/a~b", replacement); err == nil {
			t.Fatal("不可破坏默认引用")
		}
	}
	if err := SaveProvider(path, "p~", ProtocolChat, "https://example.test", "", nil); err == nil {
		t.Fatal("不可省略 models")
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(after, raw) {
		t.Fatal("失败未回滚")
	}
	if err := RemoveModel(path, "p~", "org/a~b", "keep/org/a~b"); err != nil {
		t.Fatal(err)
	}
	f, err := Load(path)
	if err != nil || f.Default != "keep/org/a~b" || f.FastModel != "p~/other" || f.Providers["p~"].APIKey != "old-key" || len(f.Providers["p~"].Models) != 1 {
		t.Fatalf("删除单个模型错误: %v", err)
	}
	if err := RemoveModel(path, "p~", "org/a~b", ""); err == nil {
		t.Fatal("不存在的模型不能删除")
	}
	if err := RemoveModel(path, "p~", "", "keep/org/a~b"); err != nil {
		t.Fatal(err)
	}
	f, err = Load(path)
	if err != nil || len(f.Providers) != 1 || f.FastModel != f.Default {
		t.Fatalf("删除渠道商错误: %v", err)
	}
	after, _ = os.ReadFile(path)
	if !bytes.HasPrefix(after, []byte("\xef\xbb\xbf")) || bytes.Contains(after, []byte("old-key")) || !bytes.Contains(after, []byte("// 保留说明")) || !bytes.Contains(after, []byte(`"org/a~b":{"private":1}`)) {
		t.Fatal("其他渠道、注释或密钥处理错误")
	}
}
