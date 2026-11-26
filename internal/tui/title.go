package tui

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"

	tea "charm.land/bubbletea/v2"

	"github.com/shumengya/sprout/internal/agent"
)

// Titler 让模型总结会话并起标题（/title），由 main 提供实现。
type Titler interface {
	// Targets 返回要起标题的会话：all 为 false 时只有当前会话，否则是当前工作目录下还没起名的会话。
	// 当前会话还没有对话时返回 agent.ErrNothingToTitle。
	Targets(all bool) ([]SessionInfo, error)
	// Title 让模型总结会话 path 并写回名字，返回新名字。它会阻塞到模型返回，ctx 用于取消。
	Title(ctx context.Context, path string) (string, error)
}

// titleJob 是进行中的 /title。done / total 由后台 goroutine 更新、渲染时读取，所以用原子量。
type titleJob struct {
	all         bool
	done, total atomic.Int32
}

type titleResult struct {
	s    SessionInfo
	name string
	err  error
}

// titleDoneMsg 是 /title 结束后发回 Update 的消息。err 是取目标会话时的错误；单个会话的失败在 results 里。
type titleDoneMsg struct {
	targets int
	results []titleResult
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
	job := &titleJob{all: all}
	m.titling = job
	m.started = m.now()
	m.status = ""
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	finished := make(chan struct{})
	m.finished = finished
	t := m.opts.Titler

	run := func() (msg tea.Msg) {
		defer close(finished)
		var results []titleResult
		defer func() {
			if r := recover(); r != nil {
				msg = titleDoneMsg{results: results, err: fmt.Errorf("内部错误: %v", r)}
			}
		}()
		targets, err := t.Targets(all)
		if err != nil {
			return titleDoneMsg{err: err}
		}
		job.total.Store(int32(len(targets)))
		for _, s := range targets {
			if ctx.Err() != nil {
				break
			}
			name, err := t.Title(ctx, s.Path)
			results = append(results, titleResult{s, name, err})
			job.done.Add(1)
		}
		return titleDoneMsg{targets: len(targets), results: results}
	}
	return tea.Batch(run, m.sp.Tick)
}

// label 是活动行与状态栏里的说法；批量时带上进度。
func (j *titleJob) label() string {
	if total := j.total.Load(); j.all && total > 0 {
		return fmt.Sprintf("起标题 %d/%d", min(j.done.Load()+1, total), total)
	}
	return "起标题"
}

// onTitleDone 汇报结果：成功的列出新名字，失败的列出原因，取消时说明还剩几个没处理。
func (m *Model) onTitleDone(msg titleDoneMsg) {
	all := m.titling != nil && m.titling.all
	m.titling, m.status = nil, ""
	if m.cancel != nil {
		m.cancel() // 释放 context
		m.cancel = nil
	}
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

	var ok []titleResult
	var failed []string
	var firstErr error
	for _, r := range msg.results {
		switch {
		case r.err == nil:
			ok = append(ok, r)
		case errors.Is(r.err, context.Canceled):
		default:
			firstErr = cmp.Or(firstErr, r.err)
			failed = append(failed, fmt.Sprintf("  %s：%v", oneLineTitle(r.s.Title(), 30), r.err))
		}
	}
	if !all {
		switch {
		case len(ok) > 0:
			m.add(&entry{kind: kindNotice, text: "已把当前会话命名为「" + ok[0].name + "」，/resume 里可以看到。"})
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
		fmt.Fprintf(&b, "\n  %s → %s", oneLineTitle(r.s.Prompt, 30), r.name)
	}
	if len(failed) > 0 {
		fmt.Fprintf(&b, "\n%d 个失败，再执行一次 /title all 会重试：\n%s", len(failed), strings.Join(failed, "\n"))
	}
	m.add(&entry{kind: kindNotice, text: b.String()})
}
