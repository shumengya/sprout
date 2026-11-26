package agent

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// 请求只带对话文字（不带工具调用与结果、不带工具声明和思考参数），输出清理成一行标题。
func TestTitleRequestAndCleanup(t *testing.T) {
	p := &scripted{steps: []scriptStep{say("标题：「给 /skills 面板加删除登记」。\n多余的解释")}}
	history := []Message{
		NewTextMessage(RoleUser, "面板里删不掉失效的技能"),
		{Role: RoleAssistant, Content: []Block{{Type: BlockText, Text: "我看看"}}, ToolCalls: []ToolCall{call("c1", "read", `{"path":"SECRET_ARGS"}`)}},
		{Role: RoleTool, ToolID: "c1", Content: []Block{{Type: BlockText, Text: "TOOL_OUTPUT"}}},
		NewTextMessage(RoleAssistant, "改好了"),
	}
	got, err := Title(context.Background(), p, TitleRequest{Model: "m", MaxOutputTokens: 100, MaxTokensParam: "max_completion_tokens"}, history)
	if err != nil {
		t.Fatal(err)
	}
	if got != "给 /skills 面板加删除登记" {
		t.Errorf("标题 = %q", got)
	}
	req := p.reqs[0]
	in := req.Messages[0].Text()
	for _, want := range []string{"用户: 面板里删不掉失效的技能", "助手: 我看看", "助手: 改好了"} {
		if !strings.Contains(in, want) {
			t.Errorf("输入缺少 %q:\n%s", want, in)
		}
	}
	if strings.Contains(in, "SECRET_ARGS") || strings.Contains(in, "TOOL_OUTPUT") {
		t.Errorf("工具调用与结果不该进输入:\n%s", in)
	}
	if req.Model != "m" || len(req.Tools) != 0 || req.Thinking.Effort != "" || req.Thinking.Budget != nil || req.Thinking.Extra != nil ||
		req.MaxOutputTokens != minSummaryOutput || req.MaxTokensParam != "max_completion_tokens" {
		t.Errorf("请求参数 = %+v", req)
	}
}

func TestTitleErrors(t *testing.T) {
	if _, err := Title(context.Background(), &scripted{}, TitleRequest{}, []Message{{Role: RoleTool}}); !errors.Is(err, ErrNothingToTitle) {
		t.Errorf("没有对话时应返回 ErrNothingToTitle，得到 %v", err)
	}
	h := []Message{NewTextMessage(RoleUser, "你好")}
	cut := &scripted{steps: []scriptStep{{resp: Response{StopReason: StopLength}}}}
	if _, err := Title(context.Background(), cut, TitleRequest{}, h); err == nil || !strings.Contains(err.Error(), "截断") {
		t.Errorf("被截断且没有文字应报错，得到 %v", err)
	}
	empty := &scripted{steps: []scriptStep{say("  \n「」")}}
	if _, err := Title(context.Background(), empty, TitleRequest{}, h); err == nil {
		t.Error("空标题应报错")
	}
}

// 超长时保留开头与结尾，中间注明省略。
func TestRenderForTitleKeepsHeadAndTail(t *testing.T) {
	var h []Message
	h = append(h, NewTextMessage(RoleUser, "FIRST_PROMPT"))
	for range 50 {
		h = append(h, NewTextMessage(RoleAssistant, strings.Repeat("中", 500)))
	}
	h = append(h, NewTextMessage(RoleUser, "LAST_PROMPT"))
	out := renderForTitle(h, 3000)
	if !strings.Contains(out, "FIRST_PROMPT") || !strings.Contains(out, "LAST_PROMPT") || !strings.Contains(out, "中间省略") {
		t.Errorf("应保留首尾并注明省略:\n%.200s", out)
	}
	if n := len([]rune(out)); n > 3100 {
		t.Errorf("输出 %d 字符，超出上限太多", n)
	}
}

func TestCleanTitle(t *testing.T) {
	for in, want := range map[string]string{
		"\n\n  **修复登录超时** \n":   "修复登录超时",
		`"Fix login timeout."`:  "Fix login timeout",
		"Title: 《排查 CI 失败》":     "排查 CI 失败",
		strings.Repeat("长", 60): strings.Repeat("长", maxTitleRunes),
	} {
		if got := cleanTitle(in); got != want {
			t.Errorf("cleanTitle(%q) = %q，期望 %q", in, got, want)
		}
	}
}
