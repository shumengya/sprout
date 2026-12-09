package tui

import (
	"fmt"
	"math"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// /context 的上下文占用分布：左边 10×10 的格子，每格是窗口的 1%；右边是各类内容的 token 与占比；
// 下面说明压缩线、窗口来历和最大的几个工具定义。窄终端里格子和图例上下排。

const ctxGridSide = 10

// contextPartColors 与 ContextReport.Parts 的顺序一一对应：系统提示词、AGENTS.md、技能目录、工具定义、
// 对话摘要、用户消息、助手回复、思维链、工具调用、工具结果、图片。只用 ANSI 基础色，跟随终端主题。
var contextPartColors = []string{"8", "7", "13", "5", "3", "4", "6", "12", "11", "2", "14"}

var (
	styCtxTitle   = lipgloss.NewStyle().Bold(true)
	styCtxReserve = lipgloss.NewStyle().Foreground(lipgloss.Color("3")).Faint(true)
)

type ctxItem struct {
	name   string
	tokens int
	mark   string // 已带颜色的方块
}

func drawContext(r *ContextReport, w int) string {
	var items []ctxItem
	for i, p := range r.Parts {
		if p.Tokens <= 0 {
			continue
		}
		color := "7"
		if i < len(contextPartColors) {
			color = contextPartColors[i]
		}
		items = append(items, ctxItem{p.Name, p.Tokens, lipgloss.NewStyle().Foreground(lipgloss.Color(color)).Render("■")})
	}
	budget := r.Budget
	if budget <= 0 {
		budget = r.Window
	}
	var tail []ctxItem // 剩余与压缩预留，只在知道窗口时有
	if r.Window > 0 {
		tail = append(tail, ctxItem{"剩余可用", max(budget-r.Current, 0), styFaint.Render("□")})
		if reserve := r.Window - budget; reserve > 0 {
			tail = append(tail, ctxItem{"压缩预留", reserve, styCtxReserve.Render("□")})
		}
	}

	legend := contextLegend(r, items, tail)
	grid := contextGrid(r, items, budget)

	var b strings.Builder
	title := styCtxTitle.Render("上下文占用") + styFaint.Render(fmt.Sprintf(" · %s · %d 条消息", r.Model, r.Messages))
	b.WriteString(title)

	gridW := 2 + ctxGridSide*2 - 1
	legendW := 0
	for _, l := range legend {
		legendW = max(legendW, ansi.StringWidth(l))
	}
	switch {
	case len(grid) == 0:
		for _, l := range legend {
			b.WriteString("\n  " + l)
		}
	case w >= gridW+4+legendW:
		for i := range max(len(grid), len(legend)) {
			line := strings.Repeat(" ", gridW)
			if i < len(grid) {
				line = grid[i]
			}
			if i < len(legend) {
				line += "    " + legend[i]
			}
			b.WriteString("\n" + strings.TrimRight(line, " "))
		}
	default:
		for _, l := range grid {
			b.WriteString("\n" + l)
		}
		b.WriteString("\n")
		for _, l := range legend {
			b.WriteString("\n  " + l)
		}
	}
	for _, note := range contextNotes(r, budget) {
		b.WriteString("\n" + styFaint.Render(hang("  ", 2, wrap(note, max(w-2, 1)))))
	}
	return b.String()
}

// contextLegend 是图例：总占用一行，然后每类一行“方块 名称 token 占比”，名称按显示宽度对齐。
func contextLegend(r *ContextReport, items, tail []ctxItem) []string {
	pct := func(n int) string {
		if r.Window <= 0 {
			return ""
		}
		return fmt.Sprintf("%5.1f%%", float64(n)*100/float64(r.Window))
	}
	head := "当前占用  " + fmtTokens(r.Current)
	if r.Window > 0 {
		head += fmt.Sprintf(" / %s（%.1f%%）", fmtTokens(r.Window), float64(r.Current)*100/float64(r.Window))
	}
	lines := []string{styCtxTitle.Render(head)}
	if r.Current != r.Estimated {
		lines = append(lines, styFaint.Render(fmt.Sprintf("以服务端上次报告的用量为准；下面各项是估算，合计 %s", fmtTokens(r.Estimated))))
	}
	lines = append(lines, "")

	all := append(append([]ctxItem(nil), items...), tail...)
	nameW := 0
	for _, it := range all {
		nameW = max(nameW, ansi.StringWidth(it.name))
	}
	for _, it := range all {
		name := it.name + strings.Repeat(" ", nameW-ansi.StringWidth(it.name))
		lines = append(lines, fmt.Sprintf("%s %s  %6s  %s", it.mark, name, fmtTokens(it.tokens), styFaint.Render(pct(it.tokens))))
	}
	return lines
}

// contextGrid 把各类内容按顺序铺进 10×10 的格子，每格是窗口的 1%。按累计值取整，格数加起来不会对不上；
// 有内容但不到半格的类别也占一格，免得在图上消失。之后是剩余（淡色）和压缩线以上的预留（黄色）。
func contextGrid(r *ContextReport, items []ctxItem, budget int) []string {
	if r.Window <= 0 {
		return nil
	}
	const total = ctxGridSide * ctxGridSide
	toCell := func(n int) int { return min(int(math.Round(float64(n)*total/float64(r.Window))), total) }
	cells := make([]string, total)
	idx, cum := 0, 0
	for _, it := range items {
		cum += it.tokens
		end := toCell(cum)
		if idx < total {
			end = max(end, idx+1)
		}
		for ; idx < end; idx++ {
			cells[idx] = it.mark
		}
	}
	free := toCell(budget)
	for ; idx < total; idx++ {
		if idx < free {
			cells[idx] = styFaint.Render("□")
		} else {
			cells[idx] = styCtxReserve.Render("□")
		}
	}
	rows := make([]string, ctxGridSide)
	for i := range rows {
		rows[i] = "  " + strings.Join(cells[i*ctxGridSide:(i+1)*ctxGridSide], " ")
	}
	return rows
}

// contextNotes 是图下面的说明：压缩线、窗口从哪来、最大的几个工具定义。
func contextNotes(r *ContextReport, budget int) []string {
	var notes []string
	switch {
	case r.Window <= 0:
		notes = append(notes, "模型的上下文窗口未知，不会主动压缩；服务端报告超长时才压缩一次再重试。")
	default:
		notes = append(notes, fmt.Sprintf("自动压缩线 %s（窗口的 %.0f%%）：超过后先裁剪旧工具输出，不够再总结更早的对话；压缩预留留给模型输出和估算误差。",
			fmtTokens(budget), float64(budget)*100/float64(r.Window)))
		switch {
		case r.Limit > 0 && r.Limit < r.ModelWindow:
			notes = append(notes, fmt.Sprintf("窗口 %s 来自全局上限（模型原值 %s）；/context off 取消上限。", fmtTokens(r.Window), fmtTokens(r.ModelWindow)))
		case r.Limit > 0:
			notes = append(notes, fmt.Sprintf("窗口 %s 是模型自己的，全局上限 %s 比它大，不起作用。", fmtTokens(r.Window), fmtTokens(r.Limit)))
		default:
			notes = append(notes, fmt.Sprintf("窗口 %s 是模型自己的；/context 256k、/context 1m 可设全局上限。", fmtTokens(r.Window)))
		}
	}
	if len(r.Tools) > 0 {
		parts := make([]string, len(r.Tools))
		for i, t := range r.Tools {
			parts[i] = t.Name + " " + fmtTokens(t.Tokens)
		}
		notes = append(notes, fmt.Sprintf("最大的工具定义：%s（共 %d 个）", strings.Join(parts, " · "), r.ToolCount))
	}
	return notes
}
