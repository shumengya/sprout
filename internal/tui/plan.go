package tui

import (
	"errors"
	"fmt"
	"os"

	tea "charm.land/bubbletea/v2"

	"github.com/shumengya/sprout/internal/workflow"
)

func (m *Model) restorePlan(id string) {
	m.openPlan(workflow.RestorePlan(m.opts.Info.DataDir, id))
}

func (m *Model) openPlan(p *workflow.Plan) {
	if p == nil {
		m.add(&entry{kind: kindError, text: "无法定位计划文档，未恢复计划模式。"})
		return
	}
	m.plan = p
	m.add(&entry{kind: kindNotice, text: "计划模式 · 只读调研。直接输入任务或修改意见，/plan 查看文档，/plan stop 退出。\n计划文件：" + m.plan.Path})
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
			m.add(&entry{kind: kindNotice, text: "已退出计划模式，不执行修改。已保存的文档保留在：" + p.Path})
		} else {
			m.add(&entry{kind: kindNotice, text: "计划模式 · 只读调研\n" + p.Path + "\n/plan 查看 · /plan run 确认执行 · /plan stop 退出"})
		}
		return nil
	}
	switch {
	case m.auto != nil:
		m.status = "请先用 " + m.auto.Name + " stop 停止自动任务"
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
			m.openPlan(workflow.NewPlan(m.opts.Info.DataDir, m.now()))
		}
		if m.plan != nil && arg != "" {
			return m.sendMessage(arg)
		}
	}
	return nil
}

type planLoadedMsg struct {
	plan         *workflow.Plan
	turn         int
	action, text string
	approved     string
	err          error
}

func (m *Model) loadPlan(action string) tea.Cmd {
	p, turn, reviewed := m.plan, m.turn, m.plan.Reviewed
	return func() tea.Msg {
		text, err := workflow.ReadPlan(p.Path)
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
	if in, ok := workflow.Execution(msg.approved, msg.text); msg.action == "approved" && ok {
		m.plan = nil
		m.running, m.follow = true, true
		m.add(&entry{kind: kindUser, text: "执行已确认的计划：" + p.Path})
		return m.startTurn(in)
	}
	if msg.action == "approved" {
		m.add(&entry{kind: kindNotice, text: "文档已变化，尚未执行，请重新确认。"})
	}
	p.Reviewed = msg.text
	m.add(&entry{kind: kindNotice, text: "当前计划：" + p.Path})
	m.add(&entry{kind: kindAssistant, text: msg.text})
	if msg.action != "" {
		m.confirmPlan()
	}
	return nil
}

func (m *Model) confirmPlan() {
	m.openPopup(&popup{
		title: "执行计划？", body: fmt.Sprintf("%s\n执行后恢复普通工具权限。按 Esc 继续讨论，可滚动阅读或直接编辑文档。", m.plan.Path),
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
