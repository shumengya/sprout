package tui

import (
	"fmt"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/shumengya/sprout/internal/agent/event"
)

// edit、write 的工具卡片：状态行写增删行数，下面是带行号的改动片段。

// diffPreviewMax 是改动卡片收起时最多显示的 diff 行数。比普通输出的预览多：用户要能看清改了什么。
const diffPreviewMax = 16

var (
	styDiffAdd = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
	styDiffDel = lipgloss.NewStyle().Foreground(lipgloss.Color("1"))
)

// change 返回这次调用对文件的改动；还在运行、失败或取消的调用没有。
func (e *entry) change() *event.FileChange {
	f := e.fin
	if e.running || e.bg || f.Cancelled || f.Err != "" {
		return nil
	}
	return f.Change
}

// changeCounts 是 +N -M，绿色与红色；新建文件没有删除，只写 +N。
func changeCounts(c *event.FileChange) string {
	s := styDiffAdd.Render(fmt.Sprintf("+%d", c.Added))
	if !c.Created || c.Removed > 0 {
		s += " " + styDiffDel.Render(fmt.Sprintf("-%d", c.Removed))
	}
	return s
}

// drawChange 写出改动片段：每行是 行号 符号 内容，新增绿色、删除红色、上下文淡色，片段之间用 ⋯ 隔开。
// 删除行的行号是原文的，其余是新文件的。收起时只显示前 diffPreviewMax 行，点击展开全部。
func (e *entry) drawChange(b *strings.Builder, c *event.FileChange, w int) {
	rows := diffRows(c, w)
	limit := len(rows)
	if !e.open {
		limit = min(limit, diffPreviewMax)
	}
	for _, r := range rows[:limit] {
		b.WriteString("\n    " + r)
	}
	switch {
	case len(rows) > limit:
		b.WriteString("\n    " + styFaint.Render(fmt.Sprintf("… 还有 %d 行，点击展开", len(rows)-limit)))
	case c.Truncated:
		b.WriteString("\n    " + styFaint.Render("… 改动较多，后面的没有记录"))
	}
}

// diffRows 把改动片段排成显示用的行，宽度不超过 w-4（卡片缩进 4 列）。
func diffRows(c *event.FileChange, w int) []string {
	// 行号列宽按最大的行号定，各行对齐。
	top := 0
	for _, h := range c.Hunks {
		top = max(top, h.OldStart+len(h.Lines), h.NewStart+len(h.Lines))
	}
	nw := len(strconv.Itoa(top))
	room := max(w-4-nw-3, 1)

	var rows []string
	for i, h := range c.Hunks {
		if i > 0 {
			rows = append(rows, styFaint.Render(strings.Repeat(" ", nw)+" ⋯"))
		}
		oldNo, newNo := h.OldStart, h.NewStart
		for _, l := range h.Lines {
			if l == "" {
				continue // 会话文件被手改坏了才会这样
			}
			op, text := l[0], ansi.Truncate(sanitize(l[1:]), room, "…")
			var no int
			sty := styFaint
			switch op {
			case '+':
				no, sty = newNo, styDiffAdd
				newNo++
			case '-':
				no, sty = oldNo, styDiffDel
				oldNo++
			default:
				no, op = newNo, ' '
				oldNo, newNo = oldNo+1, newNo+1
			}
			rows = append(rows, styFaint.Render(fmt.Sprintf("%*d", nw, no))+" "+sty.Render(string(op)+" "+text))
		}
	}
	return rows
}
