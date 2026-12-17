package agent

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"time"

	"github.com/shumengya/sprout/internal/agent/event"
	"github.com/shumengya/sprout/internal/agent/hook"
)

// 明确告诉模型实际参数有变化，但不把脚本生成的参数自动发送给模型。
const rewrittenNotice = "[BeforeTool Hook 已改写本次调用的参数，以下为实际执行结果。]\n"

func (t *turn) initHooks() {
	if len(t.a.cfg.Hooks) == 0 {
		return
	}
	if t.a.cfg.HookMeta != nil {
		t.hookMeta = t.a.cfg.HookMeta()
	}
	t.hookMeta.Model = t.a.cfg.Model
	t.hookMeta.TurnID = rand.Text()
}

// 每个逻辑请求只运行一次，不在网络重试时重复执行命令，也不改写历史或基础提示词。
func (t *turn) beforeModel() (string, error) {
	if len(t.a.cfg.Hooks[hook.BeforeModelRequest]) == 0 {
		return "", nil
	}
	in := hook.Input{Meta: t.hookMeta, Event: hook.BeforeModelRequest}
	for i := len(t.a.history) - 1; i >= 0; i-- {
		if t.a.history[i].Role == RoleUser {
			in.Prompt = t.a.history[i].Text()
			break
		}
	}
	err := t.a.cfg.Hooks.Run(t.ctx, &in, t.a.log)
	return in.AdditionalContext, err
}

func (t *turn) beforeTool(call ToolCall) (ToolCall, error) {
	if len(t.a.cfg.Hooks[hook.BeforeTool]) == 0 {
		return call, nil
	}
	in := hook.Input{Meta: t.hookMeta, Event: hook.BeforeTool, Tool: &hook.Tool{ID: call.ID, Name: call.Name, Arguments: json.RawMessage(call.Arguments)}}
	if err := t.a.cfg.Hooks.Run(t.ctx, &in, t.a.log); err != nil {
		return call, err
	}
	call.Arguments = string(in.Tool.Arguments)
	return call, nil
}

// 这里也可能是跨轮 worker，只读启动时捕获的元数据；不访问历史，不直接发事件。
func (t *turn) afterTool(ctx context.Context, call ToolCall, fin event.ToolFinished, content string, background bool) {
	if len(t.a.cfg.Hooks[hook.AfterTool]) == 0 {
		return
	}
	in := hook.Input{Meta: t.hookMeta, Event: hook.AfterTool, Tool: &hook.Tool{ID: call.ID, Name: call.Name, Arguments: json.RawMessage(call.Arguments)},
		Result: &hook.Result{Content: content, Error: fin.Err, ExitCode: fin.ExitCode, Cancelled: fin.Cancelled, TimedOut: fin.TimedOut, DurationMS: fin.Duration.Milliseconds(), Background: background}}
	_ = t.a.cfg.Hooks.Run(ctx, &in, t.a.log)
}

func (t *turn) finishHooks() {
	if len(t.a.cfg.Hooks[hook.TurnFinished]) == 0 {
		return
	}
	in := hook.Input{Meta: t.hookMeta, Event: hook.TurnFinished, Reason: t.reason}
	if t.reason == event.ReasonStop || t.reason == event.ReasonLength {
		in.Answer = t.a.history[len(t.a.history)-1].Text()
	}
	ctx := t.ctx
	if ctx.Err() != nil {
		// 取消也通知一次，但不能让一串退出命令长时间拖住 Ctrl+C。
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
	}
	_ = t.a.cfg.Hooks.Run(ctx, &in, t.a.log)
}
