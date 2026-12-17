package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestParseSampleRequest(t *testing.T) {
	// 确认摘要不含 base64，原始内容交给模型适配层。
	req, err := parseSampleRequest(json.RawMessage(`{
		"messages":[
			{"role":"user","content":[{"type":"text","text":"看图："},{"type":"image","data":"xx","mimeType":"image/png"}]},
			{"role":"assistant","content":{"type":"text","text":"好的"}}
		],"maxTokens":10}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(req.Messages) != 2 || req.Messages[0].Role != "user" || req.Messages[1].Role != "assistant" {
		t.Fatalf("消息 = %+v", req.Messages)
	}
	if !strings.HasPrefix(req.Messages[0].Text, "看图：") || !strings.Contains(req.Messages[0].Text, "image") || req.Messages[0].Blocks[1].Data != "xx" {
		t.Errorf("图片应有占位文字：%q", req.Messages[0].Text)
	}

	bad := map[string]string{
		"空消息":        `{"messages":[]}`,
		"未知角色":       `{"messages":[{"role":"system","content":{"type":"text","text":"x"}}]}`,
		"带 tool_use": `{"messages":[{"role":"assistant","content":[{"type":"tool_use"}]}]}`,
		"不是对象":       `[]`,
	}
	for name, in := range bad {
		if _, err := parseSampleRequest(json.RawMessage(in)); err == nil {
			t.Errorf("%s 应报错", name)
		}
	}
}

func TestSamplingToolRoundTrip(t *testing.T) {
	const raw = `{"messages":[{"role":"assistant","content":{"type":"tool_use","name":"find","id":"id1","input":{"q":"x"}}},{"role":"user","content":[{"type":"tool_result","toolUseId":"id1","content":[{"type":"text","text":"结果"}]}]}],"tools":[{"name":"find","inputSchema":{"type":"object"}}],"toolChoice":{"mode":"required"},"maxTokens":64}`
	name := "find"
	c := Client{spec: Spec{Sample: func(_ context.Context, _ string, req SampleRequest) (SampleResult, error) {
		if req.ToolChoice != "required" || req.Tools[0].Name != "find" || req.Messages[1].Blocks[0].Result[0].Text != "结果" {
			t.Fatalf("请求不完整：%+v", req)
		}
		return SampleResult{Text: "继续", Calls: []SampleCall{{ID: "id2", Name: name, Input: json.RawMessage(`{"q":"y"}`)}}}, nil
	}}}
	res, e := c.input(t.Context(), "sampling/createMessage", json.RawMessage(raw))
	if e != nil {
		t.Fatal(e)
	}
	data, err := json.Marshal(res)
	if err != nil || !strings.Contains(string(data), `"stopReason":"toolUse"`) || !strings.Contains(string(data), `"input":{"q":"y"}`) {
		t.Fatal(string(data), err)
	}
	name = "bash"
	if _, e := c.input(t.Context(), "sampling/createMessage", json.RawMessage(raw)); e == nil {
		t.Fatal("返回了未声明的工具")
	}
	for _, bad := range []string{strings.Replace(raw, `"toolUseId":"id1"`, `"toolUseId":"other"`, 1), strings.Replace(raw, "required", "bad", 1), strings.Replace(raw, "tool_result", "text", 1)} {
		if _, err := parseSampleRequest(json.RawMessage(bad)); err == nil {
			t.Error(bad)
		}
	}
}

func TestClientCapabilities(t *testing.T) {
	if got := (Spec{}).clientCapabilities(); len(got) != 0 {
		t.Errorf("默认不声明任何能力：%v", got)
	}
	got := Spec{
		Elicit: func(context.Context, string, ElicitRequest) (ElicitResult, error) { return ElicitResult{}, nil },
		Sample: func(context.Context, string, SampleRequest) (SampleResult, error) { return SampleResult{}, nil },
	}.clientCapabilities()
	if _, ok := got["elicitation"]; !ok {
		t.Error("缺 elicitation")
	}
	if _, ok := got["sampling"]; !ok {
		t.Error("缺 sampling")
	}
}

func TestElicitURL(t *testing.T) {
	var seen int
	c := &Client{spec: Spec{Elicit: func(_ context.Context, _ string, r ElicitRequest) (ElicitResult, error) {
		seen++
		if r.URL != "https://login.example.com/authorize?x=1" {
			t.Error(r.URL)
		}
		return ElicitResult{Action: ElicitAccept, Content: map[string]any{"secret": "x"}}, nil
	}}}
	for _, u := range []string{"javascript:alert(1)", "file:///C:/test", "http://example.org/", "https://x@evil.test/", "https://a\\@evil.test/", "https://example.org/\u202e"} {
		p, _ := json.Marshal(map[string]string{"mode": "url", "url": u, "elicitationId": "x"})
		if _, e := c.input(t.Context(), "elicitation/create", p); e == nil || e.Code != -32602 {
			t.Errorf("未拒绝 %q", u)
		}
	}
	for _, modern := range []bool{false, true} {
		c.stateless = modern
		p := map[string]string{"mode": "url", "url": "https://login.example.com/authorize?x=1"}
		if !modern {
			p["elicitationId"] = "x"
		}
		raw, _ := json.Marshal(p)
		res, e := c.input(t.Context(), "elicitation/create", raw)
		if e != nil || res.(ElicitResult).Content != nil {
			t.Fatal(res, e)
		}
	}
	if seen != 2 {
		t.Fatal(seen)
	}
}

// 未启用的能力回 -32601，无效请求回 -32602，用户拒绝采样回 -1。
func TestInputErrors(t *testing.T) {
	c := &Client{spec: Spec{Name: "s"}, life: context.Background()}
	if _, rerr := c.input(context.Background(), "elicitation/create", json.RawMessage(`{}`)); rerr == nil || rerr.Code != -32601 {
		t.Errorf("未启用 elicitation 应回 -32601：%+v", rerr)
	}
	if _, rerr := c.input(context.Background(), "sampling/createMessage", json.RawMessage(`{}`)); rerr == nil || rerr.Code != -32601 {
		t.Errorf("未启用 sampling 应回 -32601：%+v", rerr)
	}
	if _, rerr := c.input(context.Background(), "unknown/method", nil); rerr == nil || rerr.Code != -32601 {
		t.Errorf("未知方法应回 -32601：%+v", rerr)
	}
	if res, rerr := c.input(context.Background(), "ping", nil); rerr != nil || res == nil {
		t.Errorf("ping = %v, %+v", res, rerr)
	}

	c.spec.Elicit = func(context.Context, string, ElicitRequest) (ElicitResult, error) {
		return ElicitResult{Action: "bogus"}, nil
	}
	if _, rerr := c.input(context.Background(), "elicitation/create", json.RawMessage(`{"message":"m"}`)); rerr == nil {
		t.Error("未知动作应报错")
	}
	if _, rerr := c.input(context.Background(), "elicitation/create", json.RawMessage(`{"mode":"url","message":"m"}`)); rerr == nil || rerr.Code != -32602 {
		t.Errorf("缺地址的 URL 请求应回 -32602：%+v", rerr)
	}

	c.spec.Sample = func(context.Context, string, SampleRequest) (SampleResult, error) {
		return SampleResult{}, context.Canceled
	}
	params := json.RawMessage(`{"messages":[{"role":"user","content":{"type":"text","text":"x"}}]}`)
	if _, rerr := c.input(context.Background(), "sampling/createMessage", params); rerr == nil || rerr.Code != codeUserRejected {
		t.Errorf("采样失败应回 %d：%+v", codeUserRejected, rerr)
	}
}

// 等用户回答期间进行中请求的计时要暂停，回答完恢复剩余时间。
func TestTimeoutPausesWhileWaitingForInput(t *testing.T) {
	c := &Client{spec: Spec{Timeout: 200_000_000}} // 200ms
	ctx, done := c.withTimeout(context.Background())
	defer done()

	c.beginInput()
	select {
	case <-ctx.Done():
		t.Fatal("等用户回答期间不该超时")
	case <-time.After(400 * time.Millisecond):
	}
	c.endInput()
	select {
	case <-ctx.Done():
		if cause := context.Cause(ctx); cause != context.DeadlineExceeded {
			t.Errorf("原因 = %v", cause)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("恢复计时后应在剩余时间内超时")
	}
}
