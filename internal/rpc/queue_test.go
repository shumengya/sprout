package rpc

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/png"
	"strconv"
	"testing"
	"time"

	"github.com/shumengya/sprout/internal/agent"
	"github.com/shumengya/sprout/internal/agent/event"
)

// gateBackend 的 Run 发出 turn.started 后等 gate 关闭才收尾；take 为 true 时收尾前像内核一样取走排队输入。
type gateBackend struct {
	*fakeBackend
	gate chan struct{}
	take bool
}

func (g *gateBackend) Run(ctx context.Context, in agent.Input, sink event.Sink) error {
	g.mu.Lock()
	g.inputs = append(g.inputs, in)
	g.mu.Unlock()
	sink.Emit(event.TurnStarted{Prompt: in.Text})
	select {
	case <-g.gate:
	case <-ctx.Done():
	}
	if g.take && in.Queued != nil {
		for _, q := range in.Queued() {
			sink.Emit(event.UserQueued{Prompt: q.Text})
		}
	}
	sink.Emit(event.TurnFinished{Reason: event.ReasonStop})
	return nil
}

func (g *gateBackend) prompts() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	var out []string
	for _, in := range g.inputs {
		out = append(out, in.Text)
	}
	return out
}

// until 读消息直到 match 为真，返回那一条；途中的消息交给 seen（可为 nil）。
func (h *harness) until(match func(map[string]any) bool, seen func(map[string]any)) map[string]any {
	h.t.Helper()
	for {
		m := h.next()
		if match(m) {
			return m
		}
		if seen != nil {
			seen(m)
		}
	}
}

func isEvent(kind string, turn float64) func(map[string]any) bool {
	return func(m map[string]any) bool {
		p, _ := m["params"].(map[string]any)
		return m["method"] == "event" && p["kind"] == kind && (turn == 0 || p["turn"] == turn)
	}
}

func isResponse(id float64) func(map[string]any) bool {
	return func(m map[string]any) bool { v, ok := m["id"].(float64); return ok && v == id && m["method"] == nil }
}

func queueItems(m map[string]any) int {
	p, _ := m["params"].(map[string]any)
	items, _ := p["items"].([]any)
	return len(items)
}

func tinyPNG(t *testing.T) string {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

// 浏览器拿不到本地路径，图片可以直接给 base64；格式按内容嗅探。
func TestTurnStartAcceptsImageData(t *testing.T) {
	b := &fakeBackend{}
	h := start(t, b)
	h.send(`{"jsonrpc":"2.0","id":1,"method":"turn/start","params":{"text":"看图","images":[{"data":"` + tinyPNG(t) + `","name":"a.png"}]}}`)
	if m := h.until(isResponse(1), nil); errCode(m) != 0 {
		t.Fatalf("应接受图片数据: %v", m)
	}
	h.until(isEvent("turn.finished", 1), nil)
	b.mu.Lock()
	in := b.inputs[0]
	b.mu.Unlock()
	if len(in.Images) != 1 || in.Images[0].MediaType != "image/png" || in.Images[0].Name != "a.png" {
		t.Errorf("图片 = %+v", in.Images)
	}

	for i, params := range []string{
		`{"text":"x","images":[{"data":"不是base64"}]}`,
		`{"text":"x","images":[{"data":"` + base64.StdEncoding.EncodeToString([]byte("纯文本")) + `"}]}`,
		`{"text":"x","images":[{"path":"a.png","data":"AAAA"}]}`,
		`{"text":"x","images":[{}]}`,
	} {
		h.send(`{"jsonrpc":"2.0","id":` + strconv.Itoa(10+i) + `,"method":"turn/start","params":` + params + `}`)
		if m := h.until(isResponse(float64(10+i)), nil); errCode(m) != CodeInvalidParams {
			t.Errorf("%s 应返回参数错误: %v", params, m)
		}
	}
}

// 一轮进行中排队的输入由内核在工具执行完后取走，推送 queue 与 user.queued，之后不会再自动开新的一轮。
func TestQueuedInputIsTakenByRunningTurn(t *testing.T) {
	g := &gateBackend{fakeBackend: &fakeBackend{}, gate: make(chan struct{}), take: true}
	h := start(t, g)
	h.send(`{"jsonrpc":"2.0","id":1,"method":"turn/start","params":{"text":"第一"}}`)
	h.until(isEvent("turn.started", 1), nil)

	h.send(`{"jsonrpc":"2.0","id":2,"method":"turn/queue","params":{"text":"补充"}}`)
	var pushed bool
	resp := h.until(isResponse(2), func(m map[string]any) {
		pushed = pushed || (m["method"] == "queue" && queueItems(m) == 1)
	})
	if q := resp["result"].(map[string]any)["queued"]; q != float64(1) || !pushed {
		t.Fatalf("排队结果 = %v，推送过 queue: %v", resp, pushed)
	}

	close(g.gate)
	var emptied, taken bool
	h.until(isEvent("turn.finished", 1), func(m map[string]any) {
		emptied = emptied || (m["method"] == "queue" && queueItems(m) == 0)
		taken = taken || isEvent("user.queued", 1)(m)
	})
	if !emptied || !taken {
		t.Errorf("取走后应推送空队列（%v）和 user.queued（%v）", emptied, taken)
	}
	time.Sleep(100 * time.Millisecond)
	if p := g.prompts(); len(p) != 1 {
		t.Errorf("已被取走的输入不该再开一轮: %v", p)
	}
}

// 模型给完最终答案时还没被取走的排队输入，在这一轮结束后作为新的一轮自动开始。
func TestQueuedLeftoverStartsNextTurn(t *testing.T) {
	g := &gateBackend{fakeBackend: &fakeBackend{}, gate: make(chan struct{})}
	h := start(t, g)
	h.send(`{"jsonrpc":"2.0","id":1,"method":"turn/start","params":{"text":"第一"}}`)
	h.until(isEvent("turn.started", 1), nil)
	h.send(`{"jsonrpc":"2.0","id":2,"method":"turn/queue","params":{"text":"补充"}}`)
	h.until(isResponse(2), nil)
	close(g.gate)

	h.until(isEvent("turn.finished", 1), nil)
	m := h.until(isEvent("turn.started", 2), nil)
	if p := m["params"].(map[string]any); p["prompt"] != "补充" {
		t.Errorf("第二轮 = %v", p)
	}
	h.until(isEvent("turn.finished", 2), nil)
	if p := g.prompts(); len(p) != 2 || p[1] != "补充" {
		t.Errorf("轮次 = %v", p)
	}
}

// 空闲时 turn/queue 等同 turn/start：客户端以为还在忙、其实刚结束时不用重发。
func TestQueueWhenIdleStartsTurn(t *testing.T) {
	h := start(t, &fakeBackend{})
	h.send(`{"jsonrpc":"2.0","id":1,"method":"turn/queue","params":{"text":"你好"}}`)
	resp := h.until(isResponse(1), nil)
	if r, _ := resp["result"].(map[string]any); r["turn"] != float64(1) {
		t.Fatalf("应直接开始一轮: %v", resp)
	}
	h.until(isEvent("turn.finished", 1), nil)
}

// turn/unqueue 清空队列，这一轮结束后不会再开新的一轮。
func TestUnqueueClearsQueue(t *testing.T) {
	g := &gateBackend{fakeBackend: &fakeBackend{}, gate: make(chan struct{})}
	h := start(t, g)
	h.send(`{"jsonrpc":"2.0","id":1,"method":"turn/start","params":{"text":"第一"}}`)
	h.until(isEvent("turn.started", 1), nil)
	h.send(`{"jsonrpc":"2.0","id":2,"method":"turn/queue","params":{"text":"a"}}`)
	h.send(`{"jsonrpc":"2.0","id":3,"method":"turn/queue","params":{"text":"b"}}`)
	h.until(isResponse(3), nil)
	h.send(`{"jsonrpc":"2.0","id":4,"method":"turn/unqueue"}`)
	if r := h.until(isResponse(4), nil)["result"].(map[string]any); r["removed"] != float64(2) {
		t.Fatalf("unqueue = %v", r)
	}
	close(g.gate)
	h.until(isEvent("turn.finished", 1), nil)
	time.Sleep(100 * time.Millisecond)
	if p := g.prompts(); len(p) != 1 {
		t.Errorf("清空后不该再开一轮: %v", p)
	}
}

// session/current 只在空闲时可调，结果格式与 session/resume 相同。
func TestSessionCurrent(t *testing.T) {
	g := &gateBackend{fakeBackend: &fakeBackend{}, gate: make(chan struct{})}
	h := start(t, g)
	h.send(`{"jsonrpc":"2.0","id":1,"method":"turn/start","params":{"text":"第一"}}`)
	h.until(isEvent("turn.started", 1), nil)
	h.send(`{"jsonrpc":"2.0","id":2,"method":"session/current"}`)
	if m := h.until(isResponse(2), nil); errCode(m) != CodeBusy {
		t.Fatalf("忙碌时应返回 -32001: %v", m)
	}
	close(g.gate)
	h.until(isEvent("turn.finished", 1), nil)
	h.send(`{"jsonrpc":"2.0","id":3,"method":"session/current"}`)
	r := h.until(isResponse(3), nil)["result"].(map[string]any)
	evs, _ := r["events"].([]any)
	if r["id"] != "cur" || len(evs) != 2 {
		t.Fatalf("session/current = %v", r)
	}
	if e := evs[0].(map[string]any); e["kind"] != "turn.started" || e["turn"] != nil {
		t.Errorf("事件应与 session/resume 一样不带 turn: %v", e)
	}
}
