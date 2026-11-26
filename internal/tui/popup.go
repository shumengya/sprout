package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// popup 是居中的确认弹窗：盖在对话区上，有标题、正文和一排按钮。打开时独占键盘与鼠标，
// 下面的面板保持原样，选完按钮弹窗关闭、面板接着用。
//
//	╭─ 删除会话 ───────────────────────╮
//	│                                  │
//	│  删除「帮我搜索去年的旗舰手机」？│
//	│  会删掉会话记录和图片。          │
//	│                                  │
//	│        [ 删除 ]  [ 取消 ]        │
//	╰──────────────────────────────────╯
type popup struct {
	title   string
	body    string   // 正文，可以多行，按弹窗宽度折行
	buttons []string // 从左到右
	sel     int      // 当前选中的按钮
	cancel  int      // Esc、Ctrl+C 选中的按钮
	// keys 是按钮的快捷键，比如 y 对应“删除”、n 对应“取消”。
	keys map[string]int
	// choose 在选定按钮后调用（弹窗已经关闭），返回要执行的命令。
	choose func(i int) tea.Cmd

	// 以下是上一次渲染时按钮的屏幕位置，供鼠标点击判断。
	btnRow  int
	btnCols [][2]int // 每个按钮占的列 [from, to)
}

// confirmPopup 构造“确认 / 取消”两个按钮的弹窗：默认选中取消，y 确认、n 取消。
// 删除这类不能撤销的操作默认停在取消上，误按 Enter 不会直接执行。
func confirmPopup(title, body, ok string, onOK func() tea.Cmd, onCancel func()) *popup {
	return &popup{
		title: title, body: body, buttons: []string{ok, "取消"}, sel: 1, cancel: 1,
		keys: map[string]int{"y": 0, "Y": 0, "n": 1, "N": 1},
		choose: func(i int) tea.Cmd {
			if i == 0 {
				return onOK()
			}
			if onCancel != nil {
				onCancel()
			}
			return nil
		},
	}
}

func (m *Model) openPopup(p *popup) { m.popup = p }

// pick 关闭弹窗并执行按钮 i 的动作。
func (m *Model) pick(i int) tea.Cmd {
	p := m.popup
	m.popup = nil
	if p.choose == nil {
		return nil
	}
	return p.choose(i)
}

// popupKey 在弹窗打开时处理按键，返回 true 表示已消费：弹窗打开时其他按键一律不往下传。
func (m *Model) popupKey(k tea.KeyPressMsg) (bool, tea.Cmd) {
	p := m.popup
	if p == nil {
		return false, nil
	}
	n := len(p.buttons)
	switch k.String() {
	case "left", "shift+tab", "h":
		p.sel = (p.sel - 1 + n) % n
	case "right", "tab", "l":
		p.sel = (p.sel + 1) % n
	case "enter", "space":
		return true, m.pick(p.sel)
	case "esc", "ctrl+c":
		return true, m.pick(p.cancel)
	default:
		if i, ok := p.keys[k.Text]; ok {
			return true, m.pick(i)
		}
	}
	return true, nil
}

// popupClick 处理弹窗打开时的鼠标点击：点中按钮就选它，点别处什么都不做（不会误触下面的内容）。
func (m *Model) popupClick(x, y int) tea.Cmd {
	p := m.popup
	if y != p.btnRow {
		return nil
	}
	for i, c := range p.btnCols {
		if x >= c[0] && x < c[1] {
			return m.pick(i)
		}
	}
	return nil
}

var (
	styPopupBorder = lipgloss.NewStyle().Foreground(lipgloss.Color("12"))
	styPopupTitle  = lipgloss.NewStyle().Bold(true)
)

// overlayPopup 把弹窗画在对话区中间，盖住下面的文字；对话区太小放不下时尽量放，超出的部分截掉。
func (m *Model) overlayPopup(body string) string {
	p := m.popup
	if p == nil || m.w < 8 {
		return body
	}
	rows := strings.Split(body, "\n")

	// 宽度：标题、正文、按钮里最宽的那个加边框和留白，至少 30 列，最多比屏幕窄 4 列。
	btns := make([]string, len(p.buttons))
	btnW := 0
	for i, b := range p.buttons {
		btns[i] = "[ " + b + " ]"
		btnW += ansi.StringWidth(btns[i]) + 2
	}
	inner := max(ansi.StringWidth(p.title)+4, btnW, 26)
	for _, l := range strings.Split(p.body, "\n") {
		inner = max(inner, ansi.StringWidth(l)+4)
	}
	inner = min(inner, m.w-6)
	textW := inner - 4 // 正文左右各留两格

	var text []string
	for _, l := range strings.Split(p.body, "\n") {
		text = append(text, strings.Split(wrap(l, textW), "\n")...)
	}

	side := styPopupBorder.Render("│")
	line := func(s string) string { return side + padTo(ansi.Truncate(s, inner, "…"), inner) + side }
	// 顶边：╭─ 标题 ────╮
	name := ansi.Truncate(p.title, inner-4, "…")
	box := []string{styPopupBorder.Render("╭─ ") + styPopupTitle.Render(name) +
		styPopupBorder.Render(" "+strings.Repeat("─", max(inner-3-ansi.StringWidth(name), 0))+"╮")}
	box = append(box, line(""))
	for _, t := range text {
		box = append(box, line("  "+t))
	}
	box = append(box, line(""))

	// 按钮行居中；记下每个按钮的列，鼠标点击时用。
	lead := max((inner-btnW+2)/2, 0)
	var b strings.Builder
	b.WriteString(strings.Repeat(" ", lead))
	cols := make([][2]int, len(btns))
	at := lead
	for i, s := range btns {
		cols[i] = [2]int{at, at + ansi.StringWidth(s)}
		if i == p.sel {
			b.WriteString(styEffortSel.Render(s))
		} else {
			b.WriteString(styFaint.Render(s))
		}
		b.WriteString("  ")
		at += ansi.StringWidth(s) + 2
	}
	btnLine := len(box)
	box = append(box, line(b.String()), styPopupBorder.Render("╰"+strings.Repeat("─", inner)+"╯"))

	bw := inner + 2
	x := max((m.w-bw)/2, 0)
	top := max((len(rows)-len(box))/2, 0)
	for i, l := range box {
		y := top + i
		if y >= len(rows) {
			break
		}
		rows[y] = overlayAt(rows[y], l, x, bw)
	}
	p.btnRow = top + btnLine
	p.btnCols = make([][2]int, len(cols))
	for i, c := range cols {
		p.btnCols[i] = [2]int{x + 1 + c[0], x + 1 + c[1]} // +1 是左边框
	}
	return strings.Join(rows, "\n")
}

// overlayAt 把 s（显示宽度 w）盖在 row 的第 x 列起。row 不够长时先补空格；
// 盖住的边界上如果是半个宽字符，用空格补齐，不让后面的内容错位。
func overlayAt(row, s string, x, w int) string {
	left := ansi.Truncate(row, x, "")
	left += strings.Repeat(" ", max(x-ansi.StringWidth(left), 0))
	right := ""
	if want := ansi.StringWidth(row) - x - w; want > 0 {
		// 切点正好落在宽字符中间时 TruncateLeft 会把整个字留下，多出一列；
		// 那就再多切一列，缺的用空格补，后面的内容不错位、整行也不变宽。
		for cut := x + w; ; cut++ {
			right = ansi.TruncateLeft(row, cut, "")
			if ansi.StringWidth(right) <= want {
				break
			}
		}
		right = strings.Repeat(" ", want-ansi.StringWidth(right)) + right
	}
	return left + "\x1b[m" + s + "\x1b[m" + right
}
