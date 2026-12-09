// Package tui 是 Bubble Tea v2 终端界面。它只通过 event 协议观察内核，不 import 内核的实现。
//
// 约定：Update 里不做 IO，所有副作用（启动 agent、等待事件）都通过 tea.Cmd。
package tui

import (
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/shumengya/sprout/internal/agent/event"
)

type kind int

const (
	kindUser kind = iota
	kindAssistant
	kindTool
	kindNotice
	kindError
	kindWarn    // 警告：如自动重试中的提示，黄色
	kindThink   // 模型的思维链（reasoning_content）
	kindStats   // 每轮回答下方的统计行：耗时、首字、速度、token
	kindContext // /context 的上下文占用分布，内容在 report 里
)

// 颜色用 ANSI 基础色，跟随终端主题，深浅色背景下都可读。
var (
	styUser  = lipgloss.NewStyle().Foreground(lipgloss.Color("6"))
	styImg   = lipgloss.NewStyle().Foreground(lipgloss.Color("2")) // 图片标记：[文件名]
	styTool  = lipgloss.NewStyle().Foreground(lipgloss.Color("5")).Bold(true)
	stySkill = lipgloss.NewStyle().Foreground(lipgloss.Color("2")).Bold(true) // 技能被触发时的标记
	styFaint = lipgloss.NewStyle().Faint(true)
	// 报错用亮红加粗加 ✗ 前缀：和助手的正文、灰色提示一眼区分开。
	styErr  = lipgloss.NewStyle().Foreground(lipgloss.Color("9")).Bold(true)
	styWarn = lipgloss.NewStyle().Foreground(lipgloss.Color("3"))
	// 本地提示（/命令的结果、启动说明）：蓝色 › 开头、淡色正文，和助手正文、统计行分开。
	styNoticeMark = lipgloss.NewStyle().Foreground(lipgloss.Color("4")).Bold(true)
	styNotice     = lipgloss.NewStyle().Faint(true)
	// 排队中的用户消息：保留用户色但变暗，表示还没发出去。
	styQueued = lipgloss.NewStyle().Foreground(lipgloss.Color("6")).Faint(true)
)

// entryImage 是用户消息附带的一张图片。
// source 是它在正文里对应的原始片段（如用户直接粘贴的路径），渲染时换成 [name]；
// 为空表示图片不在正文里（/image 显式附加），单独列一行。
type entryImage struct {
	name   string
	source string
	size   string
}

// entry 是 transcript 里的一个条目。渲染结果按宽度缓存，流式追加时只重绘当前条目。
type entry struct {
	kind kind
	text string // user / assistant / notice / error 的正文

	// images 是用户消息附带的图片，见 entryImage。
	images []entryImage
	// queued 表示这条用户消息还在队列里：生成中提交的，等当前步骤完成后才会真正发出。
	queued bool
	// midTurn 表示这条用户消息是在一轮进行中接进去的（排队消息在一批工具执行完后送达），
	// 它属于那一轮，不单独算一轮。
	midTurn bool

	// 工具条目
	name    string
	command string
	running bool
	// bg 表示调用已转入后台、还没结束：fin 此时只是占位结果，真正的结果由 BackgroundFinished 带来。
	bg  bool
	fin event.ToolFinished
	// skill 非空表示这次调用读的是某个技能的 SKILL.md 或其目录下的文件，值是技能名，卡片上会标出来。
	skill string
	// sub 是 agent 工具派出的子代理的进度；其他工具为 nil。
	sub *subRun

	// report 是 kindContext 条目的内容：执行 /context 那一刻的快照。
	report *ContextReport

	// 思维链条目：live 表示还在流式输出，此时只预览最后几行。
	live bool
	// open 表示展开全文（点击条目或 /think 切换）；thinkStart 是第一段增量到达的时间，
	// thinkDur 是思考耗时（从会话恢复或非流式给出时没有，为 0）；thinkTokens 是服务端报告的思维链 token 数，0 表示未报告；
	// thinkEst 是内核的估算（MessageCompleted.ReasoningTokensEst），服务端没报告时显示它。
	open        bool
	thinkStart  time.Time
	thinkDur    time.Duration
	thinkTokens int
	thinkEst    int

	cache    string
	cacheW   int
	cacheExp bool // 渲染缓存对应的展开状态
	dirty    bool
}

func (e *entry) touch() { e.dirty = true }

// render 返回条目在宽度 w 下的渲染结果，按宽度和展开状态缓存。
func (e *entry) render(w int) string {
	if !e.dirty && e.cacheW == w && e.cacheExp == e.open {
		return e.cache
	}
	e.cache, e.cacheW, e.cacheExp, e.dirty = e.draw(w), w, e.open, false
	return e.cache
}

func (e *entry) draw(w int) string {
	switch e.kind {
	case kindUser:
		// 不加前缀，靠颜色和助手回答区分；助手回答保持终端默认前景色。
		var b strings.Builder
		for _, img := range e.images {
			if img.source != "" {
				continue // 正文里的路径会原位换成 [文件名]，不再单独列一行
			}
			b.WriteString(styImg.Render(wrap("["+sanitize(img.name)+"]", w)))
			b.WriteString(styFaint.Render("  " + img.size))
			b.WriteString("\n")
		}
		if e.queued {
			// 排队中的消息不走图片原位替换：发出前的样子尽量简单，发出后再按正常样式重绘。
			b.WriteString(styQueued.Render(wrap(sanitize(e.text), w)))
			b.WriteString("\n")
			b.WriteString(styFaint.Render("排队中，当前步骤完成后发送"))
			return b.String()
		}
		b.WriteString(drawUserText(e.text, e.images, w))
		return b.String()
	case kindAssistant:
		return renderMarkdown(sanitize(e.text), w)
	case kindTool:
		return e.drawTool(w)
	case kindThink:
		return e.drawThink(w)
	case kindError:
		// 「错误：」放进正文一起折行，前缀只占 2 列，和缩进对齐。
		return styErr.Render(hang("✗ ", 2, wrap("错误："+sanitize(e.text), w-2)))
	case kindWarn:
		return styWarn.Render(hang("⟳ ", 2, wrap(sanitize(e.text), w-2)))
	case kindContext:
		return drawContext(e.report, w)
	case kindNotice:
		// 和报错的 ✗、警告的 ⟳ 一样用首行标记加缩进：几条提示紧挨着也分得清每条从哪开始。
		lines := strings.Split(wrap(sanitize(e.text), max(w-2, 1)), "\n")
		for i, l := range lines {
			lead := "  "
			if i == 0 {
				lead = styNoticeMark.Render("›") + " "
			}
			lines[i] = lead + styNotice.Render(l)
		}
		return strings.Join(lines, "\n")
	}
	return styFaint.Render(wrap(sanitize(e.text), w))
}

// entryGap 是相邻两个条目之间的分隔。只在两处空一行：用户消息之前（分开每一轮），
// 以及一段提示开始之前（/命令的结果和上面的对话分开，/context 的占用分布也算提示）。同一轮里的思考、工具卡片、回答、统计行
// 以及连续的提示、警告、报错都紧挨着，靠各自的标记和颜色区分，免得空行占掉半屏。
func entryGap(prev, cur kind) string {
	system := func(k kind) bool { return k == kindNotice || k == kindWarn || k == kindError || k == kindContext }
	if cur == kindUser || ((cur == kindNotice || cur == kindContext) && !system(prev)) {
		return "\n\n"
	}
	return "\n"
}

// hang 给多行文本加首行前缀和后续行缩进。
func hang(prefix string, indent int, body string) string {
	lines := strings.Split(body, "\n")
	pad := strings.Repeat(" ", indent)
	for i := range lines {
		if i == 0 {
			lines[i] = prefix + lines[i]
		} else {
			lines[i] = pad + lines[i]
		}
	}
	return strings.Join(lines, "\n")
}

// sanitize 去掉会破坏终端布局的内容：ANSI 转义、制表符、回车和其他控制字符。
// 命令输出可能带颜色码，直接渲染会让宽度计算失真。
func sanitize(s string) string {
	s = ansi.Strip(s)
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\n':
			b.WriteRune(r)
		case r == '\t':
			b.WriteString("    ")
		case r < 0x20, r == 0x7f, r >= 0x80 && r < 0xa0:
			// 丢弃控制字符，含 \r
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}
