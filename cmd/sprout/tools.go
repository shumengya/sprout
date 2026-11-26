package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/shumengya/sprout/internal/agent/config"
	"github.com/shumengya/sprout/internal/tui"
)

// toolsFile 取当前的 tools.jsonc 配置。/tools 面板在 tea.Cmd 的 goroutine 里换它，所以要在锁里读。
func (a *app) toolsFile() *config.ToolsFile {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.tools
}

// toolStore 把 app 适配成 tui.ToolPanel。
//
// 开关写回 tools.jsonc 后只换掉 a.tools 并置 toolsDirty；工具注册表与 agent 由 TUI 空闲时调 applyMCP 重建，
// 和 /skills 一样。Tools 只在 TUI 主线程调用，a.info 也只在那里改，读它不用加锁。
type toolStore struct{ a *app }

var _ tui.ToolPanel = toolStore{}

func (s toolStore) Tools() []tui.ToolEntry {
	a := s.a
	a.mu.Lock()
	f, sel := a.tools, a.sel
	a.mu.Unlock()
	active := map[string]string{}
	for _, t := range a.info.Tools {
		active[t.Name] = t.Detail
	}
	var external []string
	for name := range f.Tools {
		if !config.IsBuiltin(name) {
			external = append(external, name)
		}
	}
	slices.Sort(external)

	var out []tui.ToolEntry
	for _, name := range slices.Concat(config.KnownTools, external) {
		e, _ := f.Entry(name)
		t := tui.ToolEntry{Name: name, Builtin: config.IsBuiltin(name), Enabled: e.Enable}
		detail, ok := active[name]
		switch {
		case ok:
			// 注册时的说明带着“内置 / 外部”前缀，面板单独有一列，去掉免得重复。
			t.Active = true
			t.Detail = strings.TrimPrefix(strings.TrimPrefix(detail, "内置  "), "外部  ")
		case !e.Enable:
			t.Detail = "已停用"
		case !sel.Model.SupportsTools():
			t.Detail = fmt.Sprintf("模型 %s 配置了 tools=false，不提供任何工具", sel.Ref())
		default:
			t.Detail = unavailableReason(a.info.Unavailable, name)
		}
		out = append(out, t)
	}
	return out
}

// unavailableReason 从 /tools 的不可用列表里找出这个工具的那一行（都以“工具名 ”开头）。
func unavailableReason(lines []string, name string) string {
	for _, u := range lines {
		if strings.HasPrefix(u, name+" ") {
			return strings.TrimPrefix(u, name+" ")
		}
	}
	return "已启用，等待生效"
}

// SetTool 启用或停用一个工具：写回 tools.jsonc（保留注释），再重新读取整份配置。
func (s toolStore) SetTool(name string, enable bool) (string, error) {
	a := s.a
	path := config.ToolsPath(a.dataDir)
	if err := config.SetToolEnabled(path, name, enable); err != nil {
		return "", err
	}
	f, err := config.LoadTools(path)
	if err != nil {
		return "", err
	}
	a.mu.Lock()
	a.tools, a.toolsDirty = f, true
	a.mu.Unlock()
	action := "启用"
	if !enable {
		action = "停用"
	}
	return fmt.Sprintf("已%s工具 %s，下一轮对话生效", action, name), nil
}
