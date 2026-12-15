package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/shumengya/sprout/internal/cron"
)

type cronPicker struct {
	nav  listNav
	jobs []cron.Status
	busy string
	note panelNote
}

type cronMsg struct {
	panel  *cronPicker
	method string
	result cron.Result
	err    error
}

func (m *Model) cronCmd(arg string) tea.Cmd {
	if m.opts.Cron == nil {
		m.status = "当前未接入常驻服务"
		return nil
	}
	method, req, err := cron.ParseCommand(arg)
	if err != nil {
		m.add(&entry{kind: kindNotice, text: err.Error()})
		return nil
	}
	if arg == "" {
		m.cronPick = &cronPicker{}
	}
	return m.cronRequest(method, req)
}

func (m *Model) cronRequest(method string, req cron.Request) tea.Cmd {
	p, call := m.cronPick, m.opts.Cron
	send := func() tea.Cmd {
		if p != nil {
			p.busy = "正在处理…"
		}
		return func() tea.Msg {
			result, err := call(method, req)
			return cronMsg{p, method, result, err}
		}
	}
	if method == "cron/delete" {
		m.openPopup(confirmPopup("删除定时任务", fmt.Sprintf("删除任务 #%d？已生成的会话和执行日志会保留。", req.ID), "删除", send, nil))
		return nil
	}
	return send()
}

func cronRow(j cron.Status) string {
	state := "已停用"
	if j.Next != nil {
		state = "下次 " + j.Next.Format("2006-01-02 15:04 -0700")
	}
	if j.Running {
		state = "运行中 · " + state
	}
	return fmt.Sprintf("#%d  %s  %s  %s", j.ID, j.Schedule, state, oneLineTitle(j.Prompt, 100))
}

func (m *Model) onCron(msg cronMsg) {
	p := msg.panel
	if p != nil && p != m.cronPick {
		return
	}
	if p != nil {
		p.busy = ""
	}
	if msg.err != nil {
		if p != nil && p.jobs != nil {
			p.note.set(msg.err.Error(), false)
			return
		}
		m.cronPick = nil
		m.add(&entry{kind: kindError, text: "定时任务：" + msg.err.Error()})
		return
	}
	r := msg.result
	var text string
	switch msg.method {
	case "cron/create":
		j := r.Jobs[len(r.Jobs)-1]
		text = "已创建定时任务 " + cronRow(j)
	case "cron/list":
		if p == nil {
			lines := []string{fmt.Sprintf("定时任务（%d）", len(r.Jobs))}
			for _, j := range r.Jobs {
				lines = append(lines, cronRow(j))
			}
			text = strings.Join(lines, "\n")
		}
	case "cron/logs":
		lines := []string{fmt.Sprintf("任务 #%d · 最近 %d 次执行", r.ID, len(r.Logs))}
		for _, run := range r.Logs {
			status := "成功"
			if run.Error != "" {
				status = "失败：" + run.Error
			}
			line := run.Started.Local().Format("2006-01-02 15:04:05") + "  " + status
			if run.Session != "" {
				line += "\n  /resume " + run.Session
			}
			lines = append(lines, line)
		}
		text = strings.Join(lines, "\n")
	case "cron/run":
		text = fmt.Sprintf("任务 #%d 已开始，完成后用 /cron logs %d 查看结果", r.ID, r.ID)
	case "cron/delete":
		text = fmt.Sprintf("任务 #%d 已删除", r.ID)
	case "cron/pause":
		text = fmt.Sprintf("任务 #%d 已暂停", r.ID)
	case "cron/resume":
		text = fmt.Sprintf("任务 #%d 已恢复", r.ID)
	}
	if p != nil {
		p.jobs = r.Jobs
		p.nav.clamp(len(p.jobs))
		p.note.set(text, true)
		if msg.method != "cron/logs" {
			return
		}
		m.cronPick = nil
	}
	m.add(&entry{kind: kindNotice, text: text})
}

func (m *Model) cronKey(key string) tea.Cmd {
	p := m.cronPick
	if key == "esc" || key == "ctrl+c" {
		m.cronPick = nil
		return nil
	}
	if p.busy != "" {
		return nil
	}
	if key == "f" {
		return m.cronRequest("cron/list", cron.Request{})
	}
	if len(p.jobs) == 0 || p.nav.key(key, len(p.jobs), m.panelRows(14, 12), navKeys{ctrl: true, vim: true}) {
		return nil
	}
	j := p.jobs[p.nav.cursor]
	var method string
	switch key {
	case "space":
		method = "cron/resume"
		if j.Enabled {
			method = "cron/pause"
		}
	case "d":
		method = "cron/delete"
	case "r":
		method = "cron/run"
	case "l":
		method = "cron/logs"
	case "enter":
		m.cronPick = nil
		m.add(&entry{kind: kindNotice, text: fmt.Sprintf("%s\n工作目录：%s\n任务：%s", cronRow(j), j.Cwd, j.Prompt)})
		return nil
	default:
		return nil
	}
	return m.cronRequest(method, cron.Request{ID: j.ID})
}

func (m *Model) cronView(w int) string {
	p := m.cronPick
	lines := []string{styBrowseTitle.Render("定时任务 · /cron"), styFaint.Render("↑↓ 选择 · 空格 启停 · Enter 详情 · r 执行 · l 日志 · d 删除 · f 刷新 · Esc 关闭")}
	if len(p.jobs) == 0 && p.busy == "" {
		lines = append(lines, "暂无任务。按 Esc 后输入 /cron daily 08:00 搜索今天的 AI 新闻")
	}
	from, to := p.nav.window(len(p.jobs), m.panelRows(14, 12))
	for i := from; i < to; i++ {
		row := sanitize(cronRow(p.jobs[i]))
		if i == p.nav.cursor {
			lines = append(lines, selectedRow("❯ "+row, w))
		} else {
			lines = append(lines, "  "+row)
		}
	}
	lines = append(lines, panelFooter(p.nav.cursor, len(p.jobs), p.busy, p.note))
	return panelView(lines, w)
}
