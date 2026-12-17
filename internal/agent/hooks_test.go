package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/shumengya/sprout/internal/agent/event"
	"github.com/shumengya/sprout/internal/agent/hook"
	"github.com/shumengya/sprout/internal/agent/platform"
	"github.com/shumengya/sprout/internal/agent/tool"
)

// 用测试程序自身验证真实的进程、工作目录、stdin/stdout 和超时，不依赖脚本解释器。
func TestHookProcess(t *testing.T) {
	i := slices.Index(os.Args, "--")
	if i < 0 || len(os.Args) != i+4 || os.Args[i+1] != "sprout-hook-test" {
		return
	}
	args := os.Args[i+2:]
	data, err := io.ReadAll(os.Stdin)
	if err != nil || !json.Valid(data) {
		os.Exit(3)
	}
	if args[0] == "once" {
		if _, err := os.Stat(args[0]); err == nil {
			os.Exit(5)
		}
	}
	if err := os.WriteFile(args[0], data, 0600); err != nil {
		os.Exit(4)
	}
	switch args[1] {
	case "check-queue":
		var in hook.Input
		if err := json.Unmarshal(data, &in); err != nil {
			os.Exit(3)
		}
		if in.Prompt == "拒绝排队" {
			fmt.Print(`{"continue":false,"stopReason":"不可提交"}`)
		}
	case "exit2":
		fmt.Fprint(os.Stderr, "脚本拒绝了本次调用")
		os.Exit(2)
	case "sleep":
		time.Sleep(30 * time.Second)
	case "fail":
		fmt.Fprint(os.Stderr, "private-hook-stderr")
		os.Exit(6)
	case "flood":
		fmt.Print(strings.Repeat(" ", 2<<20))
	default:
		fmt.Print(args[1])
	}
	os.Exit(0)
}

func hookRule(t *testing.T, name, matcher, output string) hook.Rule {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return hook.Rule{Matcher: matcher, Command: exe, Args: []string{"-test.run=^TestHookProcess$", "--", "sprout-hook-test", name, output}}
}

func hookSet(t *testing.T, dir string, rules map[string][]hook.Rule) hook.Set {
	t.Helper()
	set, err := hook.Compile(dir, rules, platform.Shells{})
	if err != nil {
		t.Fatal(err)
	}
	return set
}

func readHook(t *testing.T, dir, name string) hook.Input {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	var in hook.Input
	if err := json.Unmarshal(b, &in); err != nil {
		t.Fatal(err)
	}
	return in
}

func TestHookToolChainAndDeny(t *testing.T) {
	dir := t.TempDir()
	set := hookSet(t, dir, map[string][]hook.Rule{
		hook.BeforeTool: {
			hookRule(t, "unmatched", "wri", `{"action":"deny"}`),
			hookRule(t, "blocked", "read", `{"action":"deny","reason":"只读限制"}`),
			hookRule(t, "first", "write|read", `{"action":"rewrite","arguments":{"path":"中间"}}`),
			hookRule(t, "second", "write", `{"action":"rewrite","arguments":{"path":"实际"}}`),
		},
		hook.AfterTool:    {hookRule(t, "observe-error", "*", "fail"), hookRule(t, "observed", "write", ""), hookRule(t, "never", "read", "")},
		hook.TurnFinished: {hookRule(t, "finished", "", `{}`)},
	})
	p := &scripted{steps: []scriptStep{callTools(call("1", "read", `{"run_in_background":true}`), call("2", "write", `{"path":"原始"}`)), say("完成")}}
	reg := registry(t, bgTool{fakeTool{name: "read", run: func(context.Context, json.RawMessage) (tool.Result, error) {
		t.Error("被拒绝的工具仍执行")
		return tool.Result{}, nil
	}}}, fakeTool{name: "write", run: func(_ context.Context, args json.RawMessage) (tool.Result, error) {
		if string(args) != `{"path":"实际"}` {
			t.Errorf("实参: %s", args)
		}
		return tool.Result{Stdout: "写入完成"}, nil
	}})
	a := newAgentCfg(t, Config{Provider: p, Tools: reg, Hooks: set, HookMeta: func() hook.Meta { return hook.Meta{SessionID: "s", AgentID: "child", Cwd: "project"} }})
	c := &collector{}
	if err := a.Run(t.Context(), Input{Text: "检查"}, c); err != nil {
		t.Fatal(err)
	}
	h := p.reqs[1].Messages
	if len(h) != 4 || h[1].ToolCalls[1].Arguments != `{"path":"原始"}` || h[2].ToolID != "1" || !strings.Contains(h[2].Text(), "只读限制") || h[3].ToolID != "2" || !strings.Contains(h[3].Text(), "写入完成") {
		t.Fatalf("调用与结果不配对: %+v", h)
	}
	for _, file := range []string{"unmatched", "never"} {
		if _, err := os.Stat(filepath.Join(dir, file)); !os.IsNotExist(err) {
			t.Errorf("不应触发 %s", file)
		}
	}
	if got := readHook(t, dir, "second"); string(got.Tool.Arguments) != `{"path":"中间"}` {
		t.Fatal(got)
	}
	obs := readHook(t, dir, "observed")
	end := readHook(t, dir, "finished")
	if obs.Result == nil || obs.Result.Background || !strings.Contains(obs.Result.Content, "写入完成") || obs.Tool.ID != "2" || obs.TurnID == "" || obs.Meta != end.Meta || end.SessionID != "s" || end.AgentID != "child" || end.Answer != "完成" || end.Reason != "stop" {
		t.Fatalf("观察结果: %+v, %+v", obs, end)
	}
	if !slices.ContainsFunc(c.events, func(e event.Event) bool {
		r, ok := e.(event.ToolRequested)
		return ok && r.Call.Arguments == `{"path":"实际"}`
	}) {
		t.Fatal("事件缺少实际参数")
	}
}

func TestHookModelRetryAndCancel(t *testing.T) {
	dir := t.TempDir()
	set := hookSet(t, dir, map[string][]hook.Rule{
		hook.BeforeModelRequest: {hookRule(t, "once", "", `{"appendSystem":"甲"}`), hookRule(t, "second", "", `{"appendSystem":"乙"}`)},
		hook.TurnFinished:       {hookRule(t, "end", "", "")},
		hook.Interrupt:          {hookGroup(t, "interrupted", "", "")},
		hook.PreModelRequest:    {hookGroup(t, "preModel", "", "")},
		hook.PostModelRequest:   {hookGroup(t, "postModel", "", "")},
	})
	success := say("答")
	success.hook = func(context.Context) {
		if failed := readHook(t, dir, "postModel"); failed.Status != "failed" || failed.TurnID != readHook(t, dir, "preModel").TurnID {
			t.Fatal(failed)
		}
	}
	success.resp.Usage = Usage{InputTokens: 8, OutputTokens: 2, TotalTokens: 10}
	p := &scripted{steps: []scriptStep{{err: &ProviderError{Retryable: true}}, success}}
	a := newAgentCfg(t, Config{Provider: p, Hooks: set, Retry: &RetryPolicy{MaxRetries: 1}})
	if err := a.Run(t.Context(), Input{Text: "问"}, nil); err != nil {
		t.Fatal(err)
	}
	if p.reqs[0].System != "SYS\n\n甲\n\n乙" || p.reqs[1].System != p.reqs[0].System || a.cfg.System != "SYS" || a.History()[0].Text() != "问" {
		t.Fatal(p.reqs)
	}
	in := readHook(t, dir, "second")
	if in.Prompt != "问" || in.AdditionalContext != "甲" {
		t.Fatal(in)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := a.Run(ctx, Input{Text: "取消"}, nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if post := readHook(t, dir, "postModel"); post.Status != "completed" || post.TokenUsage["total_tokens"] != 10 {
		t.Fatal(post)
	}
	if interrupt := readHook(t, dir, "interrupted"); interrupt.Reason != "cancelled" {
		t.Fatal(interrupt)
	}
	if end := readHook(t, dir, "end"); end.Reason != "cancelled" || end.TurnID == in.TurnID {
		t.Fatal(end)
	}
}

func TestHookFailuresStopOnlyAffectedOperation(t *testing.T) {
	for _, output := range []string{"fail", "flood", "sleep", `{"action":"typo"}`, `{"action":"rewrite","arguments":[]}`, `{"acton":"deny"}`, `{} {}`} {
		r := hookRule(t, "bad", "read", output)
		if output == "sleep" {
			r.Timeout = 80
		}
		set := hookSet(t, t.TempDir(), map[string][]hook.Rule{hook.BeforeTool: {r}})
		p := &scripted{steps: []scriptStep{callTools(call("a", "read", "{}")), say("继续")}}
		a := newAgentCfg(t, Config{Provider: p, Hooks: set, Tools: registry(t, okTool("read", tool.Result{Stdout: "不应执行"}))})
		if err := a.Run(t.Context(), Input{Text: "测试"}, nil); err != nil {
			t.Fatal(err)
		}
		got := p.reqs[1].Messages[2].Text()
		if !strings.Contains(got, "BeforeTool[0]") || strings.Contains(got, "private-hook-stderr") || output == "sleep" && !strings.Contains(got, "超时") {
			t.Errorf("%s: %s", output, got)
		}
	}
	p := &scripted{}
	set := hookSet(t, t.TempDir(), map[string][]hook.Rule{hook.BeforeModelRequest: {hookRule(t, "model", "", `{"action":"deny","reason":"拒绝发送"}`)}})
	a := newAgentCfg(t, Config{Provider: p, Hooks: set})
	c := &collector{}
	if err := a.Run(t.Context(), Input{Text: "测试"}, c); err == nil || !strings.Contains(err.Error(), "拒绝发送") || len(p.reqs) != 0 || c.finishedReason(t) != "error" {
		t.Fatal(err)
	}
}

func TestHookBackgroundRealResult(t *testing.T) {
	dir := t.TempDir()
	set := hookSet(t, dir, map[string][]hook.Rule{
		hook.BeforeTool:  {hookRule(t, "rewrite", "", `{"action":"rewrite","arguments":{"run_in_background":true,"value":42}}`)},
		hook.AfterTool:   {hookRule(t, "observed", "", "")},
		hook.PostToolUse: {hookGroup(t, "once", "^job$", `{"hookSpecificOutput":{"additionalContext":"背景补充"}}`)},
	})
	p := &scripted{steps: []scriptStep{callTools(call("bg", "job", "{}")), say("等待"), say("完成")}}
	a := newAgentCfg(t, Config{Provider: p, Hooks: set, Tools: registry(t, bgTool{okTool("job", tool.Result{Stdout: "真实内容"})})})
	if err := a.Run(t.Context(), Input{Text: "运行"}, nil); err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(a.History(), func(m Message) bool { return strings.Contains(m.Text(), "背景补充") }) {
		t.Fatal("后台 Hook 补充信息丢失")
	}
	if post := readHook(t, dir, "once"); !post.Result.Background || !strings.Contains(post.Result.Content, "真实内容") {
		t.Fatal(post)
	}
	in := readHook(t, dir, "observed")
	if !in.Result.Background || !strings.Contains(in.Result.Content, "真实内容") || string(in.Tool.Arguments) != `{"value":42}` {
		t.Fatalf("后台的真实结果: %+v %+v", in.Tool, in.Result)
	}
}

func TestHookCancelDuringDecisionPairsAllCalls(t *testing.T) {
	dir := t.TempDir()
	set := hookSet(t, dir, map[string][]hook.Rule{hook.BeforeTool: {hookRule(t, "running", "", "sleep")}})
	p := &scripted{steps: []scriptStep{callTools(call("1", "read", "{}"), call("2", "read", "{}"))}}
	a := newAgentCfg(t, Config{Provider: p, Hooks: set, Tools: registry(t, okTool("read", tool.Result{}))})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- a.Run(ctx, Input{Text: "检查"}, nil) }()
	deadline := time.Now().Add(4 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(dir, "running")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("命令未启动")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("取消没有终止 Hook")
	}
	h := a.History()
	if len(h) != 5 || h[2].ToolID != "1" || h[3].ToolID != "2" || h[2].Text() != cancelledToolReply || h[3].Text() != cancelledToolReply {
		t.Fatalf("取消后历史: %+v", h)
	}
}

func hookCommand(t *testing.T, file, output string) hook.Handler {
	t.Helper()
	r := hookRule(t, file, "", output)
	return hook.Handler{Type: "command", Command: r.Command, Args: r.Args}
}

func hookGroup(t *testing.T, file, matcher, output string) hook.Rule {
	t.Helper()
	return hook.Rule{Matcher: matcher, Hooks: []hook.Handler{hookCommand(t, file, output)}}
}

func hookWire(t *testing.T, dir, name string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	var in map[string]any
	if err := json.Unmarshal(data, &in); err != nil {
		t.Fatal(err)
	}
	return in
}

type aliasedHookTool struct{ fakeTool }

func (aliasedHookTool) Aliases() []string { return []string{"mcp__demo__query"} }

func TestHooksToolProtocol(t *testing.T) {
	dir := t.TempDir()
	set := hookSet(t, dir, map[string][]hook.Rule{
		hook.PreToolUse: {
			{Matcher: "^Read$", Sequential: true, Hooks: []hook.Handler{
				hookCommand(t, "before", `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"allow","updatedInput":{"file_path":"中间"}}}`),
				hookCommand(t, "second", `{"hookSpecificOutput":{"updatedInput":{"file_path":"实际"},"additionalContext":"前置提示"}}`),
			}},
			hookGroup(t, "deny", "^Bash$", "exit2"),
			hookGroup(t, "ask", "^Write$", `{"hookSpecificOutput":{"permissionDecision":"ask","permissionDecisionReason":"先确认"}}`),
			hookGroup(t, "mcp", "^mcp__demo__", `{"hookSpecificOutput":{"permissionDecision":"deny","permissionDecisionReason":"不查"}}`),
		},
		hook.PostToolUse:        {hookGroup(t, "success", "^read$", `{"hookSpecificOutput":{"hookEventName":"PostToolUse","additionalContext":"后置提示"}}`)},
		hook.PostToolUseFailure: {hookGroup(t, "failed", "^Edit$", `{"decision":"block","reason":"修复提示"}`)},
	})
	p := &scripted{steps: []scriptStep{callTools(call("a", "read", `{"path":"原始"}`), call("b", "bash", `{"run_in_background":true}`), call("c", "write", `{}`), call("d", "query", `{"path":"原参数"}`), call("e", "edit", `{}`)), say("好")}}
	blocked := func(name string) fakeTool {
		return fakeTool{name: name, run: func(context.Context, json.RawMessage) (tool.Result, error) {
			t.Errorf("拒绝的工具实际执行了: %s", name)
			return tool.Result{}, nil
		}}
	}
	reg := registry(t, fakeTool{name: "read", run: func(_ context.Context, args json.RawMessage) (tool.Result, error) {
		if string(args) != `{"path":"实际"}` {
			t.Errorf("实参: %s", args)
		}
		return tool.Result{Stdout: "工具内容"}, nil
	}}, bgTool{blocked("bash")}, blocked("write"), aliasedHookTool{blocked("query")}, okTool("edit", tool.Result{ExitCode: 3, Stderr: "错误正文"}))
	a := newAgentCfg(t, Config{Provider: p, Tools: reg, Hooks: set})
	if err := a.Run(t.Context(), Input{Text: "试试"}, nil); err != nil {
		t.Fatal(err)
	}
	first, second, post := hookWire(t, dir, "before"), hookWire(t, dir, "second"), hookWire(t, dir, "success")
	if first["tool_name"] != "Read" || first["tool_use_id"] != "a" || first["hook_event_name"] != "PreToolUse" || first["tool_input"].(map[string]any)["file_path"] != "原始" || second["tool_input"].(map[string]any)["file_path"] != "中间" || post["tool_input"].(map[string]any)["file_path"] != "实际" || !strings.Contains(post["tool_response"].(string), "工具内容") {
		t.Fatal(first, second, post)
	}
	if m := hookWire(t, dir, "mcp"); m["tool_name"] != "mcp__demo__query" || m["tool_input"].(map[string]any)["path"] != "原参数" {
		t.Fatal(m)
	}
	if f := readHook(t, dir, "failed"); f.Result.ExitCode != 3 || f.Error == "" || f.Event != hook.PostToolUseFailure {
		t.Fatal(f)
	}
	msgs := p.reqs[1].Messages
	if msgs[1].ToolCalls[0].Arguments != `{"path":"原始"}` || !strings.Contains(msgs[2].Text(), "后置提示") {
		t.Fatal(msgs)
	}
	for i, want := range []string{"前置提示", "脚本拒绝了本次调用", "先确认", "不查", "修复提示"} {
		if !strings.Contains(msgs[i+2].Text(), want) {
			t.Errorf("未收到 %s: %s", want, msgs[i+2].Text())
		}
	}
}

func TestHooksParallelDecisions(t *testing.T) {
	dir := t.TempDir()
	set := hookSet(t, dir, map[string][]hook.Rule{hook.PreToolUse: {{Hooks: []hook.Handler{
		hookCommand(t, "left", `{"hookSpecificOutput":{"updatedInput":{"command":"left"}}}`),
		hookCommand(t, "right", `{"hookSpecificOutput":{"updatedInput":{"command":"right"}}}`),
	}}}})
	a := newAgentCfg(t, Config{Provider: &scripted{}, Hooks: set})
	tr := &turn{a: a, ctx: t.Context()}
	_, _, err := tr.beforeTool(call("id", "bash", `{"command":"original"}`), okTool("bash", tool.Result{}))
	if err == nil || !strings.Contains(err.Error(), "冲突") {
		t.Fatal(err)
	}
	for _, name := range []string{"left", "right"} {
		if got := readHook(t, dir, name); string(got.Tool.Arguments) != `{"command":"original"}` {
			t.Fatal(got)
		}
	}
}

func TestHooksUserPromptAndStop(t *testing.T) {
	dir := t.TempDir()
	set := hookSet(t, dir, map[string][]hook.Rule{
		hook.UserPromptSubmit: {hookGroup(t, "submission", "", `{"decision":"block","reason":"禁止提交"}`)},
	})
	p := &scripted{}
	a := newAgentCfg(t, Config{Provider: p, Hooks: set})
	c := &collector{}
	if err := a.Run(t.Context(), Input{Text: "不应保存", Images: []Image{{Data: "private"}}}, c); err == nil || !strings.Contains(err.Error(), "禁止提交") || len(p.reqs) != 0 {
		t.Fatal(err, p.reqs)
	}
	if in := readHook(t, dir, "submission"); in.Prompt != "不应保存" {
		t.Fatal(in)
	}
	b, _ := json.Marshal([]any{a.History(), c.events})
	if strings.Contains(string(b), "不应保存") || strings.Contains(string(b), "private") {
		t.Fatalf("原始消息泄漏: %s", b)
	}
	set = hookSet(t, dir, map[string][]hook.Rule{
		hook.UserPromptSubmit: {hookGroup(t, "once", "", "本轮资料")},
		hook.Stop:             {hookGroup(t, "stop", "", `{"decision":"block","reason":"再检查"}`)},
	})
	p = &scripted{steps: []scriptStep{say("第一次"), say("第二次"), say("第三次"), say("最后一次")}}
	a = newAgentCfg(t, Config{Provider: p, Hooks: set})
	c = &collector{}
	if err := a.Run(t.Context(), Input{Text: "继续"}, c); err != nil {
		t.Fatal(err)
	}
	stop := hookWire(t, dir, "stop")
	if len(p.reqs) != 4 || stop["stop_hook_active"] != true || stop["last_assistant_message"] != "最后一次" || p.reqs[3].System != "SYS\n\n本轮资料" || p.reqs[1].Messages[2].Text() != "[Stop Hook] 再检查" {
		t.Fatal(p.reqs, stop)
	}
	count := 0
	for _, ev := range c.events {
		if _, ok := ev.(event.UserQueued); ok {
			count++
		}
	}
	if count != 3 {
		t.Fatal(count)
	}
}

func TestHooksSessionAcrossAgentRebuildAndAsync(t *testing.T) {
	dir := t.TempDir()
	async := hookGroup(t, "async", "", "忽略异步输出")
	async.Hooks[0].Async = true
	set := hookSet(t, dir, map[string][]hook.Rule{
		hook.SessionStart:     {hookGroup(t, "once", "^startup$", "会话资料"), hookGroup(t, "resume", "^resume$", "恢复资料")},
		hook.SessionEnd:       {hookGroup(t, "end", "^clear$", "")},
		hook.PostModelRequest: {async},
	})
	var session hook.Session
	for i, want := range []string{"会话资料", "会话资料", "恢复资料"} {
		p := &scripted{steps: []scriptStep{say("ok")}}
		a := newAgentCfg(t, Config{Provider: p, Hooks: set, HookSession: &session})
		if err := a.Run(t.Context(), Input{Text: "hello"}, nil); err != nil || p.reqs[0].System != "SYS\n\n"+want {
			t.Fatal(err, p.reqs)
		}
		if i == 1 {
			session.End(set, "clear", "resume", a.log)
			if end := readHook(t, dir, "end"); end.Reason != "clear" {
				t.Fatal(end)
			}
			if obs := readHook(t, dir, "async"); obs.Status != "completed" {
				t.Fatal(obs)
			}
		} else if i == 2 {
			session.End(set, "other", "", a.log)
			if start := readHook(t, dir, "resume"); start.Source != "resume" {
				t.Fatal(start)
			}
		}
	}
}

func TestHooksCompact(t *testing.T) {
	dir := t.TempDir()
	set := hookSet(t, dir, map[string][]hook.Rule{
		hook.PreCompact:  {hookGroup(t, "manual", "manual", "exit2"), hookGroup(t, "auto", "auto", "")},
		hook.PostCompact: {hookGroup(t, "post", "auto", "")},
	})
	p := &scripted{steps: []scriptStep{say("整理后的摘要"), say("完成")}}
	a := newAgentCfg(t, Config{Provider: p, Hooks: set, ContextWindow: 800})
	a.Restore(textTurns(8, 100), "")
	if err := a.Compact(t.Context(), CompactOptions{}, nil); err == nil || len(p.reqs) != 0 || len(a.History()) != 16 {
		t.Fatal(err, p.reqs)
	}
	if err := a.Run(t.Context(), Input{Text: "继续"}, nil); err != nil {
		t.Fatal(err)
	}
	if pre, post := readHook(t, dir, "auto"), readHook(t, dir, "post"); pre.Trigger != "auto" || post.Summary != "整理后的摘要" || pre.TurnID != post.TurnID {
		t.Fatal(pre, post)
	}
}

func TestHooksQueuedPromptDoesNotLeak(t *testing.T) {
	dir := t.TempDir()
	set := hookSet(t, dir, map[string][]hook.Rule{hook.UserPromptSubmit: {hookGroup(t, "last", "", "check-queue")}})
	p := &scripted{steps: []scriptStep{callTools(call("id", "read", "{}")), say("完成")}}
	a := newAgentCfg(t, Config{Provider: p, Hooks: set, Tools: registry(t, okTool("read", tool.Result{}))})
	in := Input{Text: "第一次", Queued: func() []Input {
		return []Input{{Text: "拒绝排队", Images: []Image{{Data: "hidden-image"}}}, {Text: "正常排队"}}
	}}
	c := &collector{}
	if err := a.Run(t.Context(), in, c); err != nil {
		t.Fatal(err)
	}
	msgs := p.reqs[1].Messages
	if len(msgs) != 5 || !strings.Contains(msgs[3].Text(), "不可提交") || msgs[4].Text() != "正常排队" {
		t.Fatal(msgs)
	}
	b, err := json.Marshal([]any{msgs, c.events, a.History()})
	if err != nil || strings.Contains(string(b), "拒绝排队") || strings.Contains(string(b), "hidden-image") {
		t.Fatalf("排队输入泄漏: %s, %v", b, err)
	}
}
