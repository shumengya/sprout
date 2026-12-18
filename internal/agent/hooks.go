package agent

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"strings"
	"time"

	"github.com/shumengya/sprout/internal/agent/event"
	"github.com/shumengya/sprout/internal/agent/hook"
	"github.com/shumengya/sprout/internal/agent/tool"
)

const rewrittenNotice = "[PreToolUse Hook 已改写本次调用的参数，以下为实际执行结果。]\n"

func (t *turn) initHooks(plan bool) {
	cfg := t.a.cfg
	if len(cfg.Hooks) == 0 {
		return
	}
	if cfg.HookMeta != nil {
		t.hookMeta = cfg.HookMeta()
	}
	t.hookMeta.Model = cfg.Model
	t.hookMeta.TurnID = rand.Text()
	t.hookMeta.PermissionMode = "bypassPermissions"
	if plan {
		t.hookMeta.PermissionMode = "plan"
	}
	t.hookMeta.Session = cfg.HookSession
	if t.hookMeta.AgentID == "" {
		t.hookContext = cfg.HookSession.Start(t.ctx, cfg.Hooks, t.hookMeta, t.a.log)
	} else {
		in := hook.Input{Meta: t.hookMeta, Event: hook.SubagentStart}
		_ = cfg.Hooks.Run(t.ctx, &in, t.a.log)
		t.hookContext = in.AdditionalContext
	}
}

// 先检查后写入事件和历史，防止拒绝的原文或图片在下一轮被重新发出。
func (t *turn) submit(msg *Input) error {
	if len(t.a.cfg.Prompts) > 0 && strings.HasPrefix(msg.Text, "/") {
		name, args, _ := strings.Cut(msg.Text[1:], " ")
		if text, ok := t.a.cfg.Prompts[name]; ok {
			if strings.Contains(text, "$ARGUMENTS") {
				text = strings.ReplaceAll(text, "$ARGUMENTS", args)
			} else if args != "" {
				text += "\n\n" + args
			}
			msg.Text = text
		}
	}
	if t.hookMeta.AgentID != "" || len(t.a.cfg.Hooks[hook.UserPromptSubmit]) == 0 {
		return nil
	}
	in := hook.Input{Meta: t.hookMeta, Event: hook.UserPromptSubmit, Prompt: msg.Text}
	if err := t.a.cfg.Hooks.Run(t.ctx, &in, t.a.log); err != nil {
		msg.Text = "[UserPromptSubmit 拦截了消息：" + err.Error() + "]"
		msg.Images = nil
		return err
	}
	if in.AdditionalContext != "" {
		t.hookContext = strings.TrimSpace(t.hookContext + "\n\n" + in.AdditionalContext)
	}
	return nil
}

// 逻辑请求只追加一次；网络重试仍逐次发送 PreModelRequest / PostModelRequest 通知。
func (t *turn) beforeModel() (string, error) {
	if len(t.a.cfg.Hooks[hook.BeforeModelRequest]) == 0 {
		return t.hookContext, nil
	}
	in := hook.Input{Meta: t.hookMeta, Event: hook.BeforeModelRequest, AdditionalContext: t.hookContext}
	if i := lastUserIndex(t.a.history); i >= 0 {
		in.Prompt = t.a.history[i].Text()
	}
	err := t.a.cfg.Hooks.Run(t.ctx, &in, t.a.log)
	return in.AdditionalContext, err
}

func (t *turn) modelHook(name string, resp *Response, err error) {
	if len(t.a.cfg.Hooks[name]) == 0 {
		return
	}
	in := hook.Input{Meta: t.hookMeta, Event: name}
	if resp != nil {
		in.Status = "completed"
		if err != nil {
			in.Status = "failed"
			in.Error = err.Error()
		}
		if t.ctx.Err() != nil {
			in.Status = "cancelled"
		}
		if u := resp.Usage; u != (Usage{}) {
			in.TokenUsage = map[string]int{"input_tokens": u.InputTokens, "output_tokens": u.OutputTokens, "total_tokens": u.TotalTokens}
		}
	}
	ctx := t.ctx
	if resp != nil && ctx.Err() != nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
	}
	_ = t.a.cfg.Hooks.Run(ctx, &in, t.a.log)
}

func hookTool(call ToolCall, tl tool.Tool) *hook.Tool {
	in := &hook.Tool{ID: call.ID, Name: call.Name, Arguments: json.RawMessage(call.Arguments)}
	if aliases := tool.Aliases(tl); len(aliases) > 0 {
		in.Alias = aliases[0]
	}
	return in
}

func (t *turn) beforeTool(call ToolCall, tl tool.Tool) (ToolCall, string, error) {
	set := t.a.cfg.Hooks
	if len(set[hook.BeforeTool])+len(set[hook.PreToolUse]) == 0 {
		return call, "", nil
	}
	in := hook.Input{Meta: t.hookMeta, Tool: hookTool(call, tl)}
	for _, name := range []string{hook.BeforeTool, hook.PreToolUse} {
		in.Event = name
		if err := set.Run(t.ctx, &in, t.a.log); err != nil {
			return call, "", err
		}
	}
	call.Arguments = string(in.Tool.Arguments)
	return call, in.AdditionalContext, nil
}

func withToolContext(content, extra string) string {
	if extra == "" {
		return content
	}
	return content + "\n\n[Hook 补充信息]\n" + extra
}

// 跨轮 worker 只读派出时的元数据，结果仍经主 goroutine 统一写入历史。
func (t *turn) afterTool(ctx context.Context, call ToolCall, tl tool.Tool, fin event.ToolFinished, content string, background bool) string {
	name := hook.PostToolUse
	if fin.Err != "" || fin.ExitCode != 0 || fin.TimedOut || fin.Cancelled {
		name = hook.PostToolUseFailure
	}
	set := t.a.cfg.Hooks
	if len(set[hook.AfterTool])+len(set[name]) == 0 {
		return content
	}
	in := hook.Input{Meta: t.hookMeta, Event: hook.AfterTool, Tool: hookTool(call, tl),
		Result: &hook.Result{Content: content, Error: fin.Err, ExitCode: fin.ExitCode, Cancelled: fin.Cancelled, TimedOut: fin.TimedOut, DurationMS: fin.Duration.Milliseconds(), Background: background}}
	_ = set.Run(ctx, &in, t.a.log)
	in.Event = name
	in.AdditionalContext = ""
	if name == hook.PostToolUseFailure {
		in.Error = fin.Err
		if in.Error == "" {
			in.Error = content
		}
	}
	if ctx.Err() != nil && len(set[name]) > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
	}
	_ = set.Run(ctx, &in, t.a.log)
	return withToolContext(content, in.AdditionalContext)
}

// Stop 的反馈作为同轮补充消息落盘，不伪装成新用户提交，也不能无限触发付费请求。
func (t *turn) stopHook(answer string) bool {
	name := hook.Stop
	if t.hookMeta.AgentID != "" {
		name = hook.SubagentStop
	}
	if len(t.a.cfg.Hooks[name]) == 0 {
		return false
	}
	in := hook.Input{Meta: t.hookMeta, Event: name, Answer: answer, StopActive: t.stopAttempts > 0}
	_ = t.a.cfg.Hooks.Run(t.ctx, &in, t.a.log)
	if in.Block == "" || t.ctx.Err() != nil {
		return false
	}
	if t.stopAttempts >= 3 {
		t.a.log.Warn("Hook 继续次数已达上限", "event", name)
		return false
	}
	t.stopAttempts++
	text := "[" + name + " Hook] " + in.Block
	t.a.history = append(t.a.history, NewTextMessage(RoleUser, text))
	t.out.Emit(event.UserQueued{Prompt: text})
	return true
}

func (t *turn) finishHooks() {
	set := t.a.cfg.Hooks
	if len(set[hook.Interrupt])+len(set[hook.TurnFinished]) == 0 {
		return
	}
	in := hook.Input{Meta: t.hookMeta, Event: hook.TurnFinished, Reason: t.reason}
	if t.reason == event.ReasonStop || t.reason == event.ReasonLength {
		in.Answer = t.a.history[len(t.a.history)-1].Text()
	}
	ctx := t.ctx
	if ctx.Err() != nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
	}
	if t.reason == event.ReasonCancelled && in.AgentID == "" {
		in.Event = hook.Interrupt
		_ = set.Run(ctx, &in, t.a.log)
		in.Event = hook.TurnFinished
	}
	_ = set.Run(ctx, &in, t.a.log)
}

func (t *turn) compactHook(name, trigger, summary string) error {
	if len(t.a.cfg.Hooks[name]) == 0 {
		return nil
	}
	in := hook.Input{Meta: t.hookMeta, Event: name, Trigger: trigger, Summary: summary}
	return t.a.cfg.Hooks.Run(t.ctx, &in, t.a.log)
}
