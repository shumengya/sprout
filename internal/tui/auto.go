package tui

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/shumengya/sprout/internal/agent"
	"github.com/shumengya/sprout/internal/agent/event"
)

const goalLimit = 10

type autoTask struct {
	name, task string
	interval   time.Duration
	next       time.Time
	round      int
	running    bool // 等待期间用户可以另起普通对话，不能把那一轮的结果算给本任务
	lastLine   string
}

func (m *Model) autoCmd(name, arg string) {
	a := m.auto
	if arg == "" || arg == "status" || arg == "stop" {
		switch {
		case a == nil || a.name != name:
			usage := "/goal 目标（例如 /goal 修复失败的测试并验证）"
			if name == "/loop" {
				usage = "/loop 间隔 任务（例如 /loop 5m 查看构建进度，完成后停止）"
			}
			m.add(&entry{kind: kindNotice, text: name + " 当前没有任务。用法：" + usage})
		case arg == "stop":
			m.stopAuto()
		default:
			m.add(&entry{kind: kindNotice, text: a.label(m.now()) + " · " + a.task + "\n停止：" + name + " stop"})
		}
		return
	}
	switch {
	case m.plan != nil:
		m.status = "请先用 /plan stop 退出计划模式"
		return
	case a != nil:
		m.status = "已有任务，请先用 " + a.name + " stop 停止"
		return
	case m.busy():
		m.status = "请等当前操作结束后再启动 " + name
		return
	case m.opts.Disabled != "":
		m.status = "无法发送：" + firstLine(m.opts.Disabled)
		return
	}
	a = &autoTask{name: name, task: arg}
	if name == "/loop" {
		d, task, _ := strings.Cut(arg, " ")
		interval, err := time.ParseDuration(d)
		a.task = strings.TrimSpace(task)
		if err != nil || interval < time.Second || a.task == "" {
			m.status = "用法：/loop 间隔 任务（间隔至少 1s，例如 /loop 5m 查看构建进度）"
			return
		}
		a.interval = interval
	}
	m.auto = a
}

func (m *Model) stopAuto() {
	a := m.auto
	m.auto = nil
	if a.running {
		m.cancel()
	}
	m.add(&entry{kind: kindNotice, text: a.name + " 已停止。"})
}

func (a *autoTask) label(now time.Time) string {
	if a.name == "/goal" {
		return fmt.Sprintf("/goal 第 %d/%d 轮", a.round, goalLimit)
	}
	s := fmt.Sprintf("/loop %s · 第 %d 次", a.interval, a.round)
	if a.running {
		return s
	}
	if !now.Before(a.next) {
		return s + "已结束，等待空闲"
	}
	return s + "已结束，" + fmtWait(a.next.Sub(now)) + "后再次执行"
}

// Update 每秒都会收到资源采样消息。按结束时间调度，不积压错过的周期，也不为旧会话留下计时器。
func (m *Model) startAutoTurn() tea.Cmd {
	a := m.auto
	if a == nil || m.busy() || m.now().Before(a.next) || m.panelOpen() {
		return nil
	}
	a.round++
	a.running, a.lastLine = true, ""
	text := a.label(m.now()) + "：" + a.task
	m.add(&entry{kind: kindUser, text: text})
	if a.name == "/goal" {
		text += `

本轮请结合已有进展，直接推进上述目标，不要重复已完成的操作。对照目标实际验证结果，说明证据和未完成项。
仅在已核验达成时，最后单独一行写 [GOAL_DONE]；需要用户决定、缺少必要条件或无法继续时，说明阻塞原因，最后单独一行写 [GOAL_BLOCKED]。否则说明下一步，Sprout 会自动继续。`
	} else {
		text += `

只执行本次任务并报告结果，不要自行等待或设置定时器。若用户指定的停止条件已满足，或遇到无法继续的阻碍，请说明原因并在最后单独一行写 [LOOP_STOP]；否则由 Sprout 定时发起下一次。`
	}
	m.running = true
	m.refresh()
	return m.startTurn(agent.Input{Text: text})
}

func (m *Model) finishAutoTurn(reason string) {
	a := m.auto
	if a == nil || !a.running {
		return
	}
	a.running = false
	var note string
	switch {
	case reason != event.ReasonStop:
		note = "本轮未正常完成，已停止。"
	case a.name == "/loop" && a.lastLine == "[LOOP_STOP]":
		note = "模型报告停止条件满足或任务受阻，已停止。"
	case a.name == "/goal" && a.lastLine == "[GOAL_DONE]":
		note = "模型报告目标已达成。"
	case a.name == "/goal" && a.lastLine == "[GOAL_BLOCKED]":
		note = "目标受阻，已停止。"
	case a.name == "/goal" && a.round >= goalLimit:
		note = fmt.Sprintf("已达 %d 轮上限，尚未确认目标完成。", goalLimit)
	default:
		a.next = m.now().Add(a.interval)
		return
	}
	m.auto = nil
	m.add(&entry{kind: kindNotice, text: a.name + " " + note})
}
