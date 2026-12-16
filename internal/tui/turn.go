package tui

import (
	"cmp"
	"context"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/shumengya/sprout/internal/agent"
	"github.com/shumengya/sprout/internal/agent/event"
)

// eventMsg 携带一个内核事件。turn 用来丢弃上一轮遗留的消息。
type eventMsg struct {
	turn int
	ev   event.Event
}

// turnClosedMsg 表示这一轮的事件通道已关闭（agent goroutine 已退出）。
type turnClosedMsg struct{ turn int }

// chanSink 把内核事件写进 channel。quit 关闭后不再阻塞，避免 TUI 退出时 agent goroutine 卡在发送上。
type chanSink struct {
	ch   chan<- event.Event
	quit <-chan struct{}
}

func (s chanSink) Emit(e event.Event) {
	select {
	case s.ch <- e:
	case <-s.quit:
	}
}

// startTurn 在 Update 里调用：这里只准备状态，不做 IO。
// agent 的实际启动放在返回的 Cmd 里，由 Bubble Tea 在 Update 之外执行。
func (m *Model) startTurn(in agent.Input) tea.Cmd {
	// 本轮进行中排队的消息由内核在每批工具执行完后来取，不必等整轮结束。
	plan := m.plan
	if plan == nil {
		in.Queued = m.queue.take
	} else {
		in.PlanID = plan.id
	}
	m.turn++
	turn := m.turn
	m.started = m.now()
	m.stats = turnStats{start: m.started}
	m.busyStart()
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	events := make(chan event.Event, 64)
	m.events = events
	finished := make(chan struct{})
	m.finished = finished
	runner, quit := m.opts.Runner, m.quit

	start := func() tea.Msg {
		go func() {
			defer close(finished)
			defer close(events)
			sink := chanSink{events, quit}
			// 兜底：内核自己会 recover，这里防的是 Runner 的其他实现。
			defer func() {
				if r := recover(); r != nil {
					sink.Emit(event.Error{Message: fmt.Sprintf("内部错误: %v", r)})
					sink.Emit(event.TurnFinished{Reason: event.ReasonError})
				}
			}()
			if plan != nil {
				plan.discuss(ctx, runner, in, sink)
			} else {
				_ = runner.Run(ctx, in, sink) // 失败已作为 Error 事件发出
			}
		}()
		return nil
	}
	return tea.Batch(start, waitEvent(turn, events), m.sp.Tick)
}

// waitEvent 阻塞等待下一个事件。每处理完一个事件要重新挂起一次。
func waitEvent(turn int, ch <-chan event.Event) tea.Cmd {
	return func() tea.Msg {
		e, ok := <-ch
		if !ok {
			return turnClosedMsg{turn}
		}
		return eventMsg{turn, e}
	}
}

// onEvent 把内核事件映射成 transcript 条目。
func (m *Model) onEvent(e event.Event) {
	// Usage 紧跟在同一次调用的 MessageCompleted 之后；中间隔了别的事件就不再属于那次调用。
	pending := m.usageThink
	m.usageThink = nil

	// 退避结束后的任何事件（输出、工具、报错、本轮结束）都说明这次重试已经有了结果。
	if _, ok := e.(event.Retrying); !ok {
		m.retrying = nil
	}

	// 模型又开始输出、又发起工具调用或接到了新消息，就不再是“只等后台任务”。
	switch e.(type) {
	case event.ReasoningDelta, event.MessageDelta, event.ToolRequested, event.UserQueued, event.BackgroundFinished:
		m.awaitingBg = false
	}

	// 还没开始输出时，最后收到的那个事件（本轮开始、上一批工具结束、排队消息送达）之后紧跟着就是模型请求。
	// MessageCompleted 是这次请求的结果：只有工具调用的回应没有增量，它一来就到这里。
	if m.genStart.IsZero() {
		switch e.(type) {
		case event.ReasoningDelta, event.MessageDelta, event.MessageCompleted:
		default:
			m.callStart = m.now()
		}
	}

	switch e := e.(type) {
	case event.ReasoningDelta:
		m.markGen()
		if m.think == nil {
			m.think = m.add(&entry{kind: kindThink, live: true, open: m.showThink, thinkStart: m.now()})
			m.callThink = m.think
			m.thinkShown = true
		}
		m.think.text += e.Text
		m.think.touch()
	case event.MessageDelta:
		m.markGen()
		m.endThink()
		if m.cur == nil {
			m.cur = m.add(&entry{kind: kindAssistant})
		}
		m.cur.text += e.Text
		m.cur.touch()
	case event.MessageCompleted:
		if a := m.auto; a != nil && a.running {
			// 只认最后一次模型回答的独立末行，不从流式片段、工具结果或中间步骤推断完成。
			text := strings.TrimSpace(e.Content)
			a.lastLine = strings.TrimSpace(text[strings.LastIndexByte(text, '\n')+1:])
		}
		m.endCall()
		m.awaitingBg = len(e.ToolCalls) == 0
		m.endThink()
		// 没收到增量（非流式服务）时，用完整内容补上思维链和正文。
		// thinkShown 记录本次模型调用是否已经流式展示过思维链：MessageDelta 会提前结束 m.think，
		// 所以不能靠 m.think 是否为空来判断，否则流式过的思维链会在这里被重复补一次。
		if !m.thinkShown && e.Reasoning != "" {
			m.callThink = m.add(&entry{kind: kindThink, text: e.Reasoning, open: m.showThink})
		}
		if m.callThink != nil {
			m.callThink.thinkEst = e.ReasoningTokensEst
			m.callThink.touch()
		}
		m.thinkShown = false
		m.usageThink, m.callThink = m.callThink, nil
		if m.cur == nil && e.Content != "" {
			m.add(&entry{kind: kindAssistant, text: e.Content})
		}
		m.cur = nil
	case event.ToolRequested:
		m.endThink()
		m.cur = nil
		m.tools[e.Call.ID] = m.add(&entry{
			kind: kindTool, name: e.Call.Name, command: commandOf(e.Call.Name, e.Call.Arguments), running: true,
			skill: m.skillFor(e.Call.Arguments),
		})
	case event.ToolFinished:
		t := m.tools[e.ID]
		if t == nil { // 被取消而没来得及执行的调用没有 ToolRequested
			t = m.add(&entry{kind: kindTool, name: e.Name})
			m.tools[e.ID] = t
		}
		t.running, t.bg, t.fin = false, e.Background, e
		if t.command == "" {
			t.command = e.Command
		}
		t.touch()
	case event.BackgroundFinished:
		m.onBackgroundFinished(e)
	case event.Usage:
		m.addUsage(e)
		if pending != nil && e.ReasoningTokens > 0 {
			pending.thinkTokens = e.ReasoningTokens
			pending.touch()
		}
	case event.Compacted:
		m.add(&entry{kind: kindNotice, text: describeCompacted(e)})
		if e.Err == "" { // 失败时历史没动，上下文占用还是原来的
			m.ctxTokens = e.TokensAfter
			m.compactions++
		}
	case event.Retrying:
		// 重试是暂时状态，不写进对话区：活动行用黄色倒计时，状态栏写“重试中”。
		// 重试成功后的输出、或最终失败的红色报错，才是对话的一部分。
		m.retrying = &retryState{attempt: e.Attempt, max: e.Max, reason: e.Reason, at: m.now().Add(e.Delay)}
		m.callStart = m.now().Add(e.Delay) // 退避结束才重新发请求
	case event.Interrupted:
		m.endThink()
		// 正文已经流式显示过（Partial），这里只补一行说明，别把同一段话再打一遍。
		// 一个字都没收到时，把写进历史的那条消息显示出来，用户能看到模型答应了什么。
		if !e.Partial && e.Content != "" {
			m.interrupted = true
			m.add(&entry{kind: kindAssistant, text: e.Content})
		} else if note := interruptNote(e.Content); note != "" {
			m.interrupted = true
			m.add(&entry{kind: kindNotice, text: note})
		}
		m.cur = nil
	case event.Error:
		m.add(&entry{kind: kindError, text: e.Message})
	case event.UserQueued:
		m.onQueuedSent()
	case event.Subagent:
		m.onSubagent(e)
	case event.TurnFinished:
		m.finishTurn(e.Reason)
	}
}

// onBackgroundFinished 处理一个后台调用的结束：卡片换成真正的结果，并在对话区末尾补一行说明。
// 卡片可能早已滚出屏幕，没有这一行用户不知道模型接下来的回答是因为什么。
func (m *Model) onBackgroundFinished(e event.BackgroundFinished) {
	r := e.Result
	t := m.tools[r.ID]
	if t == nil { // 记录不完整时找不到占位卡片，补一张
		t = m.add(&entry{kind: kindTool, name: r.Name, command: r.Command})
		m.tools[r.ID] = t
	}
	t.running, t.bg, t.fin = false, false, r
	t.touch()
	what := r.Name
	if t.command != "" {
		what += "(" + strings.Join(strings.Fields(t.command), " ") + ")"
	}
	m.add(&entry{kind: kindNotice, text: "后台任务已结束：" + ansi.Truncate(what, 80, "…") + " · " + ansi.Strip(t.statusLine())})
}

// onQueuedSent 处理内核接走了一条排队消息：把最早那条“排队中”的条目换回正常样式，
// 并挪到对话区末尾。它是在提交那一刻加进对话区的，后面可能已经跟了几个工具卡片；
// 挪到这里，显示顺序才和模型实际看到的顺序一致。
func (m *Model) onQueuedSent() {
	e := m.unqueueFirst()
	if e == nil {
		return
	}
	e.midTurn = true
	for i, x := range m.entries {
		if x == e {
			m.entries = append(m.entries[:i], m.entries[i+1:]...)
			break
		}
	}
	m.entries = append(m.entries, e)
	// 提交时写的“已排队”提示要跟着改：它只在按键或本轮结束时才清掉，留着会让人以为消息一直没发出去。
	waiting := 0
	for _, x := range m.entries {
		if x.queued {
			waiting++
		}
	}
	if waiting > 0 {
		m.status, m.statusOK = fmt.Sprintf("已送达 1 条排队消息，还有 %d 条等待", waiting), false
	} else {
		m.status, m.statusOK = "排队消息已送达模型", true
	}
}

// addUsage 把一次模型调用的用量记进状态栏和本轮的统计。
// 上下文占用取最近一次请求的输入：它就是下一次请求大致要带的历史长度；服务端没报告时保持原值。
// 优先用内核认定的值（ContextTokens）：有的网关报的是整轮累计，原样显示会远超实际；旧会话没有它，退回 InputTokens。
func (m *Model) addUsage(e event.Usage) {
	m.countUsage(e)
	m.stats.add(e)
	if ctx := cmp.Or(e.ContextTokens, e.InputTokens); ctx > 0 {
		m.ctxTokens = ctx
	}
	m.updateSpeed(e.OutputTokens)
}

// countUsage 只累计用量与花费。子代理的用量走这里：它要算钱，但不是主对话的上下文占用，也不参与输出速度。
// 服务端报告的输入 token 含缓存读写，“输入”一项只算没命中缓存的部分，和“缓存”加起来才是全部输入。
// 子代理换了模型时仍按主模型的单价折算（界面只知道当前模型的价格）。
func (m *Model) countUsage(e event.Usage) {
	input := max(e.InputTokens-e.CacheReadTokens-e.CacheWriteTokens, 0)
	m.cost.add(m.opts.Info.Price, input, e.OutputTokens, e.CacheReadTokens, e.CacheWriteTokens)
	m.usage.Input += input
	m.usage.Output += e.OutputTokens
	m.usage.CacheRead += e.CacheReadTokens
	m.usage.CacheWrite += e.CacheWriteTokens
}

// markGen 记下本次模型调用第一次收到输出的时刻，输出速度从这里起算；本轮的首字延迟也在这里记。
// 一次调用只记一次：多个增量先后到达时，算第一个。
func (m *Model) markGen() {
	if m.genStart.IsZero() {
		m.genStart = m.now()
		m.stats.markFirst(m.genStart)
	}
}

// burstSpeed 是认定“假流式”的门槛（token/s）。有的网关攒完整段回答才把增量一次性吐出来，
// 首个增量到完成只有几十毫秒，按它算出来是上万 token/s；现实里最快的推理服务约 3000 token/s。
const burstSpeed = 5000

// endCall 在一次模型调用完成时记下它花的时间，留给 updateSpeed 算速度。
func (m *Model) endCall() {
	end := m.now()
	if m.streamed = !m.genStart.IsZero(); m.streamed {
		m.pendGen += end.Sub(m.genStart)
	}
	if !m.callStart.IsZero() {
		m.pendWhole += end.Sub(m.callStart)
	}
	m.genStart = time.Time{}
}

// updateSpeed 用服务端报告的输出 token 数除以生成时间（从首个增量到消息完成），得到输出速度。
//
// 有两种网关不能照这样算：
//   - 增量是一次性吐出来的（见 burstSpeed）：生成其实发生在等待里，改除以从请求发出到消息完成的时间。
//   - 工具调用那几次报告输出 0 token，等最后一次才报整轮的累计值（把一个 agent 包成模型接口的网关）：
//     没报告输出的调用先把时间记着，和后面报告了输出的那次合在一起算，否则整轮的输出只除以最后一次的时间。
//
// 报告了输出的这次调用没收到过增量（非流式服务）时保持上一次的值，不编造数字。
func (m *Model) updateSpeed(output int) {
	if output <= 0 {
		return
	}
	d, whole := m.pendGen, m.pendWhole
	m.pendGen, m.pendWhole = 0, 0
	if !m.streamed {
		return
	}
	if float64(output) > burstSpeed*d.Seconds() {
		d = whole
	}
	if d > 0 {
		m.speed = float64(output) / d.Seconds()
		m.stats.genTokens += output
		m.stats.genDur += d
	}
}

// resetSpeed 在新会话、恢复会话时清掉输出速度；重放历史事件时时钟几乎不走，算出来的速度没有意义。
func (m *Model) resetSpeed() {
	m.speed, m.compactions = 0, 0
	m.genStart, m.pendGen, m.pendWhole = time.Time{}, 0, 0
}

// endThink 结束当前的思维链条目：从“流式预览”变成一行摘要，并记下思考耗时。
func (m *Model) endThink() {
	if m.think == nil {
		return
	}
	if !m.think.thinkStart.IsZero() {
		m.think.thinkDur = m.now().Sub(m.think.thinkStart)
	}
	m.think.live = false
	m.think.touch()
	m.think = nil
}

// finishTurn 收尾一轮。排队中的下一条由 Update 末尾统一发出，这里只管把本轮状态清干净。
func (m *Model) finishTurn(reason string) {
	// 一轮结束，“正在取消…”这类针对本轮的临时提示也该消失。
	m.busyStop()
	m.endThink()
	m.thinkShown = false
	m.callThink, m.usageThink = nil, nil
	m.genStart, m.pendGen, m.pendWhole = time.Time{}, 0, 0 // 中断或出错的调用没有 Usage，不能把起点和没算完的时间留给下一轮
	m.running, m.cur, m.status = false, nil, ""
	// 轮次异常结束时（通道提前关闭等）可能还有工具卡片停在“运行中…”，不能让它一直转下去。
	for _, e := range m.entries {
		if e.kind == kindTool && (e.running || e.bg) {
			e.running, e.bg, e.fin.Cancelled, e.fin.Err = false, false, true, "已取消"
			e.touch()
		}
	}
	m.awaitingBg = false
	if m.cancel != nil {
		m.cancel() // 释放 context
		m.cancel = nil
	}
	switch reason {
	case event.ReasonCancelled:
		// interrupted 事件已经说明了原因，不再重复一条“已取消本轮对话”。
		if !m.interrupted {
			m.add(&entry{kind: kindNotice, text: "已取消本轮对话。"})
		}
	case event.ReasonLength:
		m.add(&entry{kind: kindNotice, text: "模型输出被长度上限截断，回答可能不完整。"})
	}
	m.interrupted = false
	if line := m.stats.line(m.now()); line != "" {
		m.add(&entry{kind: kindStats, text: line})
	}
	m.stats = turnStats{} // 恢复会话重放时没有 startTurn，靠这里把各轮分开
	m.finishAutoTurn(reason)
	if p := m.plan; p != nil && reason == event.ReasonStop && p.reviewed != "" {
		m.add(&entry{kind: kindNotice, text: "计划已保存：" + p.path})
		if !m.panelOpen() && m.in.Value() == "" {
			m.confirmPlan()
		}
	}
}

// interruptNote 从写进历史的中断消息里取出方括号那句说明，用于单独显示。
// 消息形如「半截正文\n\n[对话中断：用户取消]」；没有说明时返回空串。
func interruptNote(content string) string {
	if i := strings.LastIndex(content, "\n\n[对话中断："); i >= 0 {
		return content[i+2:]
	}
	if strings.HasPrefix(content, "[对话中断：") {
		return content
	}
	return ""
}
