package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// 面板共用的小部件。各面板（/model、/resume、/tree、/mcp、/skills、MCP 输入表单、命令候选）
// 只管自己的数据和按键含义，光标滚动、单行输入、底部结果行、选中行这些机械部分都在这里。

// ---- 列表导航 ----

// listNav 是带光标的列表导航：光标位置和滚动偏移。条目本身由面板管理，调用时把条目数传进来。
type listNav struct {
	cursor int
	offset int // 第一条可见条目的下标，只有 window 会改它
}

// navKeys 决定哪些按键算上下移动。方向键、PgUp / PgDn、Home / End 总是算；
// 有搜索框或别的用途的面板不能占用字母键和 Ctrl+P / Ctrl+N。
type navKeys struct {
	ctrl bool // Ctrl+P / Ctrl+N 上下移动
	vim  bool // k / j 上下移动
}

// clamp 让光标落在 [0, n) 内；n 为 0 时停在 0。
func (l *listNav) clamp(n int) { l.cursor = min(max(l.cursor, 0), max(n-1, 0)) }

// move 移动 d 行，不越界。
func (l *listNav) move(d, n int) {
	l.cursor += d
	l.clamp(n)
}

// key 处理移动按键，返回是否已处理。page 是 PgUp / PgDn 一次移动的行数。
func (l *listNav) key(key string, n, page int, ks navKeys) bool {
	switch {
	case key == "up", ks.ctrl && key == "ctrl+p", ks.vim && key == "k":
		l.move(-1, n)
	case key == "down", ks.ctrl && key == "ctrl+n", ks.vim && key == "j":
		l.move(1, n)
	case key == "pgup":
		l.move(-page, n)
	case key == "pgdown":
		l.move(page, n)
	case key == "home":
		l.cursor = 0
	case key == "end":
		l.cursor = max(n-1, 0)
	default:
		return false
	}
	return true
}

// window 返回 n 条里要显示的范围 [from, to)，最多 height 条。光标移出可见区域时才滚动，
// 翻看时列表不会每按一下就跳。
func (l *listNav) window(n, height int) (from, to int) {
	l.clamp(n)
	if l.cursor < l.offset {
		l.offset = l.cursor
	}
	if l.cursor >= l.offset+height {
		l.offset = l.cursor - height + 1
	}
	l.offset = max(min(l.offset, n-height), 0)
	return l.offset, min(l.offset+height, n)
}

// centerWindow 返回让 cursor 尽量居中的显示范围 [from, to)，最多 height 条。
// 命令候选和模型选择器这种列表短、翻得快的用它：上下文在光标两侧都看得见。
func centerWindow(cursor, n, height int) (from, to int) {
	from = max(cursor-height/2, 0)
	to = min(from+height, n)
	return max(min(from, to-height), 0), to
}

// panelRows 是面板列表的可见行数：屏幕越高显示越多，至少 3 行、最多 limit 行；reserve 是屏幕上其余部分大约占的行数。
func (m *Model) panelRows(reserve, limit int) int { return min(max(m.h-reserve, 3), limit) }

// ---- 单行输入 ----

// lineEdit 是单行文字输入：搜索框、重命名、路径输入、表单字段。没有光标移动，只在末尾增删。
type lineEdit struct{ text string }

// key 处理编辑按键：Backspace 删一个字，Ctrl+U 清空，其余可见文字追加到末尾。
// 返回是否已处理（内容不一定变了）；换行、Tab 之类的控制字符不收。
func (e *lineEdit) key(k tea.KeyPressMsg) bool {
	switch k.String() {
	case "backspace":
		if r := []rune(e.text); len(r) > 0 {
			e.text = string(r[:len(r)-1])
		}
	case "ctrl+u":
		e.text = ""
	default:
		if k.Text == "" || strings.ContainsAny(k.Text, "\n\r\t") {
			return false
		}
		e.text += k.Text
	}
	return true
}

// paste 追加粘贴的文字，连续空白（含换行）压成一个空格：单行输入里放不下多行。
func (e *lineEdit) paste(s string) { e.text += strings.Join(strings.Fields(s), " ") }

// caret 是输入行末尾的光标块。
var caret = styReverse.Render(" ")

// ---- 面板底部与选中行 ----

// panelNote 是面板底部显示的最近一次操作结果：成功绿色，失败黄色。
type panelNote struct {
	text string
	ok   bool
}

func (n *panelNote) set(text string, ok bool) { n.text, n.ok = text, ok }

// fromErr 按操作结果设置：err 为 nil 时显示 okText。
func (n *panelNote) fromErr(okText string, err error) {
	if err != nil {
		n.set(err.Error(), false)
		return
	}
	n.set(okText, true)
}

func (n panelNote) render() string {
	switch {
	case n.text == "":
		return ""
	case n.ok:
		return styOK.Render(n.text)
	}
	return styWarn.Render(n.text)
}

// panelFooter 拼面板底部一行：位置 (i/n)、进行中的操作或最近一次结果。都没有时返回空串。
func panelFooter(cursor, n int, busy string, note panelNote) string {
	var parts []string
	if n > 0 {
		parts = append(parts, styFaint.Render(fmt.Sprintf("(%d/%d)", min(cursor, n-1)+1, n)))
	}
	switch {
	case busy != "":
		parts = append(parts, styWarn.Render(busy))
	case note.text != "":
		parts = append(parts, note.render())
	}
	return strings.Join(parts, "  ")
}

// selectedRow 渲染选中行：纯文本整行上底色。分段样式自带的重置码会截断外层底色，
// 所以选中行不带内部样式。
func selectedRow(plain string, w int) string {
	return styBrowseSel.Render(padTo(ansi.Truncate(plain, w, "…"), w))
}

// panelView 把面板的各行截到宽度 w 再拼起来；空行（比如没有底部结果）跳过。
func panelView(lines []string, w int) string {
	out := lines[:0:0]
	for _, l := range lines {
		if l != "" {
			out = append(out, ansi.Truncate(l, w, "…"))
		}
	}
	return strings.Join(out, "\n")
}
