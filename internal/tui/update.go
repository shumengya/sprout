package tui

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"

	"github.com/shumengya/sprout/internal/agent"
	"github.com/shumengya/sprout/internal/agent/event"
	"github.com/shumengya/sprout/internal/media"
)

// Update 只改状态、返回 Cmd，不做 IO。每条消息处理完都让对话区高度跟上底部：
// 打字会让输入框增高，按键会清掉状态提示，开始或结束一轮会让活动行出现或消失。
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	model, cmd := m.update(msg)
	// MCP 连好时若正忙，推迟到任意一条消息处理完、状态回到空闲时再接入；
	// 这样不必在每个“操作结束”的分支里各补一次。
	if s := m.opts.Subagents; s != nil && !m.busy() {
		select {
		case <-s.Wake():
			s.Flush(event.SinkFunc(m.onEvent))
			m.refresh()
		default:
		}
	}
	m.applyMCP()
	// models.jsonc 改过也一样：等空闲再重新读取，排队的消息会等它读完、用新配置发出。
	if r := m.startReload(); r != nil {
		cmd = tea.Batch(cmd, r)
	}
	// 队列同理：不管本轮是正常结束、出错还是被取消，回到空闲就在这里发出下一条。
	if q := m.startQueued(); q != nil {
		cmd = tea.Batch(cmd, q)
	} else if next := m.startAutoTurn(); next != nil {
		cmd = tea.Batch(cmd, next)
	}
	m.syncSuggest() // 输入框内容可能变了（打字、粘贴、提交后清空），候选跟着变
	m.fit()
	return model, cmd
}

func (m *Model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
		m.layout()
		return m, nil

	case tea.KeyPressMsg:
		return m.onKey(msg)

	case tea.MouseWheelMsg:
		switch msg.Button {
		case tea.MouseWheelUp:
			return m, m.wheel(-wheelStep)
		case tea.MouseWheelDown:
			return m, m.wheel(wheelStep)
		}
		return m, nil

	case scrollTickMsg:
		if !m.scrolling || msg.gen != m.scrollGen {
			return m, nil
		}
		return m, m.scrollStep()

	case tea.MouseClickMsg:
		if m.popup != nil { // 弹窗打开时点别处不起作用，免得误触下面的内容
			if msg.Button == tea.MouseLeft {
				return m, m.popupClick(msg.X, msg.Y)
			}
			return m, nil
		}
		m.onMouseClick(msg)
		return m, nil

	case tea.MouseMotionMsg:
		m.onMouseMotion(msg)
		return m, nil

	case tea.MouseReleaseMsg:
		return m, m.onMouseRelease()

	case copiedMsg:
		m.onCopied(msg)
		return m, nil

	case tea.PasteMsg:
		if p := m.memoryPick; p != nil {
			if p.editor != nil && m.popup == nil && m.ask == nil {
				*p.editor, _ = p.editor.Update(msg)
			}
			return m, nil
		}
		if m.popup != nil || m.pluginPick != nil || m.cronPick != nil || m.pasteIntoBrowser(msg.Content) || m.pasteIntoSkills(msg.Content) {
			return m, nil
		}
		// 剪贴板里只有图片时，有的终端拦下 Ctrl+V 后送来一次空粘贴：这时去读剪贴板里的图片。
		if msg.Content == "" && m.opts.ClipboardImage != nil {
			return m, m.clipboardCmd(false)
		}
		// 粘贴的内容里带现有图片路径时，图片在后台读好后附加、输入框里只留 [文件名]，和对话区一致。
		if len(media.FindImagePaths(msg.Content)) > 0 {
			return m, m.pasteCmd(msg.Content)
		}

	case tea.MouseMsg:
		// 其他鼠标事件（右键、中键等）不处理，也不转给输入框（否则会触发它自己的选区逻辑）。
		return m, nil

	case eventMsg:
		if msg.turn != m.turn { // 上一轮遗留的消息
			return m, nil
		}
		m.onEvent(msg.ev)
		m.refresh()
		return m, waitEvent(msg.turn, m.events)

	case resumeDoneMsg:
		m.onResumed(msg)
		m.refresh()
		return m, nil

	case gitMsg:
		m.git = msg.info
		return m, m.gitCmd(gitInterval)

	case resourceMsg:
		m.res = msg.res
		return m, m.resourceCmd(time.Second) // 约定下一次采样；View 会随这次 Update 重绘，耗时因此每秒刷新

	case compactDoneMsg:
		m.onCompactDone(msg)
		m.refresh()
		return m, nil

	case titleDoneMsg:
		m.onTitleDone(msg)
		m.refresh()
		return m, nil

	case tidyDoneMsg:
		m.onTidyDone(msg)
		m.refresh()
		return m, nil

	case sessionsLoadedMsg:
		m.onSessionsLoaded(msg)
		return m, nil

	case treeLoadedMsg:
		m.onTreeLoaded(msg)
		m.refresh()
		return m, nil
	case planLoadedMsg:
		cmd := m.onPlanLoaded(msg)
		m.refresh()
		return m, cmd
	case serveDoneMsg:
		if msg.err != nil {
			m.add(&entry{kind: kindError, text: msg.err.Error()})
		} else {
			m.add(&entry{kind: kindNotice, text: msg.report})
		}
		m.refresh()
		return m, nil
	case cronMsg:
		m.onCron(msg)
		m.refresh()
		return m, nil

	case sessionOpDoneMsg:
		return m, m.onSessionOp(msg)

	case switchDoneMsg:
		m.onSwitched(msg)
		m.refresh()
		return m, nil

	case updateNoticeMsg:
		// 启动检查只在有新版本时给一句话；没结果就什么都不做。
		if msg.text != "" {
			m.add(&entry{kind: kindNotice, text: msg.text})
			m.refresh()
		}
		return m, nil

	case updateDoneMsg:
		m.onUpdated(msg)
		m.refresh()
		return m, nil

	case installDoneMsg:
		m.onInstalled(msg)
		m.refresh()
		return m, nil

	case mcpDoneMsg:
		m.onMCPDone(msg)
		m.refresh()
		return m, nil

	case memoryDoneMsg:
		m.onMemoryDone(msg)
		return m, nil
	case pluginDoneMsg:
		m.switching = false
		if msg.err == nil {
			m.mcpDone = m.opts.ApplyMCP != nil
		}
		m.pluginPick.busy = ""
		m.pluginPick.note.fromErr(msg.notice, msg.err)
		m.refresh()
		return m, nil
	case skillDoneMsg:
		m.onSkillDone(msg)
		m.refresh()
		return m, nil

	case toolDoneMsg:
		m.onToolDone(msg)
		m.refresh()
		return m, nil

	case mcpReadyMsg:
		m.mcpDone = m.opts.ApplyMCP != nil
		return m, nil

	case mcpChangedMsg:
		// 只置标记：真正的重建在 Update 末尾的空闲检查里做，生成中不会换掉工具。
		m.mcpDone = m.opts.ApplyMCP != nil
		return m, m.mcpChangedCmd()

	case modelsTickMsg:
		if msg.changed {
			m.reloadDue = true // 同上，只置标记
		}
		return m, m.modelsWatchCmd()

	case modelsReloadedMsg:
		m.onModelsReloaded(msg)
		m.refresh()
		return m, nil

	case imageMsg:
		m.onImages(msg)
		m.refresh()
		return m, nil

	case askMsg:
		m.onAsk(msg.a)
		return m, m.askCmd()

	case turnClosedMsg:
		if msg.turn != m.turn {
			return m, nil
		}
		if m.running { // 通道关了却没收到 TurnFinished，不能让界面一直停在“生成中”
			m.add(&entry{kind: kindError, text: "本轮意外结束，没有收到完成信号。"})
			m.finishTurn("")
			m.refresh()
		}
		return m, nil

	case spinner.TickMsg:
		if !m.running && !m.compacting && m.chore == nil { // 停止转发即停止动画，不会残留空转的定时器
			return m, nil
		}
		var cmd tea.Cmd
		m.sp, cmd = m.sp.Update(msg)
		return m, cmd
	}

	var cmd tea.Cmd
	if p := m.memoryPick; p != nil && p.editor != nil {
		*p.editor, cmd = p.editor.Update(msg)
		return m, cmd
	}
	m.in, cmd = m.in.Update(msg)
	return m, cmd
}

func (m *Model) onKey(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.askKey(k) { // 服务端请求输入时优先接管，否则 MCP 调用会一直等不到回答
		m.refresh()
		return m, nil
	}
	if handled, cmd := m.popupKey(k); handled { // 弹窗打开时下面的面板收不到按键
		m.refresh()
		return m, cmd
	}
	if handled, cmd := m.pickerKey(k); handled { // 选择器打开时接管全部按键
		m.refresh()
		return m, cmd
	}
	if m.effortKey(k) { // 档位条同上
		m.refresh()
		return m, nil
	}
	if m.contextKey(k) { // 占用面板：任意键关闭
		m.refresh()
		return m, nil
	}
	if handled, cmd := m.sessionKey(k); handled { // 会话浏览器同上
		m.refresh()
		return m, cmd
	}
	if handled, cmd := m.mcpKey(k); handled { // MCP 面板同上
		m.refresh()
		return m, cmd
	}
	if m.memoryPick != nil {
		cmd := m.memoryKey(k)
		m.refresh()
		return m, cmd
	}
	if m.pluginPick != nil {
		cmd := m.pluginKey(k)
		m.refresh()
		return m, cmd
	}
	if handled, cmd := m.skillKey(k); handled { // 技能面板同上
		m.refresh()
		return m, cmd
	}
	if handled, cmd := m.toolKey(k); handled { // 工具面板同上
		m.refresh()
		return m, cmd
	}
	if handled, cmd := m.treeKey(k); handled { // 会话树面板同上
		m.refresh()
		return m, cmd
	}
	if m.cronPick != nil {
		cmd := m.cronKey(k.String())
		m.refresh()
		return m, cmd
	}
	if handled, model, cmd := m.suggestKey(k); handled { // 有命令候选时，Tab ↑↓ Enter Esc 归它
		return model, cmd
	}
	m.status, m.statusOK = "", false
	m.clearSel() // 内容已经在选中时复制过了；继续操作就让高亮消失
	switch k.String() {
	case "ctrl+c", "esc":
		if m.auto != nil && (m.auto.running || !m.busy()) {
			m.stopAuto()
			m.refresh()
			return m, nil
		}
		if m.running || m.compacting || m.chore != nil {
			m.cancel()
			m.status = "正在取消…"
			return m, nil
		}
		if k.String() == "ctrl+c" {
			return m, tea.Quit
		}
		return m, nil
	case "ctrl+d":
		return m, tea.Quit
	case "alt+up":
		if len(m.outbox) > 0 && m.in.Value() == "" && len(m.pending) == 0 {
			if m.queue.undo() {
				i := len(m.outbox) - 1
				d := m.outbox[i]
				m.outbox = slices.Delete(m.outbox, i, i+1)
				m.in.SetValue(d.raw)
				m.pending = d.pending
			}
			return m, nil
		}
	case "ctrl+v", "alt+v":
		// Windows Terminal 等会把 Ctrl+V 拦下来做文字粘贴，所以另给 Alt+V。
		if m.opts.ClipboardImage != nil {
			return m, m.clipboardCmd(k.String() == "ctrl+v")
		}
	case "enter":
		return m.submit()
	}
	if m.scrollKey(k.String()) {
		return m, nil
	}
	var cmd tea.Cmd
	m.in, cmd = m.in.Update(k)
	return m, cmd
}

func (m *Model) submit() (tea.Model, tea.Cmd) {
	text := strings.TrimSpace(m.in.Value())
	if text == "" {
		return m, nil
	}
	if handled, cmd := m.slash(text); handled {
		m.in.Reset()
		m.refresh()
		return m, cmd
	}
	return m, m.sendMessage(text)
}

func (m *Model) sendMessage(text string) tea.Cmd {
	switch {
	case m.running && m.plan != nil:
		m.status = "正在修订计划，请等本轮结束或按 Esc 取消，输入已保留"
		return nil
	case m.resuming:
		m.status = "正在恢复会话，请稍候"
		return nil
	case m.switching:
		m.status = "正在切换模型，请稍候"
		return nil
	case m.compacting:
		m.status = "正在压缩上下文，请稍候，或按 Esc 取消"
		return nil
	case m.chore != nil:
		m.status = "正在" + m.chore.name + "，请稍候，或按 Esc 取消"
		return nil
	case m.opts.Disabled != "":
		m.status = "无法发送：" + firstLine(m.opts.Disabled)
		return nil
	}
	m.in.Reset()
	// 输入框里的 [文件名] 是粘贴时换上的显示形式，发出去要恢复成用户粘贴的原始路径。
	raw := text
	text, pending := expandPasted(text, m.pending)
	// 消息里直接写图片路径（贴一条截图路径、从资源管理器拖进来）也要当图片发出去，
	// 否则模型只看到一段路径文字，只能自己猜或去找 OCR。
	in, _, skipped := media.AutoAttach(agent.Input{Text: text, Images: pending})
	// 手动触发技能：/技能名 [任务]。名字对不上任何技能时按普通提问处理，
	// 这样 "/etc/hosts 是什么" 这类输入不会被打断。
	invocation, skillName, skillErr := m.skillInvocation(text)
	if skillErr != nil {
		// 技能存在但用不了（已停用、读不出正文）：说明原因，不发起这一轮。
		m.add(&entry{kind: kindNotice, text: skillErr.Error()})
		m.refresh()
		return nil
	}
	if invocation != "" {
		in.Text = invocation
	}
	var notes []string
	m.pending = nil
	e := &entry{kind: kindUser, text: text, images: imageListMarks(in.Images)}
	if skillName != "" {
		notes = append(notes, "已手动触发技能 "+skillName)
	} else if strings.HasPrefix(text, "/") {
		name, _, _ := strings.Cut(text[1:], " ")
		for _, p := range m.opts.Info.Plugins {
			if slices.Contains(p.Prompts, name) {
				notes = append(notes, "已使用插件提示词 "+name)
				break
			}
		}
	}
	if len(skipped) > 0 {
		notes = append(notes, "有图片没能附加：\n  "+strings.Join(skipped, "\n  "))
	}
	if m.running {
		m.outbox = append(m.outbox, queuedDraft{raw: raw, pending: pending, entry: e, notes: notes})
		m.queue.push(in)
		return nil
	}
	m.add(e)
	for _, n := range notes {
		m.add(&entry{kind: kindNotice, text: n})
	}
	if len(in.Images) > 0 && !m.opts.Info.Vision {
		m.status = "当前模型没有标注 vision，图片会被省略（models.jsonc 里加 \"vision\": true 才不会）"
	}
	m.running, m.follow = true, true
	m.refresh()
	return m.startTurn(in)
}

// 撤回时用原始输入，不能把展开的技能正文或图片路径塞回输入框。
type queuedDraft struct {
	raw     string
	pending []agent.Image
	entry   *entry
	notes   []string
}

// 界面可追加、撤回；内核在工具结束后并发取走，按同一顺序发出 UserQueued。
type inputQueue struct {
	mu    sync.Mutex
	items []agent.Input
}

func (q *inputQueue) push(in agent.Input) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.items = append(q.items, in)
}

// take 取走全部，供 Input.Queued 使用。
func (q *inputQueue) take() []agent.Input {
	q.mu.Lock()
	defer q.mu.Unlock()
	out := q.items
	q.items = nil
	return out
}

// 取走与撤回互斥，不能撤回已经交给内核、但界面尚未收到事件的消息。
func (q *inputQueue) undo() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.items) == 0 {
		return false
	}
	q.items = slices.Delete(q.items, len(q.items)-1, len(q.items))
	return true
}

func (q *inputQueue) pop(n int) agent.Input {
	q.mu.Lock()
	defer q.mu.Unlock()
	in := q.items[0]
	q.items = slices.Delete(q.items, 0, n)
	return in
}

func (q *inputQueue) count() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.items)
}

func (q *inputQueue) clear() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.items = nil
}

// 只有实际送出才写进对话区，避免插在上一条回答或工具结果中间。
func (m *Model) showQueued(n int, midTurn bool) {
	d := m.outbox[0]
	m.outbox = slices.Delete(m.outbox, 0, n)
	d.entry.midTurn = midTurn
	m.add(d.entry)
	for _, note := range d.notes {
		m.add(&entry{kind: kindNotice, text: note})
	}
}

// startQueued 在本轮结束后发出队首那条。还在忙或队列为空时返回 nil。
// 排队内容是用户主动提交的，上一轮被取消也照发：取消的是那一轮的回答，不是这些提问。
func (m *Model) startQueued() tea.Cmd {
	if m.busy() || len(m.outbox) == 0 {
		return nil
	}
	// 仅在新开一轮时合并连续的纯文字，图片、技能和插件提示词保持各自的消息边界。
	var texts []string
	for _, d := range m.outbox {
		if len(d.entry.images) > 0 || len(d.notes) > 0 {
			break
		}
		texts = append(texts, d.entry.text)
	}
	n := max(1, len(texts))
	in := m.queue.pop(n)
	if n > 1 {
		in.Text = strings.Join(texts, "\n\n")
		m.outbox[0].entry.text = in.Text
	}
	m.showQueued(n, false)
	m.running, m.follow = true, true
	m.refresh()
	return m.startTurn(in)
}

// skillInvocation 把 "/技能名 任务" 展开成发给模型的提问，返回展开后的正文与技能名。
// 不是手动触发时返回空串与 nil；技能存在但已停用等真正的错误才返回 err。
func (m *Model) skillInvocation(text string) (invocation, name string, err error) {
	if m.opts.Skills == nil {
		return "", "", nil
	}
	cmd, task, _ := strings.Cut(text, " ")
	// 多行输入不当作触发：技能名后面跟一大段粘贴内容时，更可能是在提问。
	if !strings.HasPrefix(cmd, "/") || len(cmd) < 2 || strings.ContainsAny(text, "\r\n") {
		return "", "", nil
	}
	name = strings.TrimPrefix(cmd, "/")
	out, err := m.opts.Skills.Trigger(name, task)
	if errors.Is(err, ErrUnknownSkill) {
		return "", "", nil
	}
	if err != nil {
		return "", "", err
	}
	return out, name, nil
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}
