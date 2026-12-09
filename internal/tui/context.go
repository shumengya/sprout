package tui

// ContextChoice 是 /context 参数补全里的一项。
type ContextChoice struct {
	Value   string // 填进命令的参数，如 256k、off
	Detail  string
	Current bool // 等于当前的上限
}

// ContextWindows 让 TUI 查看和设置全局上下文上限（/context），由 main 提供实现。
// 参数怎么解析、记到哪里都由 main 决定，TUI 只转交。
type ContextWindows interface {
	// Current 返回当前模型实际使用的窗口（token）。
	Current() int
	// Describe 说明当前上限、当前模型实际用多少和修改方法（/context 不带参数时显示）。
	Describe() string
	// Choices 是参数补全的候选：常用大小，设置过上限时还有 off。
	Choices() []ContextChoice
	// Set 按 256k、1m、1048576 这类写法设置上限，off 取消。从下一次请求生效，可以在生成中调用。
	Set(arg string) (string, error)
}

// contextCmd 处理 /context：不带参数说明当前上限，带参数直接设置。
func (m *Model) contextCmd(arg string) {
	c := m.opts.Contexts
	if c == nil {
		m.add(&entry{kind: kindNotice, text: "当前不能设置上下文上限（没有可用的 agent）。"})
		return
	}
	if arg == "" {
		m.add(&entry{kind: kindNotice, text: c.Describe()})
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
