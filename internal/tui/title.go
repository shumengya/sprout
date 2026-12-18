package tui

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/shumengya/sprout/internal/agent"
	"github.com/shumengya/sprout/internal/workflow"
)

type Titler = workflow.Titler

// titleDoneMsg 是 /title 结束后发回 Update 的消息。err 是取目标会话时的错误；单个会话的失败在 results 里。
type titleDoneMsg struct {
	all     bool
	targets int
	results []workflow.TitleResult
	err     error
}

// titleCmd 处理 /title：不带参数给当前会话起标题，all 给当前目录下还没起名的会话逐个起标题。
// 期间按忙碌处理（不能发送、切换、恢复），Esc / Ctrl+C 取消；已经写回的名字不会撤销。
func (m *Model) titleCmd(arg string) tea.Cmd {
	all := arg == "all"
	switch {
	case arg != "" && !all:
		m.status = "用法：/title 给当前会话起标题；/title all 给当前目录下还没起名的会话起标题"
		return nil
	case m.opts.Titler == nil:
		m.add(&entry{kind: kindNotice, text: "当前不能起标题（没有可用的 agent）。"})
		return nil
	case m.busy():
		m.status = "正在生成、恢复、切换模型、压缩或起标题中，请稍后再试"
		return nil
	}
	job, ctx, finished := m.startChore("起标题")
	t := m.opts.Titler

	run := func() (msg tea.Msg) {
		defer close(finished)
		var results []workflow.TitleResult
		defer func() {
			if r := recover(); r != nil {
				msg = titleDoneMsg{all: all, results: results, err: fmt.Errorf("内部错误: %v", r)}
			}
		}()
		total, results, err := workflow.TitleSessions(ctx, t, all, func(done, total int) {
			job.total.Store(int32(total))
			job.done.Store(int32(done))
		})
		return titleDoneMsg{all: all, targets: total, results: results, err: err}
	}
	return tea.Batch(run, m.sp.Tick)
}

// onTitleDone 汇报结果：成功的列出新名字，失败的列出原因，取消时说明还剩几个没处理。
func (m *Model) onTitleDone(msg titleDoneMsg) {
	all := msg.all
	m.endChore()
	switch {
	case errors.Is(msg.err, agent.ErrNothingToTitle):
		m.add(&entry{kind: kindNotice, text: "当前会话还没有对话，没什么可总结的。"})
		return
	case msg.err != nil:
		m.add(&entry{kind: kindError, text: "起标题失败：" + msg.err.Error()})
		return
	case all && msg.targets == 0:
		m.add(&entry{kind: kindNotice, text: "当前目录下没有还没起名的会话。"})
		return
	}

	var ok []workflow.TitleResult
	var failed []string
	var firstErr error
	for _, r := range msg.results {
		switch {
		case r.Err == nil:
			ok = append(ok, r)
		case errors.Is(r.Err, context.Canceled):
		default:
			firstErr = cmp.Or(firstErr, r.Err)
			failed = append(failed, fmt.Sprintf("  %s：%v", oneLineTitle(r.Session.Title(), 30), r.Err))
		}
	}
	if !all {
		switch {
		case len(ok) > 0:
			m.add(&entry{kind: kindNotice, text: "已把当前会话命名为「" + ok[0].Name + "」，/resume 里可以看到。"})
		case firstErr != nil:
			m.add(&entry{kind: kindError, text: "起标题失败：" + firstErr.Error()})
		default:
			m.add(&entry{kind: kindNotice, text: "已取消起标题。"})
		}
		return
	}

	var b strings.Builder
	fmt.Fprintf(&b, "已为 %d 个会话起标题", len(ok))
	if done := len(ok) + len(failed); done < msg.targets {
		fmt.Fprintf(&b, "（已取消，还有 %d 个没处理）", msg.targets-done)
	}
	b.WriteString("：")
	for _, r := range ok {
		fmt.Fprintf(&b, "\n  %s → %s", oneLineTitle(r.Session.Prompt, 30), r.Name)
	}
	if len(failed) > 0 {
		fmt.Fprintf(&b, "\n%d 个失败，再执行一次 /title all 会重试：\n%s", len(failed), strings.Join(failed, "\n"))
	}
	m.add(&entry{kind: kindNotice, text: b.String()})
}
