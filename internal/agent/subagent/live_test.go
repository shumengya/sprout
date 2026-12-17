package subagent

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/shumengya/sprout/internal/agent"
	"github.com/shumengya/sprout/internal/agent/event"
	"github.com/shumengya/sprout/internal/agent/tool"
)

type liveProvider func(context.Context, agent.Request) (agent.Response, error)

func (p liveProvider) Stream(ctx context.Context, r agent.Request, _ func(agent.Chunk) error) (agent.Response, error) {
	return p(ctx, r)
}

func answer(s string) agent.Response {
	return agent.Response{Message: agent.NewTextMessage(agent.RoleAssistant, s), StopReason: agent.StopStop}
}

func TestSessionTasksAcrossTurns(t *testing.T) {
	release := make(chan struct{})
	childInputs := make(chan []agent.Message, 1)
	reg := tool.NewRegistry()
	tl := New(reg, Builtins(), func(r Request) (*Child, error) {
		child, err := agent.New(agent.Config{Model: "child", Provider: liveProvider(func(ctx context.Context, req agent.Request) (agent.Response, error) {
			if len(req.Messages) > 1 {
				childInputs <- req.Messages
				return answer("补充后的报告"), nil
			}
			var gate <-chan struct{}
			if r.CallID == "one" {
				gate = release
			}
			select {
			case <-gate:
				return answer("初稿"), nil
			case <-ctx.Done():
				return agent.Response{}, ctx.Err()
			case <-time.After(4 * time.Second):
				t.Error("主轮等待了子代理")
				return agent.Response{}, context.DeadlineExceeded
			}
		})})
		return &Child{Agent: child, Model: "p/child"}, err
	})
	if err := reg.Register(tl); err != nil {
		t.Fatal(err)
	}
	start := func(id string) agent.ToolCall {
		return agent.ToolCall{ID: id, Name: ToolName, Arguments: `{"prompt":"检查","description":"检查代码","run_in_background":true}`}
	}
	steps := 0
	parent := liveProvider(func(ctx context.Context, req agent.Request) (agent.Response, error) {
		steps++
		var calls []agent.ToolCall
		switch steps {
		case 1:
			calls = []agent.ToolCall{start("one"), start("two")}
		case 3:
			calls = []agent.ToolCall{{ID: "more", Name: ToolName, Arguments: `{"action":"send","task_id":"one","prompt":"再检查文档"}`}}
		case 5:
			calls = []agent.ToolCall{start("three")}
		default:
			return answer("主代理回复"), nil
		}
		return agent.Response{Message: agent.Message{ToolCalls: calls}, StopReason: agent.StopToolCalls}, nil
	})
	active, err := agent.New(agent.Config{Provider: parent, Tools: reg, Model: "parent"})
	if err != nil {
		t.Fatal(err)
	}
	tasks := agent.NewSubagents(func() *agent.Agent { return active })
	defer tasks.Stop()
	results := map[string]event.ToolFinished{}
	sink := event.SinkFunc(func(ev event.Event) {
		if e, ok := ev.(event.BackgroundFinished); ok {
			if _, dup := results[e.Result.ID]; dup {
				t.Fatal("重复报告")
			}
			results[e.Result.ID] = e.Result
		}
	})
	run := func(prompt string) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		if err := active.Run(ctx, agent.Input{Text: prompt, Subagents: tasks}, sink); err != nil {
			t.Fatal(err)
		}
	}
	run("派出两个任务")
	if len(tasks.List()) != 2 || len(results) != 0 {
		t.Fatalf("首轮结束: %+v %+v", tasks.List(), results)
	}
	if tasks.Send("missing", "x") == nil || tasks.Send("one", "  ") == nil || tasks.Cancel("missing") == nil {
		t.Fatal("没有拒绝无效操作")
	}
	if err := tasks.Send("one", "先检查实现"); err != nil {
		t.Fatal(err)
	}
	old := active
	active, err = agent.New(agent.Config{Provider: parent, Tools: reg, Model: "switched"})
	if err != nil {
		t.Fatal(err)
	}
	active.Restore(old.History(), old.Summary())
	run("补充任务")
	if steps != 4 || len(tasks.List()) != 2 {
		t.Fatalf("第二轮误等待或取消子代理: %d %+v", steps, tasks.List())
	}
	if err := tasks.Cancel("two"); err != nil {
		t.Fatal(err)
	}
	if tasks.Send("two", "x") == nil || len(tasks.List()) != 1 {
		t.Fatal("取消应只影响 two")
	}
	close(release)
	deadline := time.After(3 * time.Second)
	for len(results) < 2 {
		select {
		case <-tasks.Wake():
			tasks.Flush(sink)
		case <-deadline:
			t.Fatalf("报告未送达: %+v", results)
		}
	}
	tasks.Flush(sink)
	if !results["two"].Cancelled || results["one"].Stdout != "补充后的报告" || tasks.Send("one", "太迟了") == nil {
		t.Fatal(results)
	}
	select {
	case m := <-childInputs:
		if len(m) != 4 || m[1].Text() != "初稿" || m[2].Text() != "先检查实现" || m[3].Text() != "再检查文档" {
			t.Fatalf("补充顺序错误: %v", m)
		}
	default:
		t.Fatal("没有收到补充消息")
	}
	if len(old.History()) != 5 || len(active.History()) != 11 {
		t.Fatalf("报告写到了错误的 agent: %v", active.History())
	}
	run("准备切换会话")
	if !tasks.Stop() || len(tasks.List()) != 0 {
		t.Fatal("没有收回剩余任务")
	}
	h := active.History()
	if !strings.Contains(h[len(h)-1].Text(), "后台子代理已取消") {
		t.Fatal(h[len(h)-1])
	}
	active.Restore(nil, "")
	tasks.Flush(sink)
	if len(active.History()) != 0 {
		t.Fatal("结果串入新会话")
	}
}

func TestForegroundFollowUpAtToolBoundary(t *testing.T) {
	reg := parentRegistry(t, "read")
	var tasks *agent.Subagents
	var received string
	tl := New(reg, Builtins(), func(r Request) (*Child, error) {
		a, err := agent.New(agent.Config{Model: "child", Tools: r.Tools, Provider: liveProvider(func(ctx context.Context, req agent.Request) (agent.Response, error) {
			if len(req.Messages) == 1 {
				if tasks.Cancel("fg") == nil {
					t.Error("不应允许取消前台任务")
				}
				if err := tasks.Send("fg", "关注配置"); err != nil {
					t.Error(err)
				}
				return agent.Response{Message: agent.Message{ToolCalls: []agent.ToolCall{{ID: "r", Name: "read", Arguments: "{}"}}}}, nil
			}
			received = req.Messages[len(req.Messages)-1].Text()
			return answer("报告"), nil
		})})
		return &Child{Agent: a}, err
	})
	if err := reg.Register(tl); err != nil {
		t.Fatal(err)
	}
	a, err := agent.New(agent.Config{Model: "parent", Tools: reg, Provider: liveProvider(func(ctx context.Context, req agent.Request) (agent.Response, error) {
		if len(req.Messages) == 1 {
			return agent.Response{Message: agent.Message{ToolCalls: []agent.ToolCall{{ID: "fg", Name: ToolName, Arguments: `{"prompt":"查找"}`}}}}, nil
		}
		return answer("ok"), nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	tasks = agent.NewSubagents(func() *agent.Agent { return a })
	err = a.Run(t.Context(), agent.Input{Text: "查找", Subagents: tasks}, nil)
	if err != nil || received != "关注配置" || len(tasks.List()) != 0 {
		t.Fatal(err, received, tasks.List())
	}
}
