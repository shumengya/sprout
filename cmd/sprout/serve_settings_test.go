package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shumengya/sprout/internal/agent/config"
)

func TestRuntimeSettings(t *testing.T) {
	dir, cwd := t.TempDir(), t.TempDir()
	writeServerConfig(t, dir, "http://127.0.0.1:1")
	project := filepath.Join(cwd, ".sprout")
	writeSkillAt(t, filepath.Join(project, "skills", "demo"), "demo")
	for path, text := range map[string]string{
		config.AgentsPath(dir):          "全局规则",
		filepath.Join(cwd, "AGENTS.md"): "项目规则",
		config.HooksPath(project):       `{"hooks":{"PreToolUse":[{"matcher":"read","hooks":[{"type":"command","name":"检查","command":"private-command","args":[],"timeout":5},{"type":"command","enable":false}]}]}}`,
		config.MCPPath(dir):             `{"servers":{"docs":{"enable":false,"url":"https://example.org/private-endpoint","headers":{"Authorization":"private-token"}}}}`,
	} {
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	e := testEnv(nil, shellSet(false, false))
	e.cwd = cwd
	a, err := buildApp(dir, e, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	a.waitMCP()
	b := &rpcBackend{a: a}
	s := b.Settings()
	if len(s.MCP) != 1 || s.MCP[0].Status != "disabled" || s.MCP[0].Scope != "全局" {
		t.Fatalf("MCP: %+v", s.MCP)
	}
	if len(s.Hooks) != 1 || s.Hooks[0].Scope != "项目" || s.Hooks[0].Name != "检查" || s.Hooks[0].Matcher != "read" || s.Hooks[0].TimeoutMS != 5000 {
		t.Fatalf("Hooks: %+v", s.Hooks)
	}
	if len(s.Instructions) < 2 || s.Instructions[0].Text != "全局规则" || s.Instructions[len(s.Instructions)-1].Text != "项目规则" {
		t.Fatalf("说明顺序: %+v", s.Instructions)
	}
	if raw, _ := json.Marshal(s); strings.Contains(string(raw), "private-") {
		t.Fatal("设置暴露了命令或认证配置")
	}
	if len(s.Skills) != 1 || s.Skills[0].Scope != "项目" || !s.Skills[0].Enabled {
		t.Fatalf("技能: %+v", s.Skills)
	}
	if names := b.Info().Skills; len(names) != 1 || names[0] != "demo" {
		t.Fatal(names)
	}
	if prompt, err := b.TriggerSkill("DEMO", "检查"); err != nil || !strings.Contains(prompt, "任务：检查") {
		t.Fatal(prompt, err)
	}
	old := a.ag
	if _, err := b.SetEnabled("skill", "demo", "", false); err != nil {
		t.Fatal(err)
	}
	if a.ag == old || len(a.activeSkills()) != 0 || b.Settings().Skills[0].Enabled {
		t.Fatal("未按新技能目录重建 agent")
	}
	if _, err := b.TriggerSkill("demo", "检查"); err == nil || len(b.Info().Skills) != 0 {
		t.Fatal("停用的技能仍可触发或出现在补全中")
	}
	reg, err := loadSkillRegistry(dir, cwd)
	if err != nil {
		t.Fatal(err)
	}
	if sk, ok := reg.project.Entry("demo"); !ok || sk.Enable {
		t.Fatal("技能未写回项目注册表")
	}
}

func TestSubagentTypes(t *testing.T) {
	data, cwd := t.TempDir(), t.TempDir()
	writeServerConfig(t, data, "http://127.0.0.1:1")
	project := filepath.Join(cwd, ".sprout")
	writePluginFile(t, filepath.Join(data, "agents", "review.md"), "---\ndescription: 全局审查\n---\n")
	writePluginFile(t, filepath.Join(project, "agents", "review.md"), "---\ndescription: 项目审查\n---\n私有提示词")
	root := filepath.Join(project, "plugins", "demo")
	writePluginFile(t, filepath.Join(root, "plugin.jsonc"), `{"kind":"bundle","id":"demo"}`)
	writePluginFile(t, filepath.Join(root, "agents", "guide.md"), "---\ndescription: 插件向导\n---\n")
	e := testEnv(nil, shellSet(false, false))
	e.cwd = cwd
	a, err := buildApp(data, e, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	types := (&rpcBackend{a: a}).SubagentTypes()
	if len(types) != 4 || types[0].Name != "explore" || types[0].Source != "内置" || types[1].Name != "general" || types[1].Scope != "全局" ||
		types[2].Description != "项目审查" || types[2].Scope != "项目" || types[3].Name != "demo:guide" || types[3].Scope != "项目" {
		t.Fatal(types)
	}
}

func TestPluginSettingsInheritScope(t *testing.T) {
	for _, scope := range []string{"全局", "项目"} {
		t.Run(scope, func(t *testing.T) {
			data, cwd := t.TempDir(), t.TempDir()
			writeServerConfig(t, data, "http://127.0.0.1:1")
			base := data
			if scope == "项目" {
				base = filepath.Join(cwd, ".sprout")
			}
			root := filepath.Join(base, "plugins", "demo")
			writePluginFile(t, filepath.Join(root, "plugin.jsonc"), `{"kind":"bundle","id":"demo"}`)
			writeMCPConfig(t, root, `{"servers":{"docs":{"enable":false,"command":"node"}}}`)
			writeSkillAt(t, filepath.Join(root, "skills", "guide"), "guide")
			writePluginFile(t, config.HooksPath(root), `{"hooks":{"PreToolUse":[{"hooks":[{"type":"command","command":"check","args":[]}]}]}}`)
			e := testEnv(nil, shellSet(false, false))
			e.cwd = cwd
			a, err := buildApp(data, e, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer a.close()
			s := (&rpcBackend{a: a}).Settings()
			if len(s.MCP) != 1 || s.MCP[0].Scope != "插件" || s.MCP[0].PluginScope != scope ||
				len(s.Skills) != 1 || s.Skills[0].Scope != "插件" || s.Skills[0].PluginScope != scope ||
				len(s.Hooks) != 1 || s.Hooks[0].Scope != "插件" || s.Hooks[0].PluginScope != scope {
				t.Fatal(s.MCP, s.Skills, s.Hooks, a.notices)
			}
		})
	}
}

func TestRuntimeMCPSettings(t *testing.T) {
	srv := fakeMCPServer(t)
	defer srv.Close()
	a, _ := mcpApp(t, `{"servers":{"fake":{"enable":true,"url":"`+srv.URL+`/mcp"}}}`)
	b := &rpcBackend{a: a}
	if s := b.Settings().MCP[0]; s.Status != "connected" || len(s.Tools) != 2 {
		t.Fatalf("服务端信息: %+v", s)
	}
	if _, err := b.SetEnabled("mcp", "fake", "missing", false); err == nil {
		t.Fatal("不能把不存在的工具写进排除列表")
	}
	if _, err := b.SetEnabled("mcp", "fake", "echo", false); err != nil {
		t.Fatal(err)
	}
	if _, ok := a.reg.Get("echo"); ok {
		t.Fatal("工具开关未生效")
	}
	if _, err := b.SetEnabled("mcp", "fake", "", false); err != nil {
		t.Fatal(err)
	}
	if s := b.Settings().MCP[0]; s.Status != "disabled" || s.Enabled || len(s.Tools) != 0 {
		t.Fatalf("停用后: %+v", s)
	}
}

func TestRPCSettingsShareStores(t *testing.T) {
	dir, cwd := t.TempDir(), t.TempDir()
	writeServerConfig(t, dir, "http://127.0.0.1:1")
	writePluginFile(t, filepath.Join(cwd, ".sprout", "plugins", "demo", "plugin.jsonc"), `{"id":"demo","kind":"bundle","version":"1"}`)
	e := testEnv(nil, shellSet(false, false))
	e.cwd = cwd
	a, err := buildApp(dir, e, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	a.waitMCP()
	b := &rpcBackend{a: a}
	if len(b.Settings().Tools) == 0 || len(b.Settings().Plugins) != 1 {
		t.Fatal("缺少工具或插件")
	}
	if _, err := b.SetEnabled("tool", "read", "", false); err != nil {
		t.Fatal(err)
	}
	if _, ok := a.reg.Get("read"); ok {
		t.Fatal("工具仍在注册表中")
	}
	if _, err := b.SetEnabled("plugin", "demo", "", false); err != nil || b.Settings().Plugins[0].Enabled {
		t.Fatal(err)
	}
	if _, err := b.SetEnabled("plugin", "bad", "", true); err == nil {
		t.Fatal("未知插件不应重载")
	}
	writeSkillAt(t, filepath.Join(cwd, ".sprout", "skills", "newskill"), "newskill")
	for _, kind := range []string{"skills", "plugins", "mcp"} {
		if _, err := b.ReloadSettings(kind); err != nil {
			t.Fatal(err)
		}
	}
	if len(b.Info().Skills) != 1 || b.Info().Skills[0] != "newskill" {
		t.Fatal(b.Info().Skills)
	}
	if _, err := (contextStore{a}).Set("8k"); err != nil || b.Info().ContextWindow != 8000 {
		t.Fatal(b.Info().ContextWindow, err)
	}
}
