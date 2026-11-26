package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSetToolEnabledOnTemplateKeepsComments(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tools.jsonc")
	if err := os.WriteFile(path, []byte(ToolsTemplate), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SetToolEnabled(path, ToolBash, false); err != nil {
		t.Fatal(err)
	}
	if err := SetToolEnabled(path, ToolEdit, false); err != nil {
		t.Fatal(err)
	}
	if err := SetToolEnabled(path, ToolEdit, true); err != nil {
		t.Fatal(err)
	}
	f, err := LoadTools(path)
	if err != nil {
		t.Fatal(err)
	}
	if f.Enabled(ToolBash) || !f.Enabled(ToolEdit) || !f.Enabled(ToolRead) {
		t.Errorf("开关 = bash %v edit %v read %v", f.Enabled(ToolBash), f.Enabled(ToolEdit), f.Enabled(ToolRead))
	}
	b, _ := os.ReadFile(path)
	// 只改了 bash 那一个值，其余文本（含全部注释）都应和模板一样。
	want := strings.Replace(ToolsTemplate, `"bash": { "enable": true }`, `"bash": { "enable": false }`, 1)
	if string(b) != want {
		t.Errorf("除开关外不应改动其他内容:\n%s", b)
	}
}

func TestSetToolEnabledAddsMissingBuiltin(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tools.jsonc")
	content := "{\n  \"tools\": {\n    // 只开了 read\n    \"read\": { \"enable\": true }\n  }\n}\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SetToolEnabled(path, ToolDelete, true); err != nil {
		t.Fatal(err)
	}
	f, err := LoadTools(path)
	if err != nil {
		t.Fatal(err)
	}
	if !f.Enabled(ToolDelete) || !f.Enabled(ToolRead) {
		t.Errorf("应补上 delete 条目并保留 read，得到 %+v", f.Tools)
	}
	if b, _ := os.ReadFile(path); !strings.Contains(string(b), "// 只开了 read") {
		t.Errorf("注释丢了:\n%s", b)
	}
}

func TestSetToolEnabledRejectsUnknownExternal(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tools.jsonc")
	content := "{ \"tools\": { \"read\": { \"enable\": true } } }\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SetToolEnabled(path, "supertool", true); err == nil || !strings.Contains(err.Error(), "没有工具") {
		t.Errorf("外部工具没有条目时应报错，得到 %v", err)
	}
	if b, _ := os.ReadFile(path); string(b) != content {
		t.Errorf("报错时不应改动文件:\n%s", b)
	}
}
