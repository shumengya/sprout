package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWebUITemplateIsValidAndUsesDefaults(t *testing.T) {
	p := filepath.Join(t.TempDir(), "webui.jsonc")
	if created, err := EnsureWebUITemplate(p); err != nil || !created {
		t.Fatalf("首次应创建模板，得到 %v, %v", created, err)
	}
	f, err := LoadWebUI(p)
	if err != nil {
		t.Fatalf("模板自己必须能通过 LoadWebUI: %v", err)
	}
	if f.ListenAddr() != DefaultWebUIAddr || !f.Open() || len(f.AllowOrigins) != 0 {
		t.Errorf("模板的值应与默认值一致: %+v", f)
	}
	if created, _ := EnsureWebUITemplate(p); created {
		t.Error("已有文件不应覆盖")
	}
}

func TestWebUIDefaultsWhenFieldsOmitted(t *testing.T) {
	var f WebUIFile
	if f.ListenAddr() != "0.0.0.0:3939" || !f.Open() {
		t.Errorf("没写字段时应取默认值: addr=%s open=%v", f.ListenAddr(), f.Open())
	}
	f.Addr = "127.0.0.1:3939"
	if f.ListenAddr() != f.Addr {
		t.Errorf("显式指定的本机地址应保留，得到 %s", f.ListenAddr())
	}
}

func TestWebUIValidation(t *testing.T) {
	cases := map[string]string{
		`{"addr": "3939"}`:                                "必须是 host:port",
		`{"addr": "127.0.0.1:0"}`:                         "端口必须是",
		`{"addr": "127.0.0.1:abc"}`:                       "端口必须是",
		`{"allowOrigins": ["localhost:5173"]}`:            "http:// 或 https://",
		`{"allowOrigins": ["http://localhost:5173/app"]}`: "不能带路径",
		`{"allowOrigins": ["http://"]}`:                   "缺少主机名",
		`{"openBrowser": "yes"}`:                          "openBrowser",
	}
	for content, want := range cases {
		p := filepath.Join(t.TempDir(), "webui.jsonc")
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := LoadWebUI(p)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s 应报错含 %q，得到 %v", content, want, err)
		}
	}
	p := filepath.Join(t.TempDir(), "webui.jsonc")
	ok := `{"addr": "0.0.0.0:8080", "openBrowser": false, "allowOrigins": ["http://localhost:5173", "https://x.test/"]}`
	if err := os.WriteFile(p, []byte(ok), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := LoadWebUI(p)
	if err != nil || f.ListenAddr() != "0.0.0.0:8080" || f.Open() {
		t.Errorf("合法配置读取不对: %+v, %v", f, err)
	}
}

func TestWebUIExampleMatchesTemplate(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "examples", "webui.example.jsonc"))
	if err != nil {
		t.Fatal(err)
	}
	if !webuiTemplateMatches(b) {
		t.Fatal("webui.example.jsonc 与 config.WebUITemplate 不一致，请同步修改")
	}
}
