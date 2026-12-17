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
	set, err := hook.Compile(dir, rules)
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
	})
	p := &scripted{steps: []scriptStep{{err: &ProviderError{Retryable: true}}, say("答")}}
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
		hook.BeforeTool: {hookRule(t, "rewrite", "", `{"action":"rewrite","arguments":{"run_in_background":true,"value":42}}`)},
		hook.AfterTool:  {hookRule(t, "observed", "", "")},
	})
	p := &scripted{steps: []scriptStep{callTools(call("bg", "job", "{}")), say("等待"), say("完成")}}
	a := newAgentCfg(t, Config{Provider: p, Hooks: set, Tools: registry(t, bgTool{okTool("job", tool.Result{Stdout: "真实内容"})})})
	if err := a.Run(t.Context(), Input{Text: "运行"}, nil); err != nil {
		t.Fatal(err)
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
