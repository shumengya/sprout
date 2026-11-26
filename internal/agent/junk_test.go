package agent

import (
	"context"
	"slices"
	"strings"
	"testing"
)

// 一次请求带上整批会话的摘录（编号从 1 开始），回答里的编号换回下标；越界、重复、数字写法都能处理。
func TestJunkSessions(t *testing.T) {
	p := &scripted{steps: []scriptStep{say("```json\n[\"3\", 1, \"1\", \"9\"]\n```")}}
	list := []JunkCandidate{
		{Turns: 1, History: []Message{NewTextMessage(RoleUser, "你好"), NewTextMessage(RoleAssistant, "你好！有什么可以帮你？")}},
		{Turns: 2, History: []Message{
			NewTextMessage(RoleUser, "修一下登录超时"),
			{Role: RoleAssistant, ToolCalls: []ToolCall{call("c1", "bash", `{}`), call("c2", "read", `{}`)}},
			{Role: RoleTool, ToolID: "c1", Content: []Block{{Type: BlockText, Text: "TOOL_OUTPUT"}}},
		}},
		{Turns: 1, History: []Message{NewTextMessage(RoleUser, "你是什么模型")}},
	}
	got, err := JunkSessions(context.Background(), p, FastRequest{Model: "m"}, list)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, []int{0, 2}) {
		t.Errorf("下标 = %v", got)
	}
	in := p.reqs[0].Messages[0].Text()
	for _, want := range []string{"## 会话 1（1 轮，工具调用 0 次）", "用户: 你好", "## 会话 2（2 轮，工具调用 2 次）", "用户: 修一下登录超时", "## 会话 3"} {
		if !strings.Contains(in, want) {
			t.Errorf("输入缺少 %q:\n%s", want, in)
		}
	}
	if strings.Contains(in, "TOOL_OUTPUT") || len(p.reqs[0].Tools) != 0 {
		t.Errorf("不该带工具结果或工具声明:\n%s", in)
	}
}

func TestJunkSessionsBadAnswer(t *testing.T) {
	p := &scripted{steps: []scriptStep{say("我觉得第一个没用")}}
	if _, err := JunkSessions(context.Background(), p, FastRequest{}, []JunkCandidate{{Turns: 1}}); err == nil {
		t.Error("没有返回数组应报错，不能当成全部保留")
	}
	if got, err := JunkSessions(context.Background(), &scripted{}, FastRequest{}, nil); err != nil || got != nil {
		t.Errorf("空列表不该发请求: %v %v", got, err)
	}
	keep := &scripted{steps: []scriptStep{say("[]")}}
	if got, err := JunkSessions(context.Background(), keep, FastRequest{}, []JunkCandidate{{Turns: 1}}); err != nil || len(got) != 0 {
		t.Errorf("全部保留 = %v / %v", got, err)
	}
}

func TestJunkExcerptLimit(t *testing.T) {
	var h []Message
	for range 20 {
		h = append(h, NewTextMessage(RoleUser, strings.Repeat("长", 300)))
	}
	out := junkExcerpt(h)
	if n := len([]rune(out)); n > junkExcerptLimit+400 || !strings.HasSuffix(out, "……") {
		t.Errorf("摘录 %d 字符，末尾 %q", n, out[len(out)-10:])
	}
	if junkExcerpt(nil) != "（没有文字内容）" {
		t.Error("空历史应注明")
	}
}
