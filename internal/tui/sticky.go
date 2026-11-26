package tui

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// 往上翻看长回答时，屏幕顶端那段内容属于哪次提问往往已经滚出去了。这里把那条用户消息的首行
// 钉在对话区第一行，点一下跳回它的开头。钉住的那行是叠在对话区上的（同 overlayHint），
// 不占高度：占一行的话对话区随滚动忽高忽低，跟随底部的位置也会差一行。

var styStickyPrompt = lipgloss.NewStyle().Background(lipgloss.Color("236")).Foreground(lipgloss.Color("6"))

// stickyPrompt 返回要钉在顶部的用户消息下标：开头已滚出屏幕上方的最近一条用户消息；
// 屏幕顶端正好是某条用户消息的开头（它自己看得见）或对话区太矮时返回 -1。
func (m *Model) stickyPrompt() int {
	if m.vp.Height() < 3 {
		return -1 // 太矮时钉住一行会挡掉大半内容，底部还叠着历史提示
	}
	top := m.vp.YOffset()
	for i := min(len(m.spans), len(m.entries)) - 1; i >= 0; i-- {
		e := m.entries[i]
		if e.kind != kindUser || e.queued {
			continue // 排队中的消息还没发出，顶端的内容不属于它
		}
		switch start := m.spans[i].start; {
		case start == top:
			return -1
		case start < top:
			return i
		}
	}
	return -1
}

// overlaySticky 把钉住的用户消息叠在对话区第一行，挡住那里的文字（复制时取的仍是原文）。
func (m *Model) overlaySticky(body string) string {
	i := m.stickyPrompt()
	if i < 0 {
		return body
	}
	hint := "点击跳转 ↑ "
	text := "❯ " + strings.TrimSpace(firstLine(sanitize(m.entries[i].text)))
	if m.w-ansi.StringWidth(hint) < 20 {
		hint = "" // 太窄时优先留给消息本身
	}
	text = ansi.Truncate(text, max(m.w-ansi.StringWidth(hint)-1, 1), "…")
	row := styStickyPrompt.Render(text+strings.Repeat(" ", max(m.w-ansi.StringWidth(text)-ansi.StringWidth(hint), 0))) +
		styStickyPrompt.Faint(true).Render(hint)
	_, rest, _ := strings.Cut(body, "\n")
	return row + "\n" + rest
}

// jumpToSticky 处理在对话区第一行的点击：有钉住的用户消息时滚到它的开头，返回是否已处理。
func (m *Model) jumpToSticky() bool {
	i := m.stickyPrompt()
	if i < 0 {
		return false
	}
	m.stopScroll()
	m.vp.SetYOffset(m.spans[i].start)
	m.syncFollow()
	return true
}
