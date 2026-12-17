package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHookConfig(t *testing.T) {
	path := HookPath(t.TempDir())
	set, err := LoadHooks(path)
	if err != nil || len(set) != 0 {
		t.Fatalf("模板不应启用命令: %v, %v", set, err)
	}
	example, err := os.ReadFile(filepath.Join("..", "..", "..", "examples", "hook.example.jsonc"))
	if err != nil || strings.ReplaceAll(string(example), "\r\n", "\n") != HookTemplate {
		t.Fatalf("示例与模板不同: %v", err)
	}
	data := "\ufeff" + `{ // 用户注释
 "hooks":{"BeforeTool":[{"command":"unused","enable":false},{"command":"check","matcher":"write|edit"},],},}`
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	set, err = LoadHooks(path)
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
		if _, err := LoadHooks(path); err == nil || !strings.Contains(err.Error(), path) {
			t.Errorf("未定位配置错误 %s: %v", bad, err)
		}
	}
}
