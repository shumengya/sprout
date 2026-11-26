package main

import (
	"os"
	"strings"
	"testing"

	"github.com/shumengya/sprout/internal/agent"
	"github.com/shumengya/sprout/internal/agent/config"
	"github.com/shumengya/sprout/internal/agent/event"
	"github.com/shumengya/sprout/internal/tui"
)

func toolEntries(store toolStore) map[string]tui.ToolEntry {
	out := map[string]tui.ToolEntry{}
	for _, t := range store.Tools() {
		out[t.Name] = t
	}
	return out
}

// 面板停用内置工具后：写回 tools.jsonc，重建的 agent 不再把它发给模型；再启用又回来。
func TestToolStoreToggleBuiltinRebuildsAgent(t *testing.T) {
	srv := newModelServer(t, "bash")
	dir := t.TempDir()
	writeServerConfig(t, dir, srv.URL)
	a, err := buildApp(dir, testEnv(nil, shellSet(true, false)), nil)
	if err != nil || a.ag == nil {
		t.Fatalf("装配失败: %v / %s", err, a.disabled)
	}
	defer a.close()

	store := toolStore{a: a}
	got := toolEntries(store)
	if e := got["edit"]; !e.Builtin || !e.Enabled || !e.Active || strings.HasPrefix(e.Detail, "内置") {
		t.Fatalf("edit = %+v", e)
	}
	// 开着但本机没有 powershell：标成不可用并给出原因。
	if p := got["powershell"]; !p.Enabled || p.Active || !strings.Contains(p.Detail, "本机不可用") {
		t.Errorf("powershell = %+v", p)
	}

	if _, err := store.SetTool("edit", false); err != nil {
		t.Fatal(err)
	}
	f, err := config.LoadTools(config.ToolsPath(dir))
	if err != nil || f.Enabled("edit") {
		t.Fatalf("应写回 tools.jsonc: %v", err)
	}
	before := a.ag
	a.applyMCP() // TUI 会在空闲时做这一步
	if a.ag == before {
		t.Fatal("改工具开关后应重建 agent")
	}
	if e := toolEntries(store)["edit"]; e.Enabled || e.Active || e.Detail != "已停用" {
		t.Errorf("停用后 edit = %+v", e)
	}
	if err := a.ag.Run(t.Context(), agent.Input{Text: "你好"}, event.SinkFunc(func(event.Event) {})); err != nil {
		t.Fatal(err)
	}
	if req := srv.bodies[len(srv.bodies)-1]; strings.Contains(req, `"edit"`) || !strings.Contains(req, `"read"`) {
		t.Errorf("停用的 edit 不该再发给模型，其余工具照旧:\n%s", req)
	}

	if _, err := store.SetTool("edit", true); err != nil {
		t.Fatal(err)
	}
	a.applyMCP()
	if e := toolEntries(store)["edit"]; !e.Active {
		t.Errorf("重新启用后 edit = %+v", e)
	}
	if b, _ := os.ReadFile(config.ToolsPath(dir)); !strings.Contains(string(b), "// edit：") {
		t.Error("写回时不应丢掉模板里的注释")
	}
}
