package agent

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/shumengya/sprout/internal/agent/event"
	"github.com/shumengya/sprout/internal/agent/tool"
)

// 初始思考参数随请求下发；SetThinking 在生成中调用，从下一次模型请求开始生效。
func TestThinkingFlowsIntoRequestsAndCanChangeMidTurn(t *testing.T) {
	var a *Agent
	p := &scripted{steps: []scriptStep{
		// 第一次请求进行中把档位调高：本次请求不受影响，工具执行后的下一次请求生效。
		{hook: func(context.Context) { a.SetThinking(Thinking{Level: "max", Effort: "max"}) },
			resp: Response{Message: Message{ToolCalls: []ToolCall{call("c1", "t", "{}")}}, StopReason: StopToolCalls}},
		say("好"),
	}}
	a = newAgentCfg(t, Config{Provider: p, Tools: registry(t, okTool("t", tool.Result{Command: "t"})), Retry: &RetryPolicy{},
		Thinking: Thinking{Level: "low", Effort: "low"}})

	if err := a.Run(context.Background(), Input{Text: "q"}, &collector{}); err != nil {
		t.Fatal(err)
	}
	if got := p.reqs[0].Thinking.Effort; got != "low" {
		t.Errorf("第一次请求 effort = %q", got)
	}
	if got := p.reqs[1].Thinking.Effort; got != "max" {
		t.Errorf("调整后的请求 effort = %q", got)
	}
	if a.Thinking().Level != "max" {
		t.Errorf("Thinking() = %+v", a.Thinking())
	}
}

// 上下文摘要是内部请求，不带思考参数：既省 token，也避免预算模式下的输出上限冲突。
func TestSummaryRequestHasNoThinking(t *testing.T) {
	p := &scripted{steps: []scriptStep{say("摘要"), say("最终回答")}}
	a := newAgentCfg(t, Config{Provider: p, ContextWindow: 800, Retry: &RetryPolicy{},
		Thinking: Thinking{Effort: "high", Extra: map[string]json.RawMessage{"x": json.RawMessage(`1`)}}})
	a.Restore(textTurns(8, 100), "")
	if err := a.Run(context.Background(), Input{Text: "新问题"}, &collector{}); err != nil {
		t.Fatal(err)
	}
	if len(p.reqs) != 2 || !isSummaryReq(p.reqs[0]) {
		t.Fatalf("应先发摘要请求: %d 次", len(p.reqs))
	}
	if th := p.reqs[0].Thinking; th.Active() || th.Extra != nil {
		t.Errorf("摘要请求带了思考参数: %+v", th)
	}
	if p.reqs[1].Thinking.Effort != "high" {
		t.Errorf("正式请求应带思考参数: %+v", p.reqs[1].Thinking)
	}
}

// provider 给出的原始内容进历史、进事件，换模型时随思维链一起清掉。
func TestNativeKeptInHistoryAndEvent(t *testing.T) {
	native := &Native{Protocol: "anthropic-messages", Model: "test-model", Data: json.RawMessage(`[{"type":"thinking"}]`)}
	p := &scripted{steps: []scriptStep{{resp: Response{
		Message: Message{Content: []Block{TextBlock("答")}, Reasoning: "想", Native: native}, StopReason: StopStop,
	}}}}
	a := newAgent(t, p, nil, nil)
	var c collector
	if err := a.Run(context.Background(), Input{Text: "q"}, &c); err != nil {
		t.Fatal(err)
	}
	h := a.History()
	if h[1].Native != native {
		t.Fatalf("历史里的 Native = %+v", h[1].Native)
	}
	var done *event.MessageCompleted
	for _, e := range c.events {
		if mc, ok := e.(event.MessageCompleted); ok {
			done = &mc
		}
	}
	if done == nil || done.Native != native {
		t.Fatalf("MessageCompleted.Native = %+v", done)
	}
	if s := h[1].StripReasoning(); s.Reasoning != "" || s.Native != nil || s.Text() != "答" {
		t.Errorf("StripReasoning = %+v", s)
	}
	if !native.Usable("anthropic-messages", "test-model") || native.Usable("anthropic-messages", "other") ||
		native.Usable("openai-chat", "test-model") || (*Native)(nil).Usable("anthropic-messages", "test-model") {
		t.Error("Usable 判断不对")
	}
}

// 裁剪工具输出改了历史中段：之后的思考块都对不上前缀，必须全部丢掉，否则服务端会拒绝。
func TestPruneDropsNative(t *testing.T) {
	native := &Native{Protocol: "anthropic-messages", Model: "m", Data: json.RawMessage(`[]`)}
	long := make([]rune, policyFor(PruneVersion, "").minChars()+10)
	for i := range long {
		long[i] = 'x'
	}
	h := []Message{
		{Role: RoleTool, Content: []Block{TextBlock(string(long))}},
		{Role: RoleAssistant, Content: []Block{TextBlock("a")}, Reasoning: "r", Native: native},
	}
	if PruneToolOutputs(h, 0, 0, PruneVersion) != 1 || h[1].Native != nil || h[1].Reasoning != "r" {
		t.Fatalf("裁剪后应清掉 Native、保留思维链文本: %+v", h[1])
	}
	h[1].Native = native
	if PruneToolOutputs(h, 0, 0, PruneVersion) != 0 || h[1].Native == nil {
		t.Error("没有裁剪时不应动 Native")
	}
}

// 服务端拒收回传的原始思考块（HTTP 400，网关换了上游后签名校验不过）：去掉原始内容重发一次，这一轮照常继续。
func TestRejectedNativeIsDroppedAndRetriedOnce(t *testing.T) {
	native := &Native{Protocol: "anthropic-messages", Model: "test-model", Data: json.RawMessage(`[{"type":"thinking"}]`)}
	withNative := scriptStep{resp: Response{
		Message: Message{Reasoning: "想", ToolCalls: []ToolCall{call("c1", "t", "{}")}, Native: native}, StopReason: StopToolCalls,
	}}
	rejected := scriptStep{err: &ProviderError{Status: 400, Message: "Invalid `signature` in `thinking` block"}}
	hasNative := func(r Request) bool {
		for _, m := range r.Messages {
			if m.Native != nil {
				return true
			}
		}
		return false
	}

	p := &scripted{steps: []scriptStep{withNative, rejected, say("好")}}
	a := newAgent(t, p, registry(t, okTool("t", tool.Result{Command: "t"})), nil)
	var c collector
	if err := a.Run(context.Background(), Input{Text: "q"}, &c); err != nil {
		t.Fatalf("去掉思考块后应能继续: %v", err)
	}
	if len(p.reqs) != 3 || !hasNative(p.reqs[1]) || hasNative(p.reqs[2]) {
		t.Fatalf("应带着原始内容失败一次、去掉后重发一次: %d 次调用", len(p.reqs))
	}
	if len(p.reqs[2].Messages) != len(p.reqs[1].Messages) || p.reqs[2].Messages[1].Reasoning != "想" {
		t.Errorf("重发的历史只该少掉原始内容: %+v", p.reqs[2].Messages)
	}
	if !slices.Contains(c.kinds(), event.KindRetrying) {
		t.Errorf("应有 retrying 事件: %v", c.kinds())
	}

	// 去掉之后仍然 400：不再重试，按普通错误结束。
	p = &scripted{steps: []scriptStep{withNative, rejected, rejected, say("不该走到")}}
	a = newAgent(t, p, registry(t, okTool("t", tool.Result{Command: "t"})), nil)
	if err := a.Run(context.Background(), Input{Text: "q"}, &collector{}); err == nil || len(p.reqs) != 3 {
		t.Fatalf("第二次 400 应直接失败: err=%v，%d 次调用", err, len(p.reqs))
	}

	// 历史里没有原始内容的 400 与思考块无关，不重试。
	p = &scripted{steps: []scriptStep{rejected, say("不该走到")}}
	a = newAgent(t, p, nil, nil)
	if err := a.Run(context.Background(), Input{Text: "q"}, &collector{}); err == nil || len(p.reqs) != 1 {
		t.Fatalf("没有原始内容时不应重试: err=%v，%d 次调用", err, len(p.reqs))
	}
}
