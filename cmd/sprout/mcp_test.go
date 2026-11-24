package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/shumengya/sprout/internal/agent"
	"github.com/shumengya/sprout/internal/agent/config"
	"github.com/shumengya/sprout/internal/agent/mcp"
	"github.com/shumengya/sprout/internal/agent/skills"
	"github.com/shumengya/sprout/internal/agent/tool"
)

func TestExpandEnv(t *testing.T) {
	getenv := func(k string) string {
		if k == "TOKEN" {
			return "s3cret"
		}
		return ""
	}
	cases := map[string]string{
		"Bearer ${TOKEN}":     "Bearer s3cret",
		"${TOKEN}${TOKEN}":    "s3crets3cret",
		"${MISSING}":          "",
		"no refs at all":      "no refs at all",
		"a ${1bad} b":         "a ${1bad} b", // 不是合法的变量名，原样保留
		"${TOKEN}${MISSING}x": "s3cretx",
	}
	for in, want := range cases {
		if got := expandEnv(in, getenv); got != want {
			t.Errorf("expandEnv(%q) = %q，期望 %q", in, got, want)
		}
	}
}

func TestMCPSpecAppliesEnvHeadersAndTimeout(t *testing.T) {
	e := testEnv(map[string]string{"TOKEN": "abc"}, shellSet(true, true))
	spec := mcpSpec("srv", config.MCPServer{
		URL:            "https://x/mcp?k=${TOKEN}",
		Headers:        map[string]string{"Authorization": "Bearer ${TOKEN}"},
		Env:            map[string]string{"KEY": "${TOKEN}"},
		Args:           []string{"--token=${TOKEN}"},
		TimeoutSeconds: 7,
	}, e.getenv)

	if spec.URL != "https://x/mcp?k=abc" {
		t.Errorf("URL = %q", spec.URL)
	}
	if spec.Headers["Authorization"] != "Bearer abc" {
		t.Errorf("Headers = %v", spec.Headers)
	}
	if spec.Env["KEY"] != "abc" {
		t.Errorf("Env = %v", spec.Env)
	}
	if len(spec.Args) != 1 || spec.Args[0] != "--token=abc" {
		t.Errorf("Args = %v", spec.Args)
	}
	if spec.Timeout.Seconds() != 7 {
		t.Errorf("Timeout = %v", spec.Timeout)
	}
}

// fakeMCPServer 提供一个带 tools/list 与 tools/call 的旧版服务端。
func fakeMCPServer(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Method == "notifications/initialized" {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		reply := func(result any) {
			_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(req.ID), "result": result})
		}
		switch req.Method {
		case "initialize":
			w.Header().Set("Mcp-Session-Id", "s1")
			reply(map[string]any{"protocolVersion": "2025-06-18", "serverInfo": map[string]any{"name": "fake"}})
		case "tools/list":
			reply(map[string]any{"tools": []map[string]any{
				{"name": "echo", "description": "回显"},
				{"name": "secret", "description": "不该注册"},
			}})
		case "tools/call":
			reply(map[string]any{"content": []map[string]any{{"type": "text", "text": "ok"}}})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(req.ID),
				"error": map[string]any{"code": -32601, "message": "不支持"}})
		}
	})
	return httptest.NewServer(mux)
}

func TestMCPToolsAreRegisteredWithPlainNamesAndExclusions(t *testing.T) {
	srv := fakeMCPServer(t)
	defer srv.Close()

	f := &config.MCPFile{Servers: map[string]config.MCPServer{
		"fake": {Enable: true, URL: srv.URL + "/mcp", ExcludeTools: []string{"secret"}},
	}}
	e := testEnv(nil, shellSet(true, true))
	set := newMCPSet(f)
	connectMCP(context.Background(), set, f, e, slog.New(slog.DiscardHandler), mcp.LoadVersions(filepath.Join(t.TempDir(), "v.json")))
	if len(set.servers) != 1 {
		t.Fatalf("应连接一个服务端: %+v", set)
	}
	if set.servers[0].Err != "" {
		t.Fatalf("连接失败: %s", set.servers[0].Err)
	}
	if set.servers[0].ToolCount() != 1 {
		t.Errorf("被屏蔽的工具不该计入: ToolCount = %d", set.servers[0].ToolCount())
	}

	reg, notes := registerMCPInto(t, set, f)
	names := reg.Names()
	if strings.Join(names, ",") != "echo" {
		t.Fatalf("注册的工具 = %v（%v）", names, notes)
	}
	tl, _ := reg.Get("echo")
	if !strings.Contains(tl.Description(), "fake") {
		t.Errorf("描述应注明来源服务端: %q", tl.Description())
	}

	res, err := tl.Run(context.Background(), json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Stdout, "ok") {
		t.Errorf("结果 = %q", res.Stdout)
	}
}

func TestMCPConnectionFailureIsRecordedNotFatal(t *testing.T) {
	f := &config.MCPFile{Servers: map[string]config.MCPServer{
		"dead": {Enable: true, Command: "definitely-not-a-real-binary-xyz"},
	}}
	set := newMCPSet(f)
	connectMCP(context.Background(), set, f, testEnv(nil, shellSet(true, true)), slog.New(slog.DiscardHandler), mcp.LoadVersions(filepath.Join(t.TempDir(), "v.json")))
	if len(set.servers) != 1 || set.servers[0].Err == "" {
		t.Fatalf("失败应记录在 servers 里: %+v", set)
	}
	if len(set.clients) != 0 {
		t.Errorf("失败的服务端不该留下客户端")
	}
}

func TestSkillRootsOrderAndAgentsToggle(t *testing.T) {
	root := t.TempDir()
	dataDir, cwd, home := filepath.Join(root, "data", ".sprout"), filepath.Join(root, "work", "proj"), filepath.Join(root, "home")

	dirsOf := func(roots []skills.Root) []string {
		var dirs []string
		for _, r := range roots {
			dirs = append(dirs, r.Dir)
		}
		return dirs
	}
	roots := skillRoots(dataDir, cwd, home, true)
	want := []string{
		filepath.Join(cwd, ".sprout", "skills"),
		filepath.Join(dataDir, "skills"),
		filepath.Join(cwd, ".agents", "skills"),
		filepath.Join(home, ".agents", "skills"),
	}
	if got := dirsOf(roots); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("技能目录顺序 = %v，期望 %v", got, want)
	}
	// 项目级排在用户级前面，冲突时项目级赢。
	if roots[0].Source != skills.SourceProject || roots[1].Source != skills.SourceUser {
		t.Errorf("来源 = %+v", roots)
	}
	// scanAgents 关闭时 .agents 下的目录一律不扫。
	if got := dirsOf(skillRoots(dataDir, cwd, home, false)); strings.Join(got, "|") != strings.Join(want[:2], "|") {
		t.Errorf("关掉 scanAgents 后 = %v", got)
	}
	if got := skillRoots(dataDir, cwd, "", true); len(got) != 3 {
		t.Errorf("没有 home 时不该扫 ~/.agents/skills: %+v", got)
	}
	// cwd 不是绝对路径时不往上找项目技能（测试里的 cwd 常是相对路径）。
	if got := skillRoots(dataDir, "work/dir", home, true); len(got) != 2 {
		t.Errorf("相对 cwd 不扫项目级: %+v", got)
	}
	// 数据目录是 ~/.sprout 且在主目录里启动：.sprout/skills 只按用户级算一次。
	if got := skillRoots(filepath.Join(home, ".sprout"), home, home, false); len(got) != 1 || got[0].Source != skills.SourceUser {
		t.Errorf("工作目录的 .sprout 就是数据目录时 = %+v", got)
	}
}

// 数据目录下的技能首次扫描时自动登记进 skills.jsonc；注册表里的开关决定是否交给模型。
func TestSkillCatalogAutoRegistersDataDirSkills(t *testing.T) {
	dataDir := t.TempDir()
	for _, name := range []string{"demo", "other"} {
		dir := filepath.Join(dataDir, "skills", name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		body := "---\nname: " + name + "\ndescription: 演示技能。\n---\n正文\n"
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	cfg, list, problems, err := skillCatalog(dataDir, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(problems) != 0 {
		t.Fatalf("不应有问题: %v", problems)
	}
	if len(list) != 2 || len(cfg.global.Skills) != 2 {
		t.Fatalf("技能 = %+v，注册表 = %+v", list, cfg)
	}
	if !cfg.ScansAgents() {
		t.Error("模板默认开启 scanAgents")
	}
	for name, e := range cfg.global.Skills {
		if e.Path == "" || !e.Enable {
			t.Errorf("自动注册应写路径并启用: %s = %+v", name, e)
		}
	}
	infos := skillInfos(list, cfg)
	if len(infos) != 2 || !infos[0].Enabled || infos[0].Path == "" {
		t.Errorf("skillInfos = %+v", infos)
	}

	// 第二次扫描不会重复写入，也不会把用户改过的开关覆盖掉。
	if err := config.SetSkillEnabled(config.SkillsPath(dataDir), "demo", false); err != nil {
		t.Fatal(err)
	}
	cfg, list, _, err = skillCatalog(dataDir, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if e := cfg.global.Skills["demo"]; e.Enable {
		t.Error("重扫不该把停用的技能改回启用")
	}
	if len(list) != 2 || len(cfg.global.Skills) != 2 {
		t.Errorf("重扫后技能 = %+v，注册表 = %+v", list, cfg)
	}
}

func TestLoadMCPConfigCreatesTemplateOnce(t *testing.T) {
	dataDir := t.TempDir()
	f, err := loadMCPConfig(dataDir, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Servers) != 0 {
		t.Errorf("模板不该启用服务端: %+v", f.Servers)
	}
	if b, err := os.ReadFile(config.MCPPath(dataDir)); err != nil || !strings.Contains(string(b), "excludeTools") {
		t.Errorf("应生成带说明的模板: %v", err)
	}
}

// connectFake 把 servers 里的每个服务端都连到同一个 fakeMCPServer（工具 echo、secret）。
func connectFake(t *testing.T, servers map[string]config.MCPServer) (*mcpSet, *config.MCPFile) {
	t.Helper()
	srv := fakeMCPServer(t)
	t.Cleanup(srv.Close)
	for name, s := range servers {
		s.Enable, s.URL = true, srv.URL+"/mcp"
		servers[name] = s
	}
	f := &config.MCPFile{Servers: servers}
	set := newMCPSet(f)
	connectMCP(context.Background(), set, f, testEnv(nil, shellSet(true, true)), slog.New(slog.DiscardHandler),
		mcp.LoadVersions(filepath.Join(t.TempDir(), "v.json")))
	for _, s := range set.servers {
		if s.Err != "" {
			t.Fatalf("连接 %s 失败: %s", s.Name, s.Err)
		}
	}
	return set, f
}

func TestMCPToolNameCollisionsAreQualified(t *testing.T) {
	// 两个服务端都有 echo：两个都改叫 <服务端>_echo，不看谁先连上。secret 只有 a 有，保留原名。
	set, f := connectFake(t, map[string]config.MCPServer{
		"a": {},
		"b": {ExcludeTools: []string{"secret"}},
	})
	reg, notes := registerMCPInto(t, set, f)
	if got := strings.Join(reg.Names(), ","); got != "a_echo,secret,b_echo" || len(notes) != 0 {
		t.Fatalf("注册的工具 = %s（%v）", got, notes)
	}
	tl, _ := reg.Get("a_echo")
	if !slices.Contains(tool.Aliases(tl), "mcp__a__echo") {
		t.Errorf("应保留旧名作别名，子代理的 mcp__a__* 才能匹配: %v", tool.Aliases(tl))
	}

	// 和内置 / tools.jsonc 的名字撞上同样改名。
	reg, _ = registerMCPInto(t, set, f, "secret")
	if got := strings.Join(reg.Names(), ","); got != "a_echo,a_secret,b_echo" {
		t.Errorf("撞了保留名后 = %s", got)
	}
}

func TestMCPToolOverrides(t *testing.T) {
	no := false
	set, f := connectFake(t, map[string]config.MCPServer{
		"a": {Tools: map[string]config.MCPToolOverride{
			"echo":    {Name: "say", Description: "改过的说明", Parallel: &no},
			"Secret":  {Name: "bash"}, // 用户指定的名字撞了保留名：跳过并说明，不自动改名
			"missing": {Description: "x"},
		}},
	})
	reg, notes := registerMCPInto(t, set, f, "bash")
	if got := strings.Join(reg.Names(), ","); got != "say" {
		t.Fatalf("注册的工具 = %s（%v）", got, notes)
	}
	tl, _ := reg.Get("say")
	if tl.Description() != "改过的说明" || tool.Parallel(tl) {
		t.Errorf("覆盖没生效: 描述 %q，可并行 %v", tl.Description(), tool.Parallel(tl))
	}
	if !slices.Contains(tool.Aliases(tl), "mcp__a__echo") {
		t.Errorf("包了 Decorator 后别名应还在: %v", tool.Aliases(tl))
	}
	joined := strings.Join(notes, "\n")
	for _, want := range []string{"bash（服务端 a）与已有工具重名", "servers.a.tools.secret.name", "servers.a.tools.missing 没有生效"} {
		if !strings.Contains(joined, want) {
			t.Errorf("提示缺少 %q:\n%s", want, joined)
		}
	}
}

// registerMCPInto 把 MCP 工具注册进一个新的空注册表，返回注册表与提示。reserved 里的名字视为已被占用。
func registerMCPInto(t *testing.T, set *mcpSet, f *config.MCPFile, reserved ...string) (*tool.Registry, []string) {
	t.Helper()
	reg := tool.NewRegistry()
	notes := registerMCPTools(reg, set, f, func(name string) bool { return slices.Contains(reserved, name) },
		func(tl tool.Tool, detail string) error {
			_ = detail
			return reg.Register(tl)
		}, slog.New(slog.DiscardHandler))
	return reg, notes
}

// 后台连接：buildApp 不等 MCP 就返回，连好后 applyMCP 把工具接进 agent，且对话历史不丢。
func TestBackgroundMCPIsAppliedAndKeepsHistory(t *testing.T) {
	model := newModelServer(t, "bash")
	mcpSrv := fakeMCPServer(t)
	defer mcpSrv.Close()

	dir := t.TempDir()
	writeServerConfig(t, dir, model.URL)
	cfg := `{"servers": {"fake": {"enable": true, "url": "` + mcpSrv.URL + `/mcp", "excludeTools": ["secret"]}}}`
	if err := os.WriteFile(config.MCPPath(dir), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}

	a, err := buildApp(dir, testEnv(nil, shellSet(true, true)), nil)
	if err != nil || a.ag == nil {
		t.Fatalf("装配失败: %v / %s", err, a.disabled)
	}
	defer a.close()
	if len(a.info.MCP) != 1 || !a.info.MCP[0].Pending {
		t.Fatalf("启动时应先显示连接中: %+v", a.info.MCP)
	}
	// 连接期间 agent 已经可用，只是还没有 MCP 工具。
	if _, ok := a.reg.Get("echo"); ok {
		t.Fatal("连好之前不该已经注册 MCP 工具")
	}
	before := a.ag
	before.Restore([]agent.Message{agent.NewTextMessage(agent.RoleUser, "早先的问题")}, "早先的摘要")

	a.waitMCP()
	info, notices := a.applyMCP()
	if len(notices) != 0 {
		t.Fatalf("不应有提示: %v", notices)
	}
	if len(info.MCP) != 1 || info.MCP[0].Pending || info.MCP[0].Err != "" || info.MCP[0].ToolCount() != 1 {
		t.Fatalf("连好后的状态 = %+v", info.MCP)
	}
	if _, ok := a.reg.Get("echo"); !ok {
		t.Fatalf("应注册 echo: %v", a.reg.Names())
	}
	if a.ag == before {
		t.Fatal("增加工具后应重建 agent")
	}
	if h := a.ag.History(); len(h) != 1 || a.ag.Summary() != "早先的摘要" {
		t.Errorf("重建后历史 = %d 条，摘要 = %q", len(h), a.ag.Summary())
	}
	// 版本缓存写下来了，下次启动可以跳过 server/discover。
	if _, err := os.Stat(config.MCPVersionsPath(dir)); err != nil {
		t.Errorf("应写出版本缓存: %v", err)
	}
}

// mcpApp 装配一个带 fake 服务端的 app，返回它和配置目录。
func mcpApp(t *testing.T, cfg string) (*app, string) {
	t.Helper()
	model := newModelServer(t, "bash")
	dir := t.TempDir()
	writeServerConfig(t, dir, model.URL)
	if err := os.WriteFile(config.MCPPath(dir), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	a, err := buildApp(dir, testEnv(nil, shellSet(true, true)), nil)
	if err != nil || a.ag == nil {
		t.Fatalf("装配失败: %v / %s", err, a.disabled)
	}
	t.Cleanup(a.close)
	a.waitMCP()
	a.applyMCP()
	return a, dir
}

// 面板停用服务端：写回 mcp.jsonc 的 enable，工具随之从 agent 的注册表里消失。
func TestMCPSetServerToggleWritesConfigAndRebuilds(t *testing.T) {
	srv := fakeMCPServer(t)
	defer srv.Close()
	a, dir := mcpApp(t, `{"servers": {"fake": {"enable": true, "url": "`+srv.URL+`/mcp", "excludeTools": ["secret"]}}}`)

	if _, ok := a.reg.Get("echo"); !ok {
		t.Fatalf("启用时应有工具: %v", a.reg.Names())
	}
	store := mcpStore{a}
	notice, err := store.SetServer("fake", false)
	if err != nil {
		t.Fatal(err)
	}
	a.applyMCP() // TUI 会在空闲时做这一步，这里手动模拟
	if !strings.Contains(notice, "已停用") {
		t.Errorf("提示 = %q", notice)
	}
	b, _ := os.ReadFile(config.MCPPath(dir))
	if !strings.Contains(string(b), `"enable": false`) {
		t.Errorf("应写回 enable=false:\n%s", b)
	}
	if _, ok := a.reg.Get("echo"); ok {
		t.Errorf("停用后 agent 里不该再有它的工具: %v", a.reg.Names())
	}
	if info, _ := a.applyMCP(); len(info.MCP) != 1 || info.MCP[0].Enabled {
		t.Errorf("停用后的状态 = %+v", info.MCP)
	}

	// 再启用：重新连上，工具回来。
	if _, err := store.SetServer("fake", true); err != nil {
		t.Fatal(err)
	}
	a.applyMCP()
	if _, ok := a.reg.Get("echo"); !ok {
		t.Errorf("重新启用后应恢复工具: %v", a.reg.Names())
	}
}

// 面板停用单个工具：写进 excludeTools，仅重建注册表，不重连。
func TestMCPSetToolWritesExcludeTools(t *testing.T) {
	srv := fakeMCPServer(t)
	defer srv.Close()
	a, dir := mcpApp(t, `{"servers": {"fake": {"enable": true, "url": "`+srv.URL+`/mcp", "excludeTools": ["secret"]}}}`)
	store := mcpStore{a}

	if _, err := store.SetTool("fake", "echo", false); err != nil {
		t.Fatal(err)
	}
	a.applyMCP()
	if _, ok := a.reg.Get("echo"); ok {
		t.Errorf("停用的工具不该注册: %v", a.reg.Names())
	}
	b, _ := os.ReadFile(config.MCPPath(dir))
	if !strings.Contains(string(b), `"echo"`) {
		t.Errorf("应写进 excludeTools:\n%s", b)
	}

	// 面板也能解除配置里原有的屏蔽。
	if _, err := store.SetTool("fake", "secret", true); err != nil {
		t.Fatal(err)
	}
	a.applyMCP()
	if _, ok := a.reg.Get("secret"); !ok {
		t.Errorf("解除屏蔽后应注册: %v", a.reg.Names())
	}
}

// 刷新：重读 mcp.jsonc 并重连，用户手工改过的地址也能生效。
func TestMCPRefreshPicksUpEditedConfig(t *testing.T) {
	first := fakeMCPServer(t)
	defer first.Close()
	a, dir := mcpApp(t, `{"servers": {"fake": {"enable": true, "url": "`+first.URL+`/mcp"}}}`)
	store := mcpStore{a}

	// 把一个不存在的地址写进配置再刷新：连接失败但不应让程序起不来。
	cfg := `{"servers": {"fake": {"enable": true, "url": "http://127.0.0.1:1/mcp", "timeoutSeconds": 1}}}`
	if err := os.WriteFile(config.MCPPath(dir), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	notice, err := store.Refresh()
	if err != nil {
		t.Fatal(err)
	}
	a.applyMCP()
	if !strings.Contains(notice, "连接失败") {
		t.Errorf("提示应说明失败: %q", notice)
	}
	if _, ok := a.reg.Get("echo"); ok {
		t.Error("连不上时不该注册工具")
	}
}
