package tui

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"github.com/shumengya/sprout/internal/agent"
	"github.com/shumengya/sprout/internal/agent/event"
	"github.com/shumengya/sprout/internal/agent/tool/file"
)

const planInstructions = `

【/plan · 只读讨论】本轮只调研和修订方案，绝不实施。可用 read 列目录、按 query 搜索或阅读文件；不能运行命令。基于实际证据区分已知事实和假设。
最终回答直接输出以“# 标题”开头的完整 Markdown 文档，不加外层代码围栏或寒暄，Sprout 会把它保存为计划。写明目标和范围、现状与依据、分步改动、验证方法和待确认问题。根据本轮意见修改，保留未受影响的决定和用户手工修改；信息不足时列出待讨论项，不要编造。
以下是本轮开始时的 Markdown，以此为准（空表示新计划）：
`

type planState struct {
	id, path string
	// 生成期间由该轮独占；TurnFinished 送达后才由界面用于确认。
	reviewed string
}

var planIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

func (m *Model) restorePlan(id string) {
	// 会话文件可以来自外部，只接受标识，不从历史恢复任意可写路径。
	if !planIDPattern.MatchString(id) || m.opts.Info.DataDir == "" {
		m.add(&entry{kind: kindError, text: "无法定位计划文档，未恢复计划模式。"})
		return
	}
	m.plan = &planState{id: id, path: filepath.Join(m.opts.Info.DataDir, "plans", id+".md")}
	m.add(&entry{kind: kindNotice, text: "计划模式 · 只读调研。直接输入任务或修改意见，/plan 查看文档，/plan stop 退出。\n计划文件：" + m.plan.path})
}

func (m *Model) planCmd(arg string) tea.Cmd {
	p := m.plan
	switch arg {
	case "status", "stop":
		if p == nil {
			m.add(&entry{kind: kindNotice, text: "未进入计划模式。用法：/plan 任务"})
		} else if arg == "stop" {
			if m.running {
				m.cancel()
			}
			m.plan = nil
			m.add(&entry{kind: kindNotice, text: "已退出计划模式，不执行修改。已保存的文档保留在：" + p.path})
		} else {
			m.add(&entry{kind: kindNotice, text: "计划模式 · 只读调研\n" + p.path + "\n/plan 查看 · /plan run 确认执行 · /plan stop 退出"})
		}
		return nil
	}
	switch {
	case m.auto != nil:
		m.status = "请先用 " + m.auto.name + " stop 停止自动任务"
	case m.busy():
		m.status = "请等当前操作结束后再使用 /plan"
	case m.opts.Disabled != "":
		m.status = "无法发送：" + firstLine(m.opts.Disabled)
	case arg == "run" && p == nil:
		m.status = "没有待执行的计划，请先用 /plan 任务"
	case p != nil && (arg == "" || arg == "run"):
		return m.loadPlan(arg)
	default:
		if p == nil {
			m.restorePlan(m.now().Format("20060102-150405") + "-" + rand.Text()[:10])
		}
		if m.plan != nil && arg != "" {
			return m.sendMessage(arg)
		}
	}
	return nil
}

func readPlan(path string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return "", errors.New("计划必须是 1 MiB 以内的普通 Markdown 文件")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	if !utf8.Valid(b) || strings.TrimSpace(string(b)) == "" {
		return "", errors.New("计划文件为空或不是 UTF-8 文本")
	}
	return string(b), nil
}

func (p *planState) discuss(ctx context.Context, runner Runner, in agent.Input, sink event.Sink) {
	p.reviewed = ""
	before, err := readPlan(p.path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		sink.Emit(event.Error{Message: "读取计划失败：" + err.Error()})
		sink.Emit(event.TurnFinished{Reason: event.ReasonError})
		return
	}
	in.PlanContext = planInstructions + before
	var draft string
	var end event.TurnFinished
	_ = runner.Run(ctx, in, event.SinkFunc(func(ev event.Event) {
		switch e := ev.(type) {
		case event.MessageCompleted:
			if len(e.ToolCalls) == 0 {
				draft = strings.TrimSpace(e.Content) + "\n"
			}
		case event.TurnFinished:
			// 不在内核持有会话锁时写 Markdown；保存完成前界面仍处于生成中。
			end = e
			return
		}
		sink.Emit(ev)
	}))
	if end.Reason == event.ReasonStop && ctx.Err() == nil {
		if err := p.save(before, draft); err != nil {
			sink.Emit(event.Error{Message: "计划未保存：" + err.Error()})
		} else {
			p.reviewed = draft
		}
	}
	if end.Reason != "" {
		sink.Emit(end)
	}
}

func (p *planState) save(before, draft string) error {
	if !strings.HasPrefix(draft, "# ") {
		return errors.New("本轮回答不是以一级标题开头的 Markdown 计划，请继续讨论")
	}
	if len(draft) > 1<<20 {
		return errors.New("文档超过 1 MiB，请让模型精简计划")
	}
	current, err := readPlan(p.path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if current != before {
		return errors.New("生成期间文档已被外部修改，未覆盖。请用 /plan 查看后继续讨论")
	}
	return file.WriteAtomic(p.path, draft, 0600)
}

type planLoadedMsg struct {
	plan         *planState
	turn         int
	action, text string
	approved     string
	err          error
}

func (m *Model) loadPlan(action string) tea.Cmd {
	p, turn, reviewed := m.plan, m.turn, m.plan.reviewed
	return func() tea.Msg {
		text, err := readPlan(p.path)
		return planLoadedMsg{p, turn, action, text, reviewed, err}
	}
}

func (m *Model) onPlanLoaded(msg planLoadedMsg) tea.Cmd {
	if m.plan != msg.plan || m.turn != msg.turn || m.busy() || m.panelOpen() {
		return nil
	}
	if msg.err != nil {
		text := "读取计划失败：" + msg.err.Error()
		if errors.Is(msg.err, os.ErrNotExist) {
			text = "还没有计划文档，直接输入任务开始调研。"
		}
		m.add(&entry{kind: kindNotice, text: text})
		return nil
	}
	p := m.plan
	if msg.action == "approved" && msg.approved == msg.text {
		m.plan = nil
		m.running, m.follow = true, true
		m.add(&entry{kind: kindUser, text: "执行已确认的计划：" + p.path})
		return m.startTurn(agent.Input{Text: "已退出只读计划模式。请按以下已确认的 Markdown 方案实施并验证，报告结果和未完成项。以本次确认的正文为准：\n\n" + msg.text})
	}
	if msg.action == "approved" {
		m.add(&entry{kind: kindNotice, text: "文档已变化，尚未执行，请重新确认。"})
	}
	p.reviewed = msg.text
	m.add(&entry{kind: kindNotice, text: "当前计划：" + p.path})
	m.add(&entry{kind: kindAssistant, text: msg.text})
	if msg.action != "" {
		m.confirmPlan()
	}
	return nil
}

func (m *Model) confirmPlan() {
	m.openPopup(&popup{
		title: "执行计划？", body: fmt.Sprintf("%s\n执行后恢复普通工具权限。按 Esc 继续讨论，可滚动阅读或直接编辑文档。", m.plan.path),
		buttons: []string{"执行计划", "继续讨论", "退出计划"}, sel: 1, cancel: 1,
		choose: func(i int) tea.Cmd {
			switch i {
			case 0:
				return m.loadPlan("approved")
			case 2:
				return m.planCmd("stop")
			}
			return nil
		},
	})
}
