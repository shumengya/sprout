package tui

import (
	"strings"
	"testing"
)

func TestPluginPanelAndPromptSuggestions(t *testing.T) {
	p := PluginInfo{ID: "demo", Name: "演示插件", Enabled: true, Source: "项目", Prompts: []string{"demo:check"}, Root: "插件目录"}
	var ops []string
	m := newSized(t, Options{Runner: scriptRunner(), Info: Info{Model: "test", Plugins: []PluginInfo{p}}, ReloadPlugins: func(id string, on bool) (string, error) {
		ops = append(ops, id)
		if id != "" {
			p.Enabled = on
			p.Prompts = nil
		}
		return "已刷新", nil
	}, ApplyMCP: func() (Info, []string) { return Info{Model: "test", Plugins: []PluginInfo{p}}, nil }}, 120, 40)
	if items, _ := m.suggestionsFor("/demo:"); len(items) != 1 || items[0].value != "/demo:check " {
		t.Fatal(items)
	}
	m.in.SetValue("/plugins")
	m.Update(keyEnter)
	mustContain(t, plain(m), "轻量插件", "演示插件", "已加载 1/1", "1 Prompt")
	m.Update(keyEnter)
	mustContain(t, plain(m), "插件目录", "demo:check")
	_, cmd := m.Update(typed(" "))
	if !m.busy() {
		t.Fatal("重载时不能开始新一轮")
	}
	runCmd(m, cmd)
	if m.busy() || m.pluginCount() != "0/1" {
		t.Fatal(plain(m))
	}
	if items, _ := m.suggestionsFor("/demo:"); len(items) != 0 {
		t.Fatal(items)
	}
	_, cmd = m.Update(typed("r"))
	runCmd(m, cmd)
	if strings.Join(ops, ",") != "demo," {
		t.Fatal(ops)
	}
	m.Update(keyEsc)
	if m.panelOpen() {
		t.Fatal("Esc 应关闭插件面板")
	}
}
