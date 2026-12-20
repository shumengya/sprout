package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shumengya/sprout/internal/agent/config"
)

// macOS 的临时目录可以同时通过 /var 和 /private/var 访问。
func sameHookDir(a, b string) bool {
	left, err := os.Stat(a)
	if err != nil {
		return false
	}
	right, err := os.Stat(b)
	return err == nil && os.SameFile(left, right)
}

func TestProjectHookProcess(t *testing.T) {
	if os.Args[len(os.Args)-1] != "sprout-project-hook" {
		return
	}
	var in struct {
		Cwd   string `json:"cwd"`
		Extra string `json:"additional_context"`
	}
	if err := json.NewDecoder(os.Stdin).Decode(&in); err != nil {
		os.Exit(3)
	}
	dir, _ := os.Getwd()
	if !sameHookDir(dir, os.Getenv("SPROUT_HOOK_DIR")) || !sameHookDir(in.Cwd, os.Getenv("CLAUDE_PROJECT_DIR")) {
		os.Exit(4)
	}
	if sameHookDir(dir, filepath.Join(in.Cwd, ".sprout")) {
		if in.Extra != "global-hook" {
			os.Exit(5)
		}
		fmt.Print("project-hook")
	} else {
		fmt.Print("global-hook")
	}
	os.Exit(0)
}

func TestProjectHookAutoMerge(t *testing.T) {
	data, cwd := t.TempDir(), t.TempDir()
	t.Chdir(cwd)
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	srv := newEchoServer(t)
	writeServerConfig(t, data, srv.URL)
	project := filepath.Join(cwd, ".sprout")
	if err := os.Mkdir(project, 0700); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	quoted, _ := json.Marshal(exe)
	cfg := `{"hooks":{"UserPromptSubmit":[{"hooks":[{"type":"command","command":` + string(quoted) + `,"args":["-test.run=^TestProjectHookProcess$","--","sprout-project-hook"]}]}]}}`
	write := func(path, content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(config.HooksPath(data), cfg)
	write(config.HooksPath(project), cfg)
	if code, _, stderr := run("--data-dir", data, "run", "测试"); code != 0 {
		t.Fatal(code, stderr)
	}
	write(config.HooksPath(project), `{"hooks":{"Typo":[]}}`)
	if code, _, stderr := run("--data-dir", data, "run", "测试"); code == 0 || !strings.Contains(stderr, config.HooksPath(project)) || !strings.Contains(stderr, "Typo") {
		t.Fatal(code, stderr)
	}
	// 从子目录启动不向上搜索项目规则。
	child := filepath.Join(cwd, "child")
	if err := os.Mkdir(child, 0700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(child)
	if code, _, stderr := run("--data-dir", data, "run", "测试"); code != 0 {
		t.Fatal(code, stderr)
	}
	srv.mu.Lock()
	defer srv.mu.Unlock()
	if len(srv.bodies) != 2 {
		t.Fatalf("模型请求数：%d", len(srv.bodies))
	}
	if body := srv.bodies[0]; strings.Count(body, "global-hook") != 1 || strings.Count(body, "project-hook") != 1 {
		t.Fatal("两层规则应各执行一次", body)
	}
	if body := srv.bodies[1]; !strings.Contains(body, "global-hook") || strings.Contains(body, "project-hook") {
		t.Fatal("子目录只应加载全局规则", body)
	}
}

func TestProjectHooksOnlyUseCurrentWorkspace(t *testing.T) {
	data, cwd := t.TempDir(), t.TempDir()
	e := testEnv(nil, shellSet(true, true))
	e.cwd = cwd
	dir := projectDir(data, cwd)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	cfg := []byte(`{"hooks":{"BeforeTool":[{"command":"never"}]}}`)
	for _, name := range []string{"hook.jsonc", "hooks.local.jsonc"} {
		if err := os.WriteFile(filepath.Join(dir, name), cfg, 0600); err != nil {
			t.Fatal(err)
		}
	}
	a, err := buildApp(data, e, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	if len(a.hooks) != 0 {
		t.Fatal("不应读取其他项目配置文件")
	}
	if _, err := os.Stat(config.HooksPath(dir)); !os.IsNotExist(err) {
		t.Fatal("不应生成项目模板")
	}
	if err := os.WriteFile(config.HooksPath(dir), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if set, err := config.LoadProjectHooks(config.HooksPath(dir), e.detect("", "")); err != nil || len(set) != 0 {
		t.Fatal("空项目配置不应回退到旧文件", err)
	}
	if err := os.WriteFile(config.HooksPath(dir), cfg, 0600); err != nil {
		t.Fatal(err)
	}
	b, err := buildApp(dir, e, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer b.close()
	if len(b.hooks["BeforeTool"]) != 1 {
		t.Fatal("同一目录应只加载全局配置")
	}
}
