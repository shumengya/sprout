package agent

import (
	"strings"
	"testing"

	"github.com/shumengya/sprout/internal/agent/tool"
)

// 各项相加等于自动压缩用的估算；消息按角色和内容归类。
func TestContextUsageBreakdown(t *testing.T) {
	a := newAgentCfg(t, Config{Provider: &scripted{}, ContextWindow: 200000,
		Tools: registry(t, okTool("bash", tool.Result{}), okTool("edit", tool.Result{}))})
	history := []Message{
		{Role: RoleUser, Content: []Block{TextBlock("问题"), ImageBlock("image/png", pngB64(t, 100, 100))}},
		{Role: RoleAssistant, Content: []Block{TextBlock("我看看")}, Reasoning: "想一想",
			ToolCalls: []ToolCall{{ID: "c1", Name: "bash", Arguments: `{"command":"ls"}`}}},
		{Role: RoleTool, ToolID: "c1", Content: []Block{TextBlock(strings.Repeat("输出", 100))}},
		{Role: RoleAssistant, Content: []Block{TextBlock("好了")}},
	}
	a.Restore(history, "之前的摘要")
	u := a.ContextUsage()

	if u.Estimated != a.estimateRequest() || u.Current != u.Estimated {
		t.Fatalf("Estimated=%d estimateRequest=%d Current=%d", u.Estimated, a.estimateRequest(), u.Current)
	}
	tools := 0
	for _, tl := range u.Tools {
		tools += tl.Tokens
	}
	if len(u.Tools) != 2 || tools != a.specTokens {
		t.Errorf("工具定义 %+v 之和应为 %d", u.Tools, a.specTokens)
	}
	if u.Messages != 4 || u.System == 0 || u.Summary == 0 || u.User == 0 || u.Assistant == 0 || u.Reasoning == 0 ||
		u.ToolCalls == 0 || u.Images == 0 || u.ToolResults <= u.User {
		t.Errorf("分类 = %+v", u)
	}
	if u.Window != 200000 || u.Budget != contextBudget(200000, 123) {
		t.Errorf("窗口 %d 压缩线 %d", u.Window, u.Budget)
	}
}
