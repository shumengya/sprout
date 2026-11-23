// Package cli 实现非交互的单次运行：sprout run "..."。
//
// 助手文本流式写 stdout；工具进度、错误、提示写 stderr，
// 这样脚本里 `sprout run ... > answer.txt` 只会捕获答案本身。
package cli

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/shumengya/sprout/internal/agent"
	"github.com/shumengya/sprout/internal/agent/event"
)

// 进程退出码。
const (
	ExitOK        = 0
	ExitError     = 1
	ExitCancelled = 130 // 约定：被 SIGINT 终止
)

// Runner 是 CLI 眼中的内核，*agent.Agent 满足它。
type Runner interface {
	Run(ctx context.Context, in agent.Input, sink event.Sink) error
}

// Run 执行一次提问并返回退出码。所有面向用户的输出（含错误）都已在这里打印，
// 调用方不需要再打印返回值对应的错误。
func Run(ctx context.Context, r Runner, in agent.Input, stdout, stderr io.Writer) int {
	p := &printer{out: stdout, err: stderr, atLineStart: true}
	err := r.Run(ctx, in, p)
	p.endOutput()
	switch {
	case err == nil:
		return ExitOK
	case ctx.Err() != nil:
		return ExitCancelled
	}
	return ExitError
}

// printer 把事件翻译成文本输出。
type printer struct {
	out, err    io.Writer
	atLineStart bool // stdout 当前是否在行首
}

func (p *printer) Emit(e event.Event) {
	switch e := e.(type) {
	case event.MessageDelta:
		p.write(clean(e.Text))
	case event.ToolRequested:
		p.status("[%s] %s", e.Call.Name, firstLine(clean(commandOf(e.Call.Arguments))))
	case event.ToolFinished:
		if e.Background {
			p.status("  └ 已转入后台")
			break
		}
		p.status("  └ %s", toolSummary(e))
	case event.BackgroundFinished:
		p.status("[%s] 后台任务结束（%s）：%s", e.Result.Name, e.Result.ID, toolSummary(e.Result))
	case event.Error:
		p.status("错误: %s", firstLine(clean(e.Message)))
	case event.Retrying:
		p.status("请求失败，%d 秒后重试（%d/%d）：%s", max(int((e.Delay+time.Second-1)/time.Second), 1), e.Attempt, e.Max, clean(e.Reason))
	case event.Compacted:
		switch {
		case e.Err != "":
			p.status("提示: 上下文接近上限，但生成摘要失败，历史保持原样继续：%s", firstLine(clean(e.Err)))
		case e.Mode == event.CompactPrune:
			p.status("提示: 上下文接近上限，已裁剪 %d 条较早的工具输出", e.Dropped)
		default:
			p.status("提示: 上下文接近上限，已把更早的 %d 条消息总结成摘要", e.Dropped)
		}
	case event.Subagent:
		p.subagent(e)
	case event.TurnFinished:
		switch e.Reason {
		case event.ReasonCancelled:
			p.status("已取消。")
		case event.ReasonLength:
			p.status("提示: 模型输出被长度上限截断，回答可能不完整。")
		}
	}
}

func (p *printer) write(s string) {
	if s == "" {
		return
	}
	io.WriteString(p.out, s)
	p.atLineStart = strings.HasSuffix(s, "\n")
}

// endOutput 保证 stdout 以换行结束，避免 shell 提示符接在答案末尾。
func (p *printer) endOutput() {
	if !p.atLineStart {
		p.write("\n")
	}
}

// status 写一行到 stderr。先补齐 stdout 的换行，否则两者同在终端时会粘在同一行。
func (p *printer) status(format string, args ...any) {
	p.endOutput()
	fmt.Fprintf(p.err, format+"\n", args...)
}

// subagent 把子代理的进度写到 stderr，缩进在 agent 工具那一行下面。
// 多个子代理并行时各行交错出现，所以每行都带上类型名。只报工具调用和出错，正文由报告交回。
func (p *printer) subagent(e event.Subagent) {
	switch in := e.Event.(type) {
	case event.ToolRequested:
		p.status("  │ %s · [%s] %s", e.Agent, in.Call.Name, firstLine(clean(commandOf(in.Call.Arguments))))
	case event.Error:
		p.status("  │ %s · 错误: %s", e.Agent, firstLine(clean(in.Message)))
	case event.Retrying:
		p.status("  │ %s · 请求失败，重试（%d/%d）：%s", e.Agent, in.Attempt, in.Max, clean(in.Reason))
	}
}

func toolSummary(e event.ToolFinished) string {
	switch {
	case e.Cancelled:
		return "已取消"
	case e.Err != "":
		return "失败: " + firstLine(clean(e.Err))
	case e.TimedOut:
		return "超时被终止，耗时 " + dur(e.Duration)
	}
	s := "成功"
	if e.ExitCode != 0 {
		s = fmt.Sprintf("失败（退出码 %d）", e.ExitCode)
	}
	s += " · " + dur(e.Duration)
	if e.TokensEst > 0 {
		s += fmt.Sprintf(" · 约 %d token", e.TokensEst)
	}
	if e.Truncated {
		s += " · 输出已截断"
	}
	return s
}

func dur(d time.Duration) string {
	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}
	return fmt.Sprintf("%.1fs", d.Seconds())
}
