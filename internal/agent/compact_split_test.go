package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/shumengya/sprout/internal/agent/event"
	"github.com/shumengya/sprout/internal/agent/tool"
)

// funcProv 按请求内容决定回答，并记录每次请求。只用于测试。
type funcProv struct {
	fn   func(Request) Response
	reqs []Request
}

func (p *funcProv) Stream(_ context.Context, req Request, _ func(Chunk) error) (Response, error) {
	p.reqs = append(p.reqs, req)
	return p.fn(req), nil
}

// longTurn 是一条用户消息后面跟着 steps 次工具调用（每次一个调用和它的结果）。
func longTurn(steps, size int) []Message {
	h := []Message{{Role: RoleUser, Content: []Block{TextBlock("长任务")}}}
	for i := 0; i < steps; i++ {
		id := fmt.Sprintf("c%d", i)
		h = append(h,
			Message{Role: RoleAssistant, ToolCalls: []ToolCall{{ID: id, Name: "bash", Arguments: "{}"}}},
			Message{Role: RoleTool, ToolID: id, Content: []Block{TextBlock(strings.Repeat("出", size))}})
	}
	return h
}

// assertPaired 检查消息从用户消息开始，且每个工具结果前面都有发起它的调用。
func assertPaired(t *testing.T, msgs []Message) {
	t.Helper()
	if len(msgs) == 0 || msgs[0].Role != RoleUser {
		t.Fatalf("历史必须从用户消息开始: %+v", msgs)
	}
	seen := map[string]bool{}
	for _, m := range msgs {
		for _, c := range m.ToolCalls {
			seen[c.ID] = true
		}
		if m.Role == RoleTool && !seen[m.ToolID] {
			t.Fatalf("工具结果 %q 前面没有对应的调用", m.ToolID)
		}
	}
}

func TestCutPointSplitsAnOverlongLastTurn(t *testing.T) {
	// 只有一轮，但这一轮有 10 步，远超保留预算：在轮内的 assistant 处切，留下的部分装得进预算。
	h := longTurn(10, 500)
	a := &Agent{history: h}
	target := 2000
	cut, split := a.cutPoint(target)
	if !split || cut < 2 || h[cut].Role != RoleAssistant {
		t.Fatalf("应在轮内的 assistant 处切: cut=%d split=%v", cut, split)
	}
	kept := CutHistory(h, cut, split)
	assertPaired(t, kept)
	if kept[0].Text() != "长任务" || len(kept) != len(h)-cut+1 {
		t.Fatalf("留下的历史应是本轮用户消息的副本加切点之后的全部: %d 条", len(kept))
	}
	if n := estimateMessages(kept); n > int(float64(target)*tailRatio) {
		t.Errorf("留下的部分 %d 超过保留预算", n)
	}
	// 尽量多留：再往前一步就装不下了。
	if prev := cut - 2; prev >= 2 && estimateMessages(CutHistory(h, prev, true)) <= int(float64(target)*tailRatio) {
		t.Errorf("切点 %d 之前的 %d 也装得下，应当多留", cut, prev)
	}
}

func TestCutPointKeepsOnlyTheLastStepWhenNothingFits(t *testing.T) {
	h := longTurn(3, 5000) // 每一步都超过保留预算
	cut, split := (&Agent{history: h}).cutPoint(100)
	if !split || cut != 5 { // 最后一步的 assistant 在下标 5
		t.Fatalf("装不下时只留最后一步: cut=%d split=%v", cut, split)
	}
}

func TestCutPointPrefersTurnBoundaries(t *testing.T) {
	// 最近一轮本身装得下时，在用户消息处切，不拆轮次。
	h := append(longTurn(6, 500), textTurns(1, 10)...)
	cut, split := (&Agent{history: h}).cutPoint(2000)
	if split || cut != 13 {
		t.Fatalf("应在最后一轮的用户消息处切: cut=%d split=%v", cut, split)
	}
}

func TestCutHistoryCopiesTheLatestUserMessage(t *testing.T) {
	h := append(textTurns(1, 5), longTurn(3, 10)...)
	h[3].Native = &Native{Protocol: "x"}
	kept := CutHistory(h, 5, true)
	if kept[0].Text() != "长任务" || kept[1].ToolCalls[0].ID != "c1" {
		t.Fatalf("应补上被切掉部分里最后一条用户消息: %+v", kept[:2])
	}
	for _, m := range kept {
		if m.Native != nil {
			t.Fatal("留下的消息不应再带原始思考块")
		}
	}
	if h[3].Native == nil {
		t.Error("不应改动原历史")
	}
	if got := CutHistory(h, 2, false); len(got) != len(h)-2 || got[0].Text() != "长任务" {
		t.Errorf("不拆轮次时只丢前 cut 条: %+v", got[0])
	}
}

func TestProactiveCompactionInsideASingleLongTurn(t *testing.T) {
	// 一条提问后面跟着十几次工具调用：本轮中途越过预算时在轮内切开摘要，任务接着做完，不报错。
	const steps = 12
	calls := 0
	p := &funcProv{fn: func(req Request) Response {
		if isSummaryReq(req) {
			return Response{Message: NewTextMessage(RoleAssistant, "## 用户目标\n长任务"), StopReason: StopStop}
		}
		if calls < steps {
			calls++
			args, _ := json.Marshal(map[string]string{"path": fmt.Sprintf("f%d.go", calls)})
			return Response{Message: Message{ToolCalls: []ToolCall{{ID: fmt.Sprintf("c%d", calls), Name: "edit", Arguments: string(args)}}},
				StopReason: StopToolCalls}
		}
		return Response{Message: NewTextMessage(RoleAssistant, "完成"), StopReason: StopStop}
	}}
	edit := okTool("edit", tool.Result{Command: "edit", Stdout: strings.Repeat("出", 1000)})
	a := newAgentCfg(t, Config{Provider: p, ContextWindow: 4000, Retry: &RetryPolicy{}, Tools: registry(t, edit)})
	var c collector
	if err := a.Run(context.Background(), Input{Text: "长任务"}, &c); err != nil {
		t.Fatal(err)
	}

	var split []event.Compacted
	for _, e := range compactedEvents(&c) {
		if e.Mode == event.CompactSummary && e.SplitTurn && e.Err == "" {
			split = append(split, e)
		}
	}
	if len(split) == 0 {
		t.Fatalf("前提不成立：本轮中途应在轮内压缩过，事件 %+v", compactedEvents(&c))
	}
	for _, r := range p.reqs {
		if isSummaryReq(r) {
			if !strings.Contains(r.System, splitTurnNote) {
				t.Error("轮内切开时摘要提示词应说明最后一轮还没做完")
			}
			continue
		}
		assertPaired(t, r.Messages)
		if r.Messages[0].Text() != "长任务" {
			t.Fatalf("每次请求都应带着本轮的用户原话: %q", r.Messages[0].Text())
		}
	}
	if last := a.History()[len(a.History())-1]; last.Text() != "完成" {
		t.Errorf("任务应做完: %q", last.Text())
	}
	if s := a.Summary(); !strings.Contains(s, "<modified-files>\nf1.go") || !strings.Contains(s, fileListNote) {
		t.Errorf("摘要应附上被压缩部分改过的文件: %q", s)
	}
}

func TestUsageCarriesKernelContextTokens(t *testing.T) {
	for _, c := range []struct {
		name    string
		input   int
		trusted bool
	}{{"可信", 30, true}, {"整轮累计", 90000, false}} {
		resp := Response{Message: NewTextMessage(RoleAssistant, "好"), StopReason: StopStop, Usage: Usage{InputTokens: c.input}}
		p := &scripted{steps: []scriptStep{{chunks: []string{"好"}, resp: resp}}}
		a := newAgent(t, p, nil, nil)
		var col collector
		if err := a.Run(context.Background(), Input{Text: "hi"}, &col); err != nil {
			t.Fatal(err)
		}
		for _, e := range col.events {
			u, ok := e.(event.Usage)
			if !ok {
				continue
			}
			if u.InputTokens != c.input {
				t.Errorf("%s: InputTokens 应原样转发服务端的值: %d", c.name, u.InputTokens)
			}
			if (u.ContextTokens == c.input) != c.trusted || u.ContextTokens <= 0 {
				t.Errorf("%s: ContextTokens = %d（服务端 %d）", c.name, u.ContextTokens, c.input)
			}
		}
	}
}
