package tui

import (
	tea "charm.land/bubbletea/v2"

	"github.com/shumengya/sprout/internal/workflow"
)

func (m *Model) autoCmd(name, arg string) {
	a := m.auto
	if arg == "" || arg == "status" || arg == "stop" {
		switch {
		case a == nil || a.Name != name:
			usage := "/goal 目标（例如 /goal 修复失败的测试并验证）"
			if name == "/loop" {
				usage = "/loop 间隔 任务（例如 /loop 5m 查看构建进度，完成后停止）"
			}
			m.add(&entry{kind: kindNotice, text: name + " 当前没有任务。用法：" + usage})
		case arg == "stop":
			m.stopAuto()
		default:
			m.add(&entry{kind: kindNotice, text: a.Label(m.now()) + " · " + a.Task + "\n停止：" + name + " stop"})
		}
		return
	}
	switch {
	case m.plan != nil:
		m.status = "请先用 /plan stop 退出计划模式"
		return
	case a != nil:
		m.status = "已有任务，请先用 " + a.Name + " stop 停止"
		return
	case m.busy():
		m.status = "请等当前操作结束后再启动 " + name
		return
	case m.opts.Disabled != "":
		m.status = "无法发送：" + firstLine(m.opts.Disabled)
		return
	}
	a, err := workflow.NewAuto(name, arg)
	if err != nil {
		m.status = err.Error()
		return
	}
	m.auto = a
}

func (m *Model) stopAuto() {
	a := m.auto
	m.auto = nil
	if a.Running {
		m.cancel()
	}
	m.add(&entry{kind: kindNotice, text: a.Name + " 已停止。"})
}

// Update 每秒都会收到资源采样消息。按结束时间调度，不积压错过的周期，也不为旧会话留下计时器。
func (m *Model) startAutoTurn() tea.Cmd {
	a := m.auto
	if a == nil || m.busy() || m.now().Before(a.Next) || m.panelOpen() {
		return nil
	}
	label, in := a.Begin(m.now())
	m.add(&entry{kind: kindUser, text: label})
	m.running = true
	m.refresh()
	return m.startTurn(in)
}

func (m *Model) finishAutoTurn(reason string) {
	a := m.auto
	if a == nil || !a.Running {
		return
	}
	if note := a.Finish(reason, m.now()); note != "" {
		m.auto = nil
		m.add(&entry{kind: kindNotice, text: note})
	}
}
