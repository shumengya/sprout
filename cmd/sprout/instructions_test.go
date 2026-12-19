package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/shumengya/sprout/internal/agent"
	"github.com/shumengya/sprout/internal/agent/config"
	"github.com/shumengya/sprout/internal/agent/event"
)

// 写一份 AGENTS.md，返回它的绝对路径。
func writeAgents(t *testing.T, dir, text string) string {
	t.Helper()
	path := filepath.Join(dir, config.AgentsFileName)
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestInstructionsOnlyGlobalAndWorkingDirectory(t *testing.T) {
	root := t.TempDir()
	dataDir := filepath.Join(root, "data")
	nested := filepath.Join(root, "proj", "sub")
	for _, d := range []string{dataDir, filepath.Join(root, "proj"), nested} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	globalPath := writeAgents(t, dataDir, "全局说明：回复用中文")
	writeAgents(t, root, "祖先目录说明")
	parentPath := writeAgents(t, filepath.Dir(nested), "父目录说明")
	b := &rpcBackend{a: &app{dataDir: dataDir, cwd: nested}}
	if docs, problems := loadInstructions(dataDir, nested); len(problems) != 0 || len(docs) != 1 || docs[0].Path != globalPath {
		t.Fatalf("工作目录没有说明时不应回退父目录：%+v %v", docs, problems)
	}
	projectPath := writeAgents(t, nested, "当前目录说明")
	docs, problems := loadInstructions(dataDir, nested)
	if len(problems) != 0 || len(docs) != 2 || docs[0].Scope != "全局" || docs[0].Path != globalPath || docs[1].Scope != "项目" || docs[1].Path != projectPath {
		t.Fatalf("只应依次加载全局和当前工作目录：%+v %v", docs, problems)
	}
	if files := b.InstructionFiles(); len(files) != 2 || files[0].Path != globalPath || files[1].Path != projectPath {
		t.Fatalf("设置页范围不正确：%+v", files)
	}
	if err := b.SaveInstruction(parentPath, "父目录说明", "修改"); err == nil {
		t.Fatal("不应允许通过设置修改父目录的 AGENTS.md")
	}
	if err := b.SaveInstruction(projectPath, "当前目录说明", "更新说明"); err != nil {
		t.Fatal(err)
	}
	if got := b.a.instr; len(got) != 2 || got[0].Path != globalPath || got[1].Text != "更新说明" {
		t.Fatalf("保存后加载了多余说明：%+v", got)
	}
}

func TestInstructionsSkipMissingAndEmpty(t *testing.T) {
	root := t.TempDir()
	dataDir := filepath.Join(root, "data")
	work := filepath.Join(root, "work")
	for _, d := range []string{dataDir, work} {
		os.MkdirAll(d, 0o755)
	}
	writeAgents(t, dataDir, "   \n\n") // 只有空白，等同空文件
	writeAgents(t, work, "真正的说明")
	docs, problems := loadInstructions(dataDir, work)
	if len(problems) != 0 {
		t.Fatalf("缺失或空白不算问题: %v", problems)
	}
	if len(docs) != 1 || docs[0].Text != "真正的说明" {
		t.Fatalf("只应保留有内容的文件: %+v", docs)
	}
}

func TestInstructionsTruncatedAtLimit(t *testing.T) {
	dir := t.TempDir()
	writeAgents(t, dir, strings.Repeat("说", maxInstructionBytes)) // 三字节一个字，远超上限
	docs, _ := loadInstructions(dir, dir)
	if len(docs) != 1 {
		t.Fatalf("docs = %+v", docs)
	}
	if len(docs[0].Text) > maxInstructionBytes+200 {
		t.Fatalf("没有截断: %d 字节", len(docs[0].Text))
	}
	if !strings.Contains(docs[0].Text, "已省略") {
		t.Error("截断处应注明")
	}
	// 截断不能切坏 UTF-8：否则发给服务端的请求会变成非法编码。
	if !utf8.ValidString(docs[0].Text) {
		t.Error("截断后不是合法的 UTF-8")
	}
}

// AGENTS.md 这类说明文件内容真的出现在发给模型的系统提示词里，并且带着来源路径。
func TestInstructionsReachModelRequest(t *testing.T) {
	srv := newModelServer(t, "bash")
	dir := t.TempDir()
	writeServerConfig(t, dir, srv.URL)
	writeAgents(t, dir, "AGENTS_SECRET_RULE：回答前先确认工作目录")
	a, err := buildApp(dir, testEnv(nil, shellSet(true, false)), nil)
	if err != nil || a.ag == nil {
		t.Fatalf("装配失败: %v / %s", err, a.disabled)
	}
	defer a.close()
	if err := a.ag.Run(t.Context(), agent.Input{Text: "你好"}, event.SinkFunc(func(event.Event) {})); err != nil {
		t.Fatal(err)
	}
	req := srv.bodies[0]
	// 请求体是 JSON，Windows 路径里的反斜杠会被转义，按同样方式编码后再比较。
	quoted, _ := json.Marshal(config.AgentsPath(dir))
	path := strings.Trim(string(quoted), `"`)
	for _, want := range []string{"## 用户与项目说明", "AGENTS_SECRET_RULE", path} {
		if !strings.Contains(req, want) {
			t.Errorf("请求里缺少 %q", want)
		}
	}
}

func TestInstructionEditorAppliesOnNextTurn(t *testing.T) {
	srv := newModelServer(t, "bash")
	dir, cwd := t.TempDir(), t.TempDir()
	writeServerConfig(t, dir, srv.URL)
	global := writeAgents(t, dir, "OLD_RULE\r\n")
	e := testEnv(nil, shellSet(true, false))
	e.cwd = cwd
	a, err := buildApp(dir, e, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	b := &rpcBackend{a: a}
	run := func(text string) {
		if err := a.ag.Run(t.Context(), agent.Input{Text: text}, event.SinkFunc(func(event.Event) {})); err != nil {
			t.Fatal(err)
		}
	}
	run("FIRST_QUESTION")
	project := config.AgentsPath(cwd)
	files := b.InstructionFiles()
	if files[0].Path != global || files[len(files)-1].Path != project || files[len(files)-1].Text != "" {
		t.Fatal(files)
	}
	if err := b.SaveInstruction(global, "OLD_RULE\r\n", "NEW_RULE\r\n"); err != nil {
		t.Fatal(err)
	}
	if err := b.SaveInstruction(project, "", "PROJECT_RULE"); err != nil {
		t.Fatal(err)
	}
	run("SECOND_QUESTION")
	req := srv.bodies[len(srv.bodies)-1]
	if !strings.Contains(req, "FIRST_QUESTION") || !strings.Contains(req, "NEW_RULE") || !strings.Contains(req, "PROJECT_RULE") || strings.Contains(req, "OLD_RULE") {
		t.Fatal(req)
	}
	if err := b.SaveInstruction(project, "PROJECT_RULE", ""); err != nil {
		t.Fatal(err)
	}
	for _, d := range b.Settings().Instructions {
		if d.Path == project {
			t.Fatal("空文件仍在提示词里")
		}
	}
	if raw, err := os.ReadFile(global); err != nil || string(raw) != "NEW_RULE\r\n" {
		t.Fatal(string(raw), err)
	}
}

func TestInstructionEditorRejectsUnsafeOverwrite(t *testing.T) {
	dir, cwd := t.TempDir(), t.TempDir()
	b := &rpcBackend{a: &app{dataDir: dir, cwd: cwd}}
	path := writeAgents(t, dir, "外部修改")
	for _, target := range []string{path, config.AgentsPath(t.TempDir()), filepath.Join(cwd, "other.md")} {
		if err := b.SaveInstruction(target, "", "覆盖"); err == nil {
			t.Fatal(target)
		}
	}
	if err := b.SaveInstruction(path, "外部修改", strings.Repeat("字", maxInstructionBytes)); err == nil {
		t.Fatal("未限制新文件大小")
	}
	if raw, err := os.ReadFile(path); err != nil || string(raw) != "外部修改" {
		t.Fatal(string(raw), err)
	}
	large := strings.Repeat("x", maxInstructionBytes+1)
	writeAgents(t, dir, large)
	preview := b.InstructionFiles()[0]
	if preview.ReadOnly == "" || b.SaveInstruction(path, preview.Text, "覆盖") == nil {
		t.Fatal("不应覆盖截断的文件")
	}
	if raw, err := os.ReadFile(path); err != nil || string(raw) != large {
		t.Fatal("文件被改动", err)
	}
}
