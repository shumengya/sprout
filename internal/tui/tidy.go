package tui

import (
	"context"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// Tidier 让模型挑出当前工作目录下没用的会话并归档（/tidy），由 main 提供实现。
type Tidier interface {
	// Tidy 阻塞到处理完或 ctx 取消；progress(done, total) 报告已经判断过的会话数，在后台 goroutine 里调用。
	Tidy(ctx context.Context, progress func(done, total int)) (TidyResult, error)
}

// TidyResult 是 /tidy 的结果。
type TidyResult struct {
	Candidates int           // 符合条件、要交给模型判断的会话数
	Checked    int           // 模型实际判断过的会话数
	Archived   []SessionInfo // 已归档的会话
	Failed     []string      // 读取、判断或归档失败的说明，每项一行
}

type tidyDoneMsg struct {
	res       TidyResult
	err       error
	cancelled bool
}

// tidyCmd 处理 /tidy：模型判断哪些会话没用，直接归档，结束时列出归档了哪些。
func (m *Model) tidyCmd(arg string) tea.Cmd {
	switch {
	case arg != "":
		m.status = "用法：/tidy（不带参数），让模型挑出当前目录下没用的会话并归档"
		return nil
	case m.opts.Tidier == nil:
		m.add(&entry{kind: kindNotice, text: "当前不能整理会话（没有可用的 agent）。"})
		return nil
	case m.busy():
		m.status = "正在生成、恢复、切换模型、压缩或处理会话中，请稍后再试"
		return nil
	}
	job, ctx, finished := m.startChore("整理会话")
	t := m.opts.Tidier
	run := func() (msg tea.Msg) {
		defer close(finished)
		defer func() {
			if r := recover(); r != nil {
				msg = tidyDoneMsg{err: fmt.Errorf("内部错误: %v", r)}
			}
		}()
		res, err := t.Tidy(ctx, func(done, total int) {
			job.total.Store(int32(total))
			job.done.Store(int32(done))
		})
		return tidyDoneMsg{res: res, err: err, cancelled: ctx.Err() != nil}
	}
	return tea.Batch(run, m.sp.Tick)
}

// onTidyDone 汇报结果：归档了哪些、在哪能找回，以及失败和取消的情况。
func (m *Model) onTidyDone(msg tidyDoneMsg) {
	m.endChore()
	r := msg.res
	switch {
	case msg.err != nil:
		m.add(&entry{kind: kindError, text: "整理会话失败：" + msg.err.Error()})
		return
	case r.Candidates == 0:
		m.add(&entry{kind: kindNotice, text: "当前目录下没有需要检查的会话（只看没起名、不超过 3 轮、不是当前正在用的会话）。"})
		return
	}
	var b strings.Builder
	fmt.Fprintf(&b, "检查了 %d 个会话", r.Checked)
	if msg.cancelled && r.Checked < r.Candidates {
		fmt.Fprintf(&b, "（已取消，还有 %d 个没检查）", r.Candidates-r.Checked)
	}
	if len(r.Archived) == 0 {
		b.WriteString("，没有要归档的。")
	} else {
		fmt.Fprintf(&b, "，归档了 %d 个：", len(r.Archived))
		for _, s := range r.Archived {
			fmt.Fprintf(&b, "\n  %s", oneLineTitle(s.Title(), 40))
		}
		b.WriteString("\n在 /resume 里按 Ctrl+O 可以查看归档区，Ctrl+A 移回。")
	}
	if len(r.Failed) > 0 {
		fmt.Fprintf(&b, "\n%d 项失败，再执行一次 /tidy 会重试：\n  %s", len(r.Failed), strings.Join(r.Failed, "\n  "))
	}
	m.add(&entry{kind: kindNotice, text: b.String()})
}
