package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/shumengya/sprout/internal/workflow"
)

// ContextChoice 是 /context 参数补全里的一项。
type ContextChoice struct {
	Value   string // 填进命令的参数，如 256k、off
	Detail  string
	Current bool // 等于当前的上限
}

type ContextPart = workflow.ContextPart
type ContextReport = workflow.ContextReport

// ContextWindows 让 TUI 查看上下文占用、设置全局上下文上限（/context），由 main 提供实现。
// 参数怎么解析、记到哪里都由 main 决定，TUI 只转交。
type ContextWindows interface {
	// Current 返回当前模型实际使用的窗口（token）。
	Current() int
	// Usage 统计当前会话的上下文占用。会等进行中的一轮结束，只在空闲时调用。
	Usage() ContextReport
	// Choices 是参数补全的候选：常用大小，设置过上限时还有 off。
	Choices() []ContextChoice
	// Set 按 256k、1m、1048576 这类写法设置上限，off 取消。从下一次请求生效，可以在生成中调用。
	Set(arg string) (string, error)
}

// contextCmd 处理 /context：不带参数打开上下文占用面板（替换输入框，不进对话区），带参数设置全局上限。
func (m *Model) contextCmd(arg string) {
	c := m.opts.Contexts
	if c == nil {
		m.add(&entry{kind: kindNotice, text: "当前不能查看或设置上下文（没有可用的 agent）。"})
		return
	}
	if arg == "" {
		if m.busy() { // 统计要读历史，得等这一轮结束；在界面线程里等会卡住整个界面
			m.status = "正在生成、压缩或切换，等这一轮结束后再查看上下文占用"
			return
		}
		r := c.Usage()
		m.ctxPanel, m.status = &r, ""
		return
	}
	if m.switching || m.resuming { // agent 正在被替换，改到旧的上面会丢
		m.status = "正在切换模型、恢复会话或重新读取 models.jsonc，请稍候再设置上下文上限"
		return
	}
	notice, err := c.Set(arg)
	if err != nil {
		m.add(&entry{kind: kindError, text: "设置上下文上限失败：" + err.Error()})
		return
	}
	m.opts.Info.ContextWindow = c.Current()
	m.add(&entry{kind: kindNotice, text: notice})
}

// contextKey 在占用面板打开时处理按键：任意键关闭，返回 true 表示已消费。
func (m *Model) contextKey(tea.KeyPressMsg) bool {
	if m.ctxPanel == nil {
		return false
	}
	m.ctxPanel = nil
	return true
}

// contextPanelView 是占用面板：标题行（右侧是关闭提示）加 drawContext 的分布图，每行不超过 w 列。
func (m *Model) contextPanelView(w int) string {
	r := m.ctxPanel
	head := spread(styBrowseTitle.Render("上下文占用")+styFaint.Render(fmt.Sprintf(" · %s · %d 条消息", r.Model, r.Messages)),
		styFaint.Render("按任意键关闭"), w)
	lines := append([]string{head}, strings.Split(drawContext(r, w), "\n")...)
	for i, l := range lines {
		lines[i] = ansi.Truncate(l, w, "…")
	}
	return strings.Join(lines, "\n")
}
