package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/shumengya/sprout/internal/agent"
	"github.com/shumengya/sprout/internal/agent/config"
)

func writePluginFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestPluginHookProcess(t *testing.T) {
	if os.Args[len(os.Args)-1] != "sprout-bundle-test" {
		return
	}
	var in struct {
		Prompt string `json:"prompt"`
	}
	if err := json.NewDecoder(os.Stdin).Decode(&in); err != nil {
		os.Exit(3)
	}
	root, _ := os.Getwd()
	if !sameHookDir(root, os.Getenv("SPROUT_PLUGIN_ROOT")) || !sameHookDir(root, os.Getenv("SPROUT_HOOK_DIR")) {
		os.Exit(4)
	}
	if err := os.WriteFile(filepath.Join(os.Getenv("SPROUT_PLUGIN_DATA"), "last.txt"), []byte(in.Prompt), 0600); err != nil {
		os.Exit(5)
	}
	fmt.Print("插件上下文")
	os.Exit(0)
}

func TestPluginBundleLifecycle(t *testing.T) {
	data, cwd := t.TempDir(), t.TempDir()
	srv := newEchoServer(t)
	backend := fakeMCPServer(t)
	defer backend.Close()
	writeServerConfig(t, data, srv.URL)
	root := filepath.Join(cwd, ".sprout", "plugins", "review")
	writePluginFile(t, filepath.Join(root, "plugin.jsonc"), `{"id":"review","kind":"bundle","version":"1.0",}`)
	prompt := filepath.Join(root, "prompts", "check.md")
	writePluginFile(t, prompt, "审查 $ARGUMENTS")
	writePluginFile(t, filepath.Join(root, "agents", "reviewer.md"), "---\ndescription: 插件审查员\n---\n请审查代码")
	writeSkillAt(t, filepath.Join(root, "skills", "guide"), "guide")
	writeMCPConfig(t, root, `{"servers":{"local":{"enable":true,"url":"`+backend.URL+`/mcp","excludeTools":["secret"]}}}`)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	quoted, _ := json.Marshal(exe)
	writePluginFile(t, config.HooksPath(root), `{"hooks":{"UserPromptSubmit":[{"hooks":[{"type":"command","command":`+string(quoted)+`,"args":["-test.run=^TestPluginHookProcess$","--","sprout-bundle-test"]}]}]}}`)
	e := testEnv(nil, shellSet(true, true))
	e.cwd = cwd
	a, err := buildApp(data, e, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	a.waitMCP()
	info, notes := a.applyMCP()
	if len(info.Plugins) != 1 || info.Plugins[0].Err != "" || len(info.MCP) != 1 || info.MCP[0].Name != "review:local" || !slices.Contains(a.reg.Names(), "echo") {
		t.Fatal(info.Plugins, info.MCP, notes, a.notices)
	}
	store := skillStore{a}
	if text, err := store.Trigger("review:guide", "任务"); err != nil || !strings.Contains(text, "正文") {
		t.Fatal(text, err)
	}
	if _, err := store.Rescan(); err != nil {
		t.Fatal(err)
	}
	if _, err := (mcpStore{a}).Refresh(); err != nil {
		t.Fatal(err)
	}
	a.applyMCP()
	if err := a.ag.Run(t.Context(), agent.Input{Text: "/review:check a & $HOME"}, nil); err != nil {
		t.Fatal(err)
	}
	srv.mu.Lock()
	first := srv.bodies[0]
	srv.mu.Unlock()
	for _, want := range []string{"review:reviewer", "review:guide", "插件上下文", "审查 a"} {
		if !strings.Contains(first, want) {
			t.Fatalf("请求缺少 %q：%s", want, first)
		}
	}
	last := filepath.Join(cwd, ".sprout", "plugin-data", "review", "last.txt")
	if b, err := os.ReadFile(last); err != nil || string(b) != "审查 a & $HOME" {
		t.Fatal(string(b), err)
	}
	for _, file := range []string{config.SkillsPath(data), config.MCPPath(data), config.HooksPath(data)} {
		if b, err := os.ReadFile(file); err != nil || strings.Contains(string(b), "review:") {
			t.Fatal(file, err)
		}
	}
	before := len(a.ag.History())
	if _, err := a.reloadPlugins("review", false); err != nil {
		t.Fatal(err)
	}
	info, notes = a.applyMCP()
	if len(a.ag.History()) != before || info.Plugins[0].Enabled || len(info.MCP) > 0 || len(info.Skills) > 0 || len(a.plugins.prompts) > 0 || len(a.hooks) > 0 || slices.Contains(a.reg.Names(), "echo") {
		t.Fatal(info, notes)
	}
	if tool, _ := a.reg.Get("agent"); strings.Contains(tool.Description(), "review:reviewer") {
		t.Fatal("停用后仍可派出插件子代理")
	}
	writePluginFile(t, prompt, "新模板")
	if _, err := a.reloadPlugins("review", true); err != nil {
		t.Fatal(err)
	}
	a.applyMCP()
	if !slices.Contains(a.reg.Names(), "echo") || len(a.hooks["UserPromptSubmit"]) != 1 {
		t.Fatal(a.reg.Names(), a.hooks)
	}
	if err := a.ag.Run(t.Context(), agent.Input{Text: "/review:check 文件"}, nil); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(last); err != nil || string(b) != "新模板\n\n文件" {
		t.Fatal(string(b), err)
	}
}

func TestPluginScopeAndIsolation(t *testing.T) {
	data, cwd := t.TempDir(), t.TempDir()
	project := filepath.Join(cwd, ".sprout")
	for _, dir := range []string{data, project} {
		root := filepath.Join(dir, "plugins", "demo")
		writePluginFile(t, filepath.Join(root, "plugin.jsonc"), `{"kind":"bundle","id":"demo"}`)
		writePluginFile(t, filepath.Join(root, "prompts", "ping.md"), dir)
		writeMCPConfig(t, root, `{"servers":{"tool":{"command":"node","args":["${SPROUT_PLUGIN_ROOT}/scripts/tool.js"],"cwd":"scripts"}}}`)
	}
	writePluginFile(t, filepath.Join(project, "plugins.jsonc"), "{\n // 保留注释\n \"other\": false,\n}\n")
	writePluginFile(t, filepath.Join(data, "plugins", "bad", "plugin.jsonc"), `{"kind":"bundle","id":"bad"}`)
	writePluginFile(t, filepath.Join(data, "plugins", "bad", "hooks.jsonc"), `{"hooks":{"Typo":[]}}`)
	shells := shellSet(true, true)("", "")
	set, problems, err := loadPlugins(data, cwd, shells)
	if err != nil || len(problems) != 1 || len(set.info) != 2 || set.info[0].Err == "" || set.prompts["demo:ping"] != project {
		t.Fatal(set.info, problems, err)
	}
	root := filepath.Join(project, "plugins", "demo")
	spec := mcpSpec("demo:tool", set.servers["demo:tool"], os.Getenv)
	if spec.Dir != filepath.Join(root, "scripts") || spec.Env["SPROUT_PLUGIN_ROOT"] != root || spec.Env["SPROUT_PLUGIN_DATA"] != filepath.Join(project, "plugin-data", "demo") || !strings.HasPrefix(spec.Args[0], root) {
		t.Fatal(spec)
	}
	path := set.info[1].Registry
	if err := config.SetPluginEnabled(path, "demo", false); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(path); err != nil || !strings.Contains(string(b), "保留注释") || !strings.Contains(string(b), `"other": false`) {
		t.Fatal(string(b), err)
	}
	set, _, err = loadPlugins(data, cwd, shells)
	if err != nil || len(set.prompts) > 0 || len(set.servers) > 0 {
		t.Fatal("项目停用不应回退到全局", err, set)
	}
	set, _, err = loadPlugins(data, t.TempDir(), shells)
	if err != nil || set.prompts["demo:ping"] != data {
		t.Fatal("项目开关不应影响全局", err, set)
	}
}

func TestPluginExampleRun(t *testing.T) {
	t.Run("demo", func(t *testing.T) {
		testPluginExample(t, "demo", "/demo:hello 树萌芽", "向「树萌芽」打招呼")
	})
	t.Run("code-review", func(t *testing.T) {
		testPluginExample(t, "code-review", "/code-review:check 当前提交",
			"请审查以下范围的代码：当前提交", "code-review:reviewer", "审查代码变更时核对调用方")
	})
}

func testPluginExample(t *testing.T, id, command string, wants ...string) {
	t.Helper()
	data := t.TempDir()
	src := filepath.Join("..", "..", "examples", "plugins", id)
	dst := filepath.Join(data, "plugins", id)
	if err := os.CopyFS(dst, os.DirFS(src)); err != nil {
		t.Fatal(err)
	}
	srv := newEchoServer(t)
	writeServerConfig(t, data, srv.URL)
	t.Chdir(t.TempDir())
	if code, _, stderr := run("--data-dir", data, "run", command); code != 0 {
		t.Fatal(code, stderr)
	}
	srv.mu.Lock()
	defer srv.mu.Unlock()
	for _, want := range wants {
		if !strings.Contains(srv.bodies[0], want) {
			t.Fatalf("示例未生效，找不到 %s", want)
		}
	}
}

func TestPluginReloadKeepsIndependentMCP(t *testing.T) {
	data := t.TempDir()
	srv := fakeMCPServer(t)
	defer srv.Close()
	writeServerConfig(t, data, newEchoServer(t).URL)
	writeMCPConfig(t, data, `{"servers":{"original":{"enable":true,"url":"`+srv.URL+`/mcp"}}}`)
	a, err := buildApp(data, testEnv(nil, shellSet(true, true)), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	a.waitMCP()
	old, _ := a.mcpSnapshot()
	original := old.clients["original"]
	if original == nil {
		t.Fatal(old.servers)
	}
	root := filepath.Join(data, "plugins", "demo")
	writePluginFile(t, filepath.Join(root, "plugin.jsonc"), `{"kind":"bundle","id":"demo"}`)
	writeMCPConfig(t, root, `{"servers":{"extra":{"enable":true,"url":"`+srv.URL+`/mcp"}}}`)
	if _, err := a.reloadPlugins("", false); err != nil {
		t.Fatal(err)
	}
	a.applyMCP()
	set, _ := a.mcpSnapshot()
	if set.clients["original"] != original || set.clients["demo:extra"] == nil {
		t.Fatal(set.servers)
	}
	if _, err := a.reloadPlugins("demo", false); err != nil {
		t.Fatal(err)
	}
	a.applyMCP()
	set, _ = a.mcpSnapshot()
	if len(set.servers) != 1 || set.clients["original"] != original || !slices.Contains(a.reg.Names(), "echo") {
		t.Fatal(set.servers, a.reg.Names())
	}
}
