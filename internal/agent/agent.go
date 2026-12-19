package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"slices"
	"sync"

	"github.com/shumengya/sprout/internal/agent/event"
	"github.com/shumengya/sprout/internal/agent/hook"
	"github.com/shumengya/sprout/internal/agent/tool"
)

// ErrMaxSteps 表示一轮里模型一直在调用工具，超过了 MaxSteps（仅在显式设置上限时发生）。
var ErrMaxSteps = errors.New("超过最大工具调用轮数")

// Config 是装配 Agent 所需的依赖，全部通过接口注入。
type Config struct {
	Provider        Provider
	Hooks           hook.Set
	Prompts         map[string]string
	HookSession     *hook.Session
	HookMeta        func() hook.Meta
	Model           string
	System          string
	Memory          func(plan bool) string
	Tools           *tool.Registry // 可为 nil，表示没有工具
	PlanRead        tool.Tool      // 计划模式专用的只读实现，不从普通工具表按名字放行
	MaxOutputTokens int
	// MaxTokensParam 是 Chat 协议里输出上限的参数名，空表示 max_tokens。
	MaxTokensParam string
	// Thinking 是初始的思考参数，之后可以用 SetThinking 随时调整。
	Thinking Thinking
	// MaxSteps > 0 时限制一轮里最多“模型调用 + 工具执行”的次数，超过后以 max_steps 结束本轮；
	// <= 0（默认）不限制。内核不设默认上限：正常任务动辄几十次工具调用，硬上限会掐断做了一半的工作。
	MaxSteps int
	// MaxParallelTools 是同一批 tool call 同时执行的上限：<= 0 取 DefaultMaxParallelTools，1 表示串行。
	// 工具的 Run 因此必须能被并发调用。
	MaxParallelTools int
	// Vision 表示模型支持图片输入。为 false 时，历史里的图片会被替换成占位文本，
	// 保证换到不支持视觉的模型后仍能继续对话，而不是被服务端拒掉整个请求。
	Vision bool
	// ContextWindow 是模型的上下文窗口（token）。> 0 时，历史接近窗口会自动压缩；0 表示未知，不主动压缩
	// （服务端报告超长时仍会压缩一次再重试）。之后可以用 SetContextWindow 随时调整。
	ContextWindow int
	Recorder      event.Sink // 可为 nil；与调用方的 sink 收到完全相同的事件，用于会话落盘
	// SavePath 给出 callID 这次调用保存完整输出的路径前缀，放进 tool.Call.SavePath；
	// nil 或返回空表示不保存，被截断的输出只剩头尾。
	SavePath func(callID string) string
	Retry    *RetryPolicy // nil 表示使用 DefaultRetry；&RetryPolicy{} 表示不重试
	Logger   *slog.Logger
}

// Agent 持有一个会话的对话历史。同一时刻只允许一个 Run 在执行。
type Agent struct {
	cfg        Config
	specs      []ToolSpec
	specTokens int
	retry      RetryPolicy
	log        *slog.Logger
	mu         sync.Mutex
	history    []Message
	// summary 是更早对话被压缩后的摘要，每次请求都附在系统提示词后面。
	summary string
	memory  string
	// 校准：服务端上一次报告的真实输入 token，以及当时的历史长度。之后只需估算新增的消息。
	calibTokens int
	calibLen    int

	// thinking 与 window 单独加锁：mu 在整轮 Run 期间都被持有，界面在生成中调整思考档位或上下文窗口不能被它卡住。
	thinkMu  sync.Mutex
	thinking Thinking
	window   int // 初值是 Config.ContextWindow，之后由 SetContextWindow 调整
}

// New 校验配置并生成 Agent。
func New(cfg Config) (*Agent, error) {
	if cfg.Provider == nil {
		return nil, errors.New("agent: 必须提供 Provider")
	}
	if cfg.Model == "" {
		return nil, errors.New("agent: 必须指定 Model")
	}
	if len(cfg.Hooks) > 0 && cfg.HookSession == nil {
		cfg.HookSession = &hook.Session{}
	}
	a := &Agent{cfg: cfg, log: cfg.Logger, retry: DefaultRetry, thinking: cfg.Thinking, window: cfg.ContextWindow}
	if cfg.Retry != nil {
		a.retry = *cfg.Retry
	}
	if a.log == nil {
		a.log = slog.New(slog.DiscardHandler)
	}
	a.setTools(cfg.Tools)
	return a, nil
}

func (a *Agent) setTools(reg *tool.Registry) {
	a.cfg.Tools, a.specs, a.specTokens = reg, nil, 0
	if reg != nil {
		for _, t := range reg.List() {
			params := t.Parameters()
			if tool.Background(t) {
				params = withBackgroundParam(params)
			}
			a.specs = append(a.specs, ToolSpec{Name: t.Name(), Description: t.Description(), Parameters: params})
			a.specTokens += estimateText(t.Name()) + estimateText(t.Description()) + estimateText(string(params))
		}
	}
}

// SetThinking 调整之后请求的思考参数。可以在 Run 进行中调用，从下一次模型请求开始生效。
func (a *Agent) SetThinking(t Thinking) {
	a.thinkMu.Lock()
	defer a.thinkMu.Unlock()
	a.thinking = t
}

// Thinking 返回当前的思考参数。
func (a *Agent) Thinking() Thinking {
	a.thinkMu.Lock()
	defer a.thinkMu.Unlock()
	return a.thinking
}

// SetContextWindow 调整上下文窗口（token，0 表示未知、不主动压缩）。可以在 Run 进行中调用，
// 从下一次压缩检查开始生效：调小后历史超出新预算的，下一次模型请求前就会自动压缩。
func (a *Agent) SetContextWindow(n int) {
	a.thinkMu.Lock()
	defer a.thinkMu.Unlock()
	a.window = n
}

// ContextWindow 返回当前的上下文窗口。
func (a *Agent) ContextWindow() int {
	a.thinkMu.Lock()
	defer a.thinkMu.Unlock()
	return a.window
}

// History 返回当前对话历史的副本（不含 system 提示词）。
func (a *Agent) History() []Message {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.history)
}

// Summary 返回当前的上下文摘要（没有压缩过则为空）。
func (a *Agent) Summary() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.summary
}

// Restore 用保存的历史和摘要替换当前状态，用于恢复会话。会等当前的 Run 结束后再生效。
func (a *Agent) Restore(history []Message, summary string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.history, a.summary = slices.Clone(history), summary
	a.resetCalibration()
}

// SetSystemPrompt 更新后，旧请求的 token 数不能再用来校准新提示词。
func (a *Agent) SetSystemPrompt(system string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.cfg.System = system
	a.resetCalibration()
}

func (t *turn) request() Request {
	a := t.a
	system := a.cfg.System + a.memory
	if a.summary != "" {
		system += "\n\n## 之前对话的摘要\n以下是更早对话的摘要（原文已因篇幅被压缩），请把它当作已发生的事实：\n" + a.summary
	}
	msgs := slices.Clone(a.history)
	if t.planContext != "" {
		// 压缩会同步调整 base；只改请求副本，不污染下一轮的历史或原始用户输入。
		m := &msgs[t.base]
		m.Content = append(slices.Clip(m.Content), TextBlock(t.planContext))
	}
	if !a.cfg.Vision {
		for i := range msgs {
			msgs[i] = msgs[i].WithoutImages("（图片已省略：当前模型不支持图片输入）")
		}
	}
	return Request{
		Model:           a.cfg.Model,
		System:          system,
		Messages:        msgs,
		Tools:           a.specs,
		MaxOutputTokens: a.cfg.MaxOutputTokens,
		MaxTokensParam:  a.cfg.MaxTokensParam,
		Thinking:        a.Thinking(),
	}
}

// Run 处理用户的一条输入（文字 + 可选的图片）：循环调用模型和工具，直到模型不再请求工具。
// 过程通过 sink（以及 Config.Recorder）以事件形式发出，每轮必定以一个 TurnFinished 结束。
//
// 返回值：nil 表示模型给出了最终答案；ctx 被取消时返回 ctx.Err()；其他失败返回对应的 error。
// 失败的一轮不会在历史里留下悬空的 tool call，之后可以继续 Run。
func (a *Agent) Run(ctx context.Context, in Input, sink event.Sink) (err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if in.PlanID != "" {
		// 在整轮锁内同时替换声明和派发入口，模型即使自行构造调用也拿不到普通工具。
		reg, specs, tokens := a.cfg.Tools, a.specs, a.specTokens
		defer func() {
			a.cfg.Tools, a.specs, a.specTokens = reg, specs, tokens
			a.resetCalibration()
		}()
		readonly := tool.NewRegistry()
		if a.cfg.PlanRead != nil {
			_ = readonly.Register(a.cfg.PlanRead)
		}
		a.setTools(readonly)
		a.specTokens += estimateText(in.PlanContext)
		a.resetCalibration()
	}

	a.refreshMemory(in.PlanID != "")
	out := event.Multi(sink, a.cfg.Recorder)
	if in.Subagents != nil {
		a.deliver(in.Subagents.bg, out)
	}
	t := &turn{a: a, ctx: ctx, out: out, subs: in.Subagents, child: in.child, base: len(a.history), reason: event.ReasonStop, queued: in.Queued,
		bg: newBackground(ctx), planContext: in.PlanContext}
	t.initHooks(in.PlanID != "")
	promptErr := t.submit(&in)
	t.out.Emit(event.TurnStarted{Prompt: in.Text, Images: eventImages(in.Images), PlanID: in.PlanID})
	if a.cfg.HookMeta != nil && len(a.cfg.Hooks) > 0 {
		meta := a.cfg.HookMeta()
		t.hookMeta.Transcript, t.hookMeta.AgentTranscript = meta.Transcript, meta.AgentTranscript
		if t.hookMeta.AgentID == "" {
			a.cfg.HookSession.SetTranscript(meta.Transcript)
		}
	}

	defer func() {
		r := recover()
		// 正常收尾时后台调用都已送达或终止，这里只释放 context；panic 时它们可能还在跑，等它们退出再作废整轮。
		t.bg.abort()
		if t.subs != nil {
			if r != nil || (t.reason != event.ReasonStop && t.reason != event.ReasonLength) {
				for _, id := range t.launched {
					_ = t.subs.Cancel(id)
				}
			}
			// 忙时进度通知可能已被读走；空闲后再检查一次尚未入历史的结果。
			if t.subs.bg.pending() {
				t.subs.bg.signal()
			}
		}
		if r != nil {
			// 程序错误：整轮作废，历史退回到本轮开始前，保证后续请求仍然合法。
			a.history = a.history[:t.base]
			a.resetCalibration()
			t.reason = event.ReasonError
			err = fmt.Errorf("内部错误: %v", r)
			a.log.Error("agent panic", "panic", r, "stack", string(debug.Stack()))
			t.out.Emit(event.Error{Message: err.Error()})
		}
		t.finishHooks()
		t.out.Emit(event.TurnFinished{Reason: t.reason})
	}()

	a.history = append(a.history, in.Message())
	if promptErr != nil {
		if ctx.Err() != nil {
			return t.cancelled()
		}
		return t.fail(promptErr)
	}
	return t.loop()
}
