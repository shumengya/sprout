package agent

import (
	"cmp"
	"slices"
)

// ContextUsage 是下一次请求的上下文占用分布（/context 用）。各项按内核的估算（EstimateTokens）计，
// 口径与自动压缩判断用的 estimateRequest 相同，各项相加等于 Estimated。
type ContextUsage struct {
	System  int         // 系统提示词（含 AGENTS.md、技能目录，内核不区分）
	Memory  int         // 记忆索引与使用说明
	Summary int         // 压缩后的对话摘要，附在系统提示词后面
	Tools   []ToolUsage // 每个工具定义的估算，从大到小
	// 历史消息按内容分类。每条消息的固定开销计入它的角色：用户、助手回复或工具结果。
	User        int // 用户消息的文字（含排队消息、后台任务送达的结果）
	Assistant   int // 助手回复的文字
	Reasoning   int // 历史里保留的思维链
	ToolCalls   int // 助手发起的工具调用（名字与参数）
	ToolResults int // 工具结果的文字
	Images      int // 所有消息里的图片
	Messages    int // 历史消息条数
	// Estimated 是以上各项之和；Current 是自动压缩实际用的值：有服务端报告的真实用量时
	// 是“上次报告的输入 token + 之后新增消息的估算”，没有时等于 Estimated。
	Estimated, Current int
	Window             int // 当前上下文窗口，0 表示未知
	Budget             int // 自动压缩的触发线（窗口减去预留输出和余量），窗口未知时为 0
}

// ToolUsage 是一个工具定义（名字、描述、参数 schema）占的 token。
type ToolUsage struct {
	Name   string
	Tokens int
}

// 每轮固定一份记忆快照；索引有变化时，上次服务端用量不再代表当前请求。
func (a *Agent) refreshMemory(plan bool) {
	if a.cfg.Memory != nil {
		if text := a.cfg.Memory(plan); text != a.memory {
			a.memory = text
			a.resetCalibration()
		}
	}
}

// ContextUsage 统计当前历史在下一次请求里的占用。会等进行中的 Run 结束，界面应只在空闲时调用。
func (a *Agent) ContextUsage() ContextUsage {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.refreshMemory(false)
	u := ContextUsage{
		Memory: estimateText(a.memory),
		System: estimateText(a.cfg.System), Summary: estimateText(a.summary),
		Messages: len(a.history), Window: a.ContextWindow(),
	}
	for _, s := range a.specs {
		// 与 New 里累计 specTokens 的算法一致，各工具相加就是 specTokens。
		u.Tools = append(u.Tools, ToolUsage{s.Name, estimateText(s.Name) + estimateText(s.Description) + estimateText(string(s.Parameters))})
	}
	slices.SortStableFunc(u.Tools, func(x, y ToolUsage) int { return cmp.Compare(y.Tokens, x.Tokens) })

	for _, m := range a.history {
		u.Reasoning += estimateText(m.Reasoning)
		text := msgOverhead
		for _, blk := range m.Content {
			if blk.Type == BlockImage {
				u.Images += EstimateImageTokens(blk.MediaType, blk.Data)
			} else {
				text += estimateText(blk.Text)
			}
		}
		for _, c := range m.ToolCalls {
			u.ToolCalls += callOverhead + estimateText(c.Name) + estimateText(c.Arguments)
		}
		switch m.Role {
		case RoleUser:
			u.User += text
		case RoleTool:
			u.ToolResults += text
		default:
			u.Assistant += text
		}
	}
	u.Estimated = u.System + u.Memory + u.Summary + a.specTokens + u.User + u.Assistant + u.Reasoning + u.ToolCalls + u.ToolResults + u.Images
	u.Current = a.requestTokens()
	u.Budget = contextBudget(u.Window, a.cfg.MaxOutputTokens)
	return u
}
