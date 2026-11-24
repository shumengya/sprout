package agent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/shumengya/sprout/internal/agent/event"
)

const summarySystemPrompt = `你是对话摘要助手。把给出的对话压缩成一份摘要，供另一个 AI 助手接着工作。
必须保留：用户的目标和要求、已经完成的工作与结论、重要的文件路径 / 命令 / 数值 / 报错信息、尚未完成的事项和下一步。
省略寒暄和重复内容。用要点列表，不超过 800 字。
只输出摘要本身，不要任何开场白。`

// mergeSummarySystemPrompt 用于把两层相邻的旧摘要合并成一层。
const mergeSummarySystemPrompt = `你是对话摘要助手。下面按时间顺序给出两段对话摘要，较早的在前。把它们合并成一份更精简的摘要，供另一个 AI 助手接着工作。
必须保留：用户的目标和要求、已经完成的工作与结论、重要的文件路径 / 命令 / 数值 / 报错信息、尚未完成的事项和下一步。
两段内容有冲突时以较晚的为准；已经被后来推翻或完成的细节可以省略。用要点列表，不超过 800 字。
只输出合并后的摘要本身，不要任何开场白。`

// maxSummaryLayers 是摘要最多保留的层数。每次压缩只把新切掉的那段总结成新的一层追加在后面，
// 不重新消化旧摘要；超过这个层数时把最旧的两层合并成一层。最近的几段因此保持详细，越旧的被压得越狠，
// 而不是每次都把整份摘要重写一遍、一层层失真。
const maxSummaryLayers = 3

// summaryLayerSep 分隔摘要的各层。摘要对外始终是一个字符串（会话记录和 Restore 都按字符串存取），
// 层次靠这段分隔文字表达，它同时告诉模型后面的内容更晚。没有它的摘要（旧会话）就是单层。
const summaryLayerSep = "\n\n（以上是较早的对话摘要，以下是之后的对话摘要）\n\n"

// splitSummary 把摘要拆成各层，从旧到新。
func splitSummary(s string) []string {
	var layers []string
	for _, p := range strings.Split(s, summaryLayerSep) {
		if p = strings.TrimSpace(p); p != "" {
			layers = append(layers, p)
		}
	}
	return layers
}

func joinSummary(layers []string) string { return strings.Join(layers, summaryLayerSep) }

// maxFocusRunes 限制手动压缩时用户说明的长度：它会进系统提示词，太长既浪费上下文也没有意义。
const maxFocusRunes = 500

// ErrNothingToCompact 表示没有对话可压缩（历史是空的）。
var ErrNothingToCompact = errors.New("还没有可压缩的对话")

// ErrOnlyLastTurn 表示要求保留最近一轮时，历史里只有这一轮，它之前没有可压缩的对话。
var ErrOnlyLastTurn = errors.New("只有最近一轮对话，保留它之后没有可压缩的内容")

// CompactOptions 是手动压缩的选项。
type CompactOptions struct {
	// Focus 非空时作为对摘要的额外要求（如“保留所有文件路径”）。
	Focus string
	// KeepLast 为 true 时保留最近一轮（最后一条用户消息及之后的全部消息）原文，只把它之前的对话换成摘要。
	KeepLast bool
}

// Compact 由用户主动触发：把当前对话总结成摘要，之后的请求只带摘要和新消息。
// 默认不保留最近一轮原文——用户要的就是“把前面的都收起来”，摘要提示词本身会要求写明未完成的事项和下一步，
// 接着聊不会断；opts.KeepLast 为 true 时保留最近一轮，只摘要它之前的部分，适合最后一轮的细节还要接着用的时候。
//
// 事件（Compacted，Manual 为 true，Dropped 是被摘要替代的消息条数）发给 sink 和 Config.Recorder，
// 会话落盘后恢复得到同样的结果。
//
// 它会等当前的 Run 结束再执行（同一把锁），调用方应当在空闲时调用。历史为空返回 ErrNothingToCompact，
// 要保留最近一轮而之前没有对话时返回 ErrOnlyLastTurn，两者都不调用模型；
// 被取消返回 ctx.Err()，历史和摘要保持原样且不发事件；摘要失败发一个带 Err 的事件并返回该错误，同样不动历史。
func (a *Agent) Compact(ctx context.Context, opts CompactOptions, sink event.Sink) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.history) == 0 {
		return ErrNothingToCompact
	}
	cut := len(a.history)
	if opts.KeepLast {
		if cut = lastUserIndex(a.history); cut <= 0 {
			return ErrOnlyLastTurn
		}
	}
	t := &turn{a: a, ctx: ctx, out: event.Multi(sink, a.cfg.Recorder)}
	before := a.requestTokens()

	text, err := t.foldSummary(a.history[:cut], opts.Focus)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		t.out.Emit(event.Compacted{Mode: event.CompactSummary, TokensBefore: before, TokensAfter: before, Err: err.Error(), Manual: true})
		a.log.Warn("manual compact failed", "error", err.Error())
		return err
	}
	a.summary = text
	// 与会话重放的规则一致：丢掉前 cut 条，留下的消息前面换成了摘要，思考块对不上前缀了。
	// 不保留时 cut 就是全部历史，结果为 nil（重放同样得到 nil）。
	a.history = append([]Message(nil), a.history[cut:]...)
	DropNative(a.history)
	a.resetCalibration()
	t.out.Emit(event.Compacted{
		Mode: event.CompactSummary, TokensBefore: before, TokensAfter: a.requestTokens(), Dropped: cut, Summary: text, Manual: true,
	})
	return nil
}

// lastUserIndex 返回最后一条用户消息的下标，也就是最近一轮的起点；没有用户消息时返回 -1。
func lastUserIndex(history []Message) int {
	for i := len(history) - 1; i >= 0; i-- {
		if history[i].Role == RoleUser {
			return i
		}
	}
	return -1
}

// minSummaryOutput 是摘要请求的输出上限下限。思考模式模型的推理 token 也计入输出上限，
// 用户为对话设置的 maxOutput 偏小时（真实测试里 600 就被截断了），摘要会在写完前被截断而失败。
const minSummaryOutput = 4000

// summaryMaxOutput 返回摘要请求的输出上限：未设置（0）时保持不发该参数，已设置则至少 minSummaryOutput。
func summaryMaxOutput(configured int) int {
	if configured <= 0 {
		return 0
	}
	return max(configured, minSummaryOutput)
}

func (a *Agent) resetCalibration() { a.calibTokens, a.calibLen = 0, 0 }

// maxCalibRatio：服务端报告的输入 token 超过纯估算的这个倍数时，不拿它校准。
// 估算整体偏高（正常服务端的真实值约为估算的 0.9 倍），单次请求的真实输入不会到估算的两倍。
// 有的网关在一轮里中间几次调用不报用量、最后一次报整轮累计（真实会话里是单次请求估算的 2.8～7.4 倍），
// 拿它校准会把几万 token 的上下文当成接近窗口，白白裁掉工具输出、把前面的对话压成摘要。
// 偏低不设限：图片的估算对部分厂商偏高很多，真实值偏低是正常的；真的低估到超长时服务端会报错，走被动压缩。
const maxCalibRatio = 2

// calibrate 用服务端报告的本次请求输入 token 校准估算，此时历史还不含本次的 assistant 消息。
// input <= 0（没报告）或明显不是单次请求的用量时复位，退回纯估算。
func (a *Agent) calibrate(input int) {
	a.resetCalibration()
	if input <= 0 {
		return
	}
	if est := a.estimateRequest(); input > est*maxCalibRatio {
		a.log.Warn("ignoring implausible input token usage", "reported", input, "estimated", est)
		return
	}
	a.calibTokens, a.calibLen = input, len(a.history)
}

// estimateRequest 是不借助服务端用量、纯靠估算得到的下一次请求输入 token。
func (a *Agent) estimateRequest() int {
	return estimateText(a.cfg.System) + estimateText(a.summary) + a.specTokens + estimateMessages(a.history)
}

// requestTokens 估算下一次请求的输入 token。
// 优先用上一次响应里服务端报告的真实用量，再加上此后新增消息的估算；没有真实用量时全部靠估算。
func (a *Agent) requestTokens() int {
	if a.calibLen > 0 && a.calibLen <= len(a.history) {
		return a.calibTokens + estimateMessages(a.history[a.calibLen:])
	}
	return a.estimateRequest()
}

// compact 在上下文接近窗口时压缩历史，返回历史是否被改动。force 表示服务端已经报告超长：
// 此时不再相信自己的估算，目标定为当前估算的一半。
//
// 先裁剪旧的工具输出（便宜，不丢对话），不够再把更早的对话总结成摘要。每一步都会发 Compacted 事件。
func (t *turn) compact(force bool) bool {
	a := t.a
	budget := contextBudget(a.cfg.ContextWindow, a.cfg.MaxOutputTokens)
	est := a.requestTokens()
	target := budget
	if force {
		target = est / 2
		if budget > 0 {
			target = min(target, budget)
		}
	}
	if target <= 0 || est <= target {
		return false
	}

	changed := false
	// 先裁剪旧工具输出（便宜，不丢对话）。从最旧的开始，估算降到目标的 pruneHeadroom 以下就停，
	// 不一次裁光：能多保留一些旧输出的原文，也让服务端的前缀缓存少失效一些。
	goal := int(float64(target) * pruneHeadroom)
	if n, _, savedCalibrated := pruneToward(a.history, keepRecentMsgs, est-goal, a.calibLen); n > 0 {
		// 校准值是服务端对 history[:calibLen] 报告的真实用量，被裁掉的那部分要从中扣掉；
		// 直接复位会退回纯估算，而纯估算整体偏高，会让紧接着的下一步又判定超限。
		if a.calibLen > 0 {
			if a.calibTokens > savedCalibrated {
				a.calibTokens -= savedCalibrated
			} else {
				a.resetCalibration()
			}
		}
		after := a.requestTokens()
		t.out.Emit(event.Compacted{Mode: event.CompactPrune, TokensBefore: est, TokensAfter: after, Dropped: n, PruneVersion: PruneVersion})
		changed, est = true, after
		if est <= target {
			return true
		}
	}
	if cut := a.cutPoint(target); cut > 0 {
		return t.summarizeAndCut(cut, est) || changed
	}
	return changed
}

// cutPoint 选择在哪条用户消息之前切开：切点之前的做摘要，之后的原样保留。
// 只在用户消息处切，所以不会拆开 assistant 的 tool_calls 和它对应的 tool 结果。
// 从最早的候选开始找第一个“保留部分装得进预算”的，尽量多留；都装不进就只保留最后一轮。返回 0 表示没法切。
func (a *Agent) cutPoint(target int) int {
	tailBudget := int(float64(target) * tailRatio)
	var users []int
	for i, m := range a.history {
		if i > 0 && m.Role == RoleUser {
			users = append(users, i)
		}
	}
	for _, i := range users {
		if estimateMessages(a.history[i:]) <= tailBudget {
			return i
		}
	}
	if len(users) == 0 {
		return 0
	}
	return users[len(users)-1]
}

func (t *turn) summarizeAndCut(cut, before int) bool {
	a := t.a
	text, err := t.foldSummary(a.history[:cut], "")
	if err != nil {
		if t.ctx.Err() != nil {
			return false // 被取消了，主循环会处理
		}
		// 摘要失败不能静默丢历史，也不该让用户这一轮白等：历史保持原样，提示一下，本轮继续。
		t.compactFailed = true
		t.out.Emit(event.Compacted{Mode: event.CompactSummary, TokensBefore: before, TokensAfter: before, Err: err.Error()})
		a.log.Warn("context summary failed", "error", err.Error())
		return false
	}
	a.summary = text
	a.history = slices.Clone(a.history[cut:])
	DropNative(a.history)       // 保留下来的轮次前面换成了摘要，它们的思考块已对不上前缀
	t.base = max(t.base-cut, 0) // 本轮开始前的历史长度随之缩短
	a.resetCalibration()
	t.out.Emit(event.Compacted{
		Mode: event.CompactSummary, TokensBefore: before, TokensAfter: a.requestTokens(), Dropped: cut, Summary: text,
	})
	return true
}

// foldSummary 把 head 总结成新的一层，追加到现有摘要后面，返回完整的新摘要。
// 超过 maxSummaryLayers 层时再把最旧的两层合并。合并失败不算压缩失败：新的一层已经有了，
// 只是摘要暂时多一层，下次压缩再试；但被取消时整体放弃，保持历史和摘要原样。
func (t *turn) foldSummary(head []Message, focus string) (string, error) {
	layer, err := t.summarize(head, focus)
	if err != nil {
		return "", err
	}
	layers := append(splitSummary(t.a.summary), layer)
	if len(layers) > maxSummaryLayers {
		merged, err := t.mergeSummaries(layers[0], layers[1])
		switch {
		case err == nil:
			layers = append([]string{merged}, layers[2:]...)
		case t.ctx.Err() != nil:
			return "", err
		default:
			t.a.log.Warn("summary merge failed", "error", err.Error())
		}
	}
	return joinSummary(layers), nil
}

// summarize 调用同一个模型把 head 压缩成一层摘要。不带工具，增量不外发，失败可退避重试。
// 只总结 head 本身，旧摘要不参与：旧的各层原样保留，不会被重写。
// focus 非空时是用户对这份摘要的额外要求（手动 /compact 带的说明），追加在系统提示词末尾。
func (t *turn) summarize(head []Message, focus string) (string, error) {
	a := t.a
	limit := max(a.cfg.ContextWindow/2, 4000)
	if a.cfg.ContextWindow <= 0 {
		limit = 60000
	}
	system := summarySystemPrompt
	if focus = strings.TrimSpace(focus); focus != "" {
		system += "\n\n用户对这份摘要的额外要求（优先满足，但不要因此丢掉上面必须保留的内容）：\n" + clip(focus, maxFocusRunes)
	}
	return t.askSummary(system, renderForSummary(head, limit))
}

// mergeSummaries 把相邻的两层旧摘要（older 在前）合并成一层。
func (t *turn) mergeSummaries(older, newer string) (string, error) {
	return t.askSummary(mergeSummarySystemPrompt, "## 较早的摘要\n"+older+"\n\n## 较晚的摘要\n"+newer)
}

// askSummary 发一次不带工具的摘要请求。被长度截断或返回空文本都算失败：半截摘要会让后续对话丢信息。
func (t *turn) askSummary(system, input string) (string, error) {
	a := t.a
	req := Request{
		Model: a.cfg.Model, System: system, MaxOutputTokens: summaryMaxOutput(a.cfg.MaxOutputTokens),
		MaxTokensParam: a.cfg.MaxTokensParam,
		Messages:       []Message{NewTextMessage(RoleUser, input)},
	}
	resp, err := t.retrying(func(func()) (Response, error) {
		return a.cfg.Provider.Stream(t.ctx, req, func(Chunk) error { return t.ctx.Err() })
	})
	if err != nil {
		return "", err
	}
	text := strings.TrimSpace(resp.Message.Text())
	switch {
	case t.ctx.Err() != nil:
		return "", t.ctx.Err()
	case resp.StopReason == StopLength:
		return "", errors.New("摘要被长度上限截断")
	case text == "":
		return "", errors.New("模型返回了空摘要")
	}
	return text, nil
}

// renderForSummary 把要摘要的消息渲染成纯文本。单条内容有长度上限；总量超过 limit 个字符时
// 保留最近的、丢弃更早的并注明，保证摘要请求本身不会超出窗口。
func renderForSummary(msgs []Message, limit int) string {
	lines := make([]string, 0, len(msgs))
	for _, m := range msgs {
		switch m.Role {
		case RoleUser:
			lines = append(lines, "用户: "+clip(m.Text(), 4000))
		case RoleAssistant:
			s := "助手: " + clip(m.Text(), 4000)
			for _, c := range m.ToolCalls {
				s += fmt.Sprintf("\n  [调用 %s] %s", c.Name, clip(c.Arguments, 500))
			}
			lines = append(lines, s)
		case RoleTool:
			lines = append(lines, "  [结果] "+clip(m.Text(), 1500))
		}
	}
	total, start := 0, len(lines)
	for i := len(lines) - 1; i >= 0; i-- {
		n := utf8.RuneCountInString(lines[i]) + 1
		if total+n > limit {
			break
		}
		total, start = total+n, i
	}
	var b strings.Builder
	b.WriteString("## 需要并入摘要的对话\n")
	if start > 0 {
		fmt.Fprintf(&b, "（更早的 %d 条消息因过长未纳入）\n", start)
	}
	b.WriteString(strings.Join(lines[start:], "\n"))
	return b.String()
}
