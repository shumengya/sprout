package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shumengya/sprout/internal/agent/platform"
)

func TestHookConfig(t *testing.T) {
	path := HooksPath(t.TempDir())
	set, err := LoadHooks(path, platform.Shells{})
	if err != nil || len(set) != 0 {
		t.Fatalf("模板不应启用命令: %v, %v", set, err)
	}
	example, err := os.ReadFile(filepath.Join("..", "..", "..", "examples", "hooks.example.jsonc"))
	if err != nil || strings.ReplaceAll(string(example), "\r\n", "\n") != HooksTemplate {
		t.Fatalf("示例与模板不同: %v", err)
	}
	data := "\ufeff" + `{ // 用户注释
 "hooks":{"BeforeTool":[{"command":"unused","enable":false},{"command":"check","matcher":"write|edit"},],},}`
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	set, err = LoadHooks(path, platform.Shells{})
	if err != nil || len(set["BeforeTool"]) != 1 {
		t.Fatalf("加载失败: %v, %v", set, err)
	}
	if got, _ := os.ReadFile(path); string(got) != data {
		t.Fatal("不应改写已有文件")
	}
	for _, bad := range []string{`{"Typo":[]}`, `{"BeforeTool":[{"command":"cmd","matcher":"["}]}`, `{"BeforeTool":[{"command":"cmd","mather":"read"}]}`, `{"TurnFinished":[{"command":"cmd","matcher":"abc"}]}`, `{"AfterTool":[{}]}`, `{"AfterTool":[{"command":"cmd","timeout":-1}]}`} {
		if err := os.WriteFile(path, []byte(`{"hooks":`+bad+`}`), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadHooks(path, platform.Shells{}); err == nil || !strings.Contains(err.Error(), path) {
			t.Errorf("未定位配置错误 %s: %v", bad, err)
		}
	}
}

func TestHooksFilenameAndLegacyFallback(t *testing.T) {
	dir := t.TempDir()
	old, path := filepath.Join(dir, "hook.jsonc"), HooksPath(dir)
	if filepath.Base(path) != "hooks.jsonc" {
		t.Fatal(path)
	}
	legacy := `{"hooks":{"BeforeTool":[{"command":"old-check","timeout":5000}]}}`
	if err := os.WriteFile(old, []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	set, err := LoadHooks(path, platform.Shells{})
	if err != nil || len(set["BeforeTool"]) != 1 {
		t.Fatalf("旧配置未生效: %v %v", set, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("不应该生成新模板遮盖旧配置")
	}
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if set, err := LoadHooks(path, platform.Shells{}); err != nil || len(set["BeforeTool"]) != 1 {
		t.Fatal("空文件不应覆盖旧规则", err)
	}
	data := `{"$schema":"schema.json","hooks":{"PreToolUse":[{"matcher":"^Bash$","hooks":[{"type":"command","command":"verify","args":[],"timeout":5}]}]}}`
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	set, err = LoadHooks(path, platform.Shells{})
	if err != nil || len(set) != 1 || len(set["PreToolUse"]) != 1 {
		t.Fatalf("新配置应独立生效: %v %v", set, err)
	}
	if got, err := os.ReadFile(old); err != nil || string(got) != legacy {
		t.Fatalf("旧文件被改动: %s %v", got, err)
	}
}

func TestHooksInvalidGroups(t *testing.T) {
	path := HooksPath(t.TempDir())
	for _, bad := range []string{
		`{"command":"check"}`, `{"hooks":[]}`, `{"hooks":[{"type":"prompt","command":"check"}]}`,
		`{"hooks":[{"type":"command","command":"check","args":[],"timeout":601}]}`,
		`{"hooks":[{"type":"command","command":"check","async":true,"args":[]}]}`,
		`{"hooks":[{"type":"command","command":"check","shell":"bash","args":[]}]}`,
		`{"hooks":[{"type":"command","command":"check","args":[],"timout":5}]}`,
		`{"command":"old","hooks":[{"type":"command","command":"check","args":[]}]}`,
	} {
		if err := os.WriteFile(path, []byte(`{"hooks":{"PreToolUse":[`+bad+`]}}`), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadHooks(path, platform.Shells{}); err == nil || !strings.Contains(err.Error(), path) {
			t.Errorf("未定位错误 %s: %v", bad, err)
		}
	}
}
