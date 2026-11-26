package tui

import (
	"fmt"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// ToolEntry 是 tools.jsonc 里的一个工具（内置或外部），供 /tools 面板展示与开关。
type ToolEntry struct {
	Name    string
	Builtin bool
	Enabled bool   // tools.jsonc 里的开关
	Active  bool   // 实际注册给了模型；开着却没注册说明本机不可用，原因在 Detail
	Detail  string // 可用时是检测结果或用途，不可用时是原因
}

// ToolPanel 让 TUI 读取并修改 tools.jsonc 的工具开关，由 main 提供实现。
//
// 和 /skills 一样，改完要重建工具注册表与 agent：操作完成后 TUI 在空闲时触发 ApplyMCP，
// 面板列表在那之后重新取。MCP 工具不在这里，归 /mcp 面板管。
type ToolPanel interface {
	// Tools 返回全部内置工具与 tools.jsonc 里的外部工具（含未启用的）。
	Tools() []ToolEntry
	// SetTool 启用或停用一个工具，写回 tools.jsonc，返回给用户看的提示。
	SetTool(name string, enable bool) (string, error)
}

// toolPicker 是 /tools 的工具面板：替换输入框，↑↓ 选择，空格开关。
type toolPicker struct {
	tools []ToolEntry
	nav   listNav
	busy  string // 非空表示正在写配置，期间不再接受新操作
	note  panelNote
}

// toolsCmd 处理 /tools：先把模型、目录、MCP 与技能的概况写进对话区，再打开工具面板。
// 没有面板（缺 Key 等没有 agent 的情况）时照旧只输出完整报告。
func (m *Model) toolsCmd() {
	t := m.opts.Tools
	switch {
	case t == nil:
		m.add(&entry{kind: kindNotice, text: m.toolsReport(true)})
	case m.busy():
		m.status = "正在生成、恢复或压缩中，暂时不能管理工具"
	default:
		m.add(&entry{kind: kindNotice, text: m.toolsReport(false)})
		m.toolPick = &toolPicker{tools: t.Tools()}
		m.status = ""
	}
}

// toolDoneMsg 是面板操作的完成消息。
type toolDoneMsg struct {
	notice string
	err    error
}

// toolKey 在面板打开时处理按键，返回 true 表示已消费。
func (m *Model) toolKey(k tea.KeyPressMsg) (bool, tea.Cmd) {
	p := m.toolPick
	if p == nil {
		return false, nil
	}
	key := k.String()
	if p.busy != "" {
		if key == "esc" || key == "ctrl+c" {
			m.status = "工具开关还在写入，等它结束再关闭面板"
		}
		return true, nil
	}
	if p.nav.key(key, len(p.tools), m.toolRows(), navKeys{ctrl: true, vim: true}) {
		return true, nil
	}
	switch key {
	case "esc", "ctrl+c":
		m.toolPick = nil
		m.status = "已关闭工具面板"
	case "space", "enter": // bubbletea v2 里空格的 String() 是 "space"
		if len(p.tools) == 0 {
			return true, nil
		}
		t := p.tools[min(p.nav.cursor, len(p.tools)-1)]
		enable := !t.Enabled
		label := "启用"
		if !enable {
			label = "停用"
		}
		s := m.opts.Tools
		p.busy = fmt.Sprintf("正在%s工具 %s…", label, t.Name)
		m.status = p.busy
		return true, func() tea.Msg {
			notice, err := s.SetTool(t.Name, enable)
			return toolDoneMsg{notice: notice, err: err}
		}
	}
	return true, nil
}

// onToolDone 处理面板操作结果。成功时让 Update 的收尾去跑 applyMCP 重建注册表与 agent，
// 面板的“是否可用”在那之后由 syncTools 刷新。
func (m *Model) onToolDone(msg toolDoneMsg) {
	if msg.err == nil {
		m.mcpDone = m.opts.ApplyMCP != nil // 与 MCP、技能共用“空闲时重建 agent”的标记
	}
	p := m.toolPick
	if p == nil {
		return
	}
	p.busy = ""
	p.tools = m.opts.Tools.Tools()
	p.nav.clamp(len(p.tools))
	p.note.fromErr(msg.notice, msg.err)
}

// syncTools 在 agent 重建后刷新打开着的面板。
func (m *Model) syncTools() {
	if m.toolPick == nil || m.opts.Tools == nil {
		return
	}
	m.toolPick.tools = m.opts.Tools.Tools()
	m.toolPick.nav.clamp(len(m.toolPick.tools))
}

// toolRows 是面板列表最多显示的行数：屏幕越高显示越多，3 到 14 行。
func (m *Model) toolRows() int { return m.panelRows(14, 14) }

// toolView 渲染工具面板，替换输入框的位置。
func (m *Model) toolView(w int) string {
	p := m.toolPick
	active := 0
	for _, t := range p.tools {
		if t.Active {
			active++
		}
	}
	lines := []string{
		spread(styBrowseTitle.Render("工具"), styFaint.Render(fmt.Sprintf("可用 %d/%d", active, len(p.tools))), w),
		styFaint.Render("↑↓ 选择 · 空格 / Enter 开关（写回 tools.jsonc）· Esc 关闭 · MCP 工具在 /mcp 里开关"),
	}
	if len(p.tools) == 0 {
		lines = append(lines, styFaint.Render("  当前模型不使用工具，或 tools.jsonc 里没有工具。"))
	}
	from, to := p.nav.window(len(p.tools), m.toolRows())
	for i := from; i < to; i++ {
		lines = append(lines, p.row(p.tools[i], i == p.nav.cursor, w))
	}
	lines = append(lines, panelFooter(p.nav.cursor, len(p.tools), p.busy, p.note))
	return panelView(lines, w)
}

// row 渲染一行：开关标记、名字、内置 / 外部、说明。开着却不可用的标成警告，说明里是原因。
func (p *toolPicker) row(t ToolEntry, sel bool, w int) string {
	mark, markSty := "○", styFaint
	switch {
	case t.Active:
		mark, markSty = "●", styOK
	case t.Enabled:
		mark, markSty = "✗", styWarn
	}
	nameW := 0
	for _, it := range p.tools {
		nameW = max(nameW, ansi.StringWidth(it.Name))
	}
	kind := "外部"
	if t.Builtin {
		kind = "内置"
	}
	tail := "  " + kind
	if t.Detail != "" {
		tail += "  " + firstLine(t.Detail)
	}
	if sel {
		return selectedRow("❯ "+mark+" "+padTo(t.Name, nameW)+tail, w)
	}
	return ansi.Truncate("  "+markSty.Render(mark)+" "+padTo(t.Name, nameW)+styFaint.Render(tail), w, "…")
}
