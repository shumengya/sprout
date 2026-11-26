package tui

import (
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// fakeTools 记录面板发来的开关操作；SetTool 成功时就地改列表，模拟重新读取配置。
type fakeTools struct {
	tools []ToolEntry
	calls []string
	err   error
}

func (f *fakeTools) Tools() []ToolEntry { return append([]ToolEntry(nil), f.tools...) }

func (f *fakeTools) SetTool(name string, enable bool) (string, error) {
	f.calls = append(f.calls, name+":"+boolTag(enable))
	if f.err != nil {
		return "", f.err
	}
	for i := range f.tools {
		if f.tools[i].Name == name {
			f.tools[i].Enabled = enable
		}
	}
	return "已改 " + name, nil
}

func toolList() []ToolEntry {
	return []ToolEntry{
		{Name: "bash", Builtin: true, Enabled: true, Detail: "bash 已在 tools.jsonc 启用，但本机不可用：未找到 Git Bash"},
		{Name: "read", Builtin: true, Enabled: true, Active: true, Detail: "按行读取文本文件"},
		{Name: "edit", Builtin: true, Detail: "已停用"},
		{Name: "rg", Enabled: true, Active: true, Detail: "direct  rg"},
	}
}

func openTools(t *testing.T, f *fakeTools, opts Options) *Model {
	t.Helper()
	opts.Runner, opts.Tools = scriptRunner(), f
	opts.Info.Model, opts.Info.DataDir = "m1", `D:\data\.sprout`
	m := newSized(t, opts, 140, 40)
	submit(m, "/tools")
	if m.toolPick == nil {
		t.Fatal("/tools 应打开工具面板")
	}
	return m
}

func TestToolsPanelListsToolsAndReport(t *testing.T) {
	m := openTools(t, &fakeTools{tools: toolList()}, Options{})
	s := plain(m)
	// 概况仍然写进对话区，数据目录只能在这里看到；工具一节交给面板，不再重复列。
	mustContain(t, s, "模型: m1", `数据目录: D:\data\.sprout`, "MCP 服务端:", "技能:",
		"工具", "可用 2/4", "bash", "未找到 Git Bash", "read", "内置", "edit", "已停用", "rg", "外部", "空格 / Enter 开关")
	if strings.Contains(s, "可用终端工具:") {
		t.Errorf("面板打开时概况里不应再列工具:\n%s", s)
	}
}

func TestToolsPanelTogglesAndRebuilds(t *testing.T) {
	f := &fakeTools{tools: toolList()}
	applied := 0
	m := openTools(t, f, Options{ApplyMCP: func() (Info, []string) {
		applied++
		// 重建后 edit 注册上了：面板应按刷新后的列表显示。
		for i := range f.tools {
			if f.tools[i].Name == "edit" && f.tools[i].Enabled {
				f.tools[i].Active, f.tools[i].Detail = true, "按原文片段修改文件"
			}
		}
		return Info{}, nil
	}})
	m.Update(press(tea.KeyDown, 0))
	m.Update(press(tea.KeyDown, 0))
	_, cmd := m.Update(typed(" "))
	if m.toolPick.busy == "" {
		t.Error("写配置期间面板应标记为忙")
	}
	runCmd(m, cmd)
	if len(f.calls) != 1 || f.calls[0] != "edit:on" {
		t.Fatalf("应请求启用 edit，得到 %v", f.calls)
	}
	if applied != 1 {
		t.Errorf("开关成功后应在空闲时重建 agent 一次，实际 %d 次", applied)
	}
	if m.toolPick.note.text != "已改 edit" {
		t.Errorf("note = %q", m.toolPick.note.text)
	}
	mustContain(t, plain(m), "可用 3/4", "按原文片段修改文件")

	m.Update(press(tea.KeyEsc, 0))
	if m.toolPick != nil {
		t.Error("Esc 应关闭面板")
	}
}

func TestToolsPanelShowsErrorWithoutRebuild(t *testing.T) {
	f := &fakeTools{tools: toolList(), err: errors.New("写回 tools.jsonc 失败")}
	applied := 0
	m := openTools(t, f, Options{ApplyMCP: func() (Info, []string) { applied++; return Info{}, nil }})
	_, cmd := m.Update(keyEnter)
	runCmd(m, cmd)
	if applied != 0 {
		t.Error("失败时不应重建 agent")
	}
	mustContain(t, plain(m), "写回 tools.jsonc 失败")
}

func TestToolsWithoutPanelPrintsFullReport(t *testing.T) {
	m := newSized(t, Options{Runner: scriptRunner(), Info: testInfo}, 120, 40)
	submit(m, "/tools")
	if m.toolPick != nil {
		t.Fatal("没有 ToolPanel 时不应打开面板")
	}
	mustContain(t, plain(m), "可用终端工具:")
}
