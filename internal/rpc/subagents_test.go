package rpc

import (
	"context"
	"testing"

	"github.com/shumengya/sprout/internal/agent"
	"github.com/shumengya/sprout/internal/agent/event"
	"github.com/shumengya/sprout/internal/agent/subagent"
	"github.com/shumengya/sprout/internal/agent/tool"
)

func (f *fakeBackend) SubagentTypes() []SubagentType {
	return []SubagentType{{Name: "general", Source: "内置", Scope: "全局"}}
}

type taskBackend struct {
	fakeBackend
	ag *agent.Agent
}

func (b *taskBackend) Run(ctx context.Context, in agent.Input, sink event.Sink) error {
	return b.ag.Run(ctx, in, sink)
}

type taskProvider struct{}

func (taskProvider) Stream(ctx context.Context, r agent.Request, _ func(agent.Chunk) error) (agent.Response, error) {
	if r.Model == "child" {
		<-ctx.Done()
		return agent.Response{}, ctx.Err()
	}
	if len(r.Messages) == 1 {
		return agent.Response{Message: agent.Message{ToolCalls: []agent.ToolCall{{ID: "j", Name: "agent", Arguments: `{"description":"测试","prompt":"检查","run_in_background":true}`}}}}, nil
	}
	return agent.Response{Message: agent.NewTextMessage(agent.RoleAssistant, "已派出")}, nil
}

func TestSubagentCommandsAndIdleDelivery(t *testing.T) {
	reg := tool.NewRegistry()
	if err := reg.Register(subagent.New(reg, subagent.Builtins(), func(subagent.Request) (*subagent.Child, error) {
		a, err := agent.New(agent.Config{Model: "child", Provider: taskProvider{}})
		return &subagent.Child{Agent: a}, err
	})); err != nil {
		t.Fatal(err)
	}
	a, err := agent.New(agent.Config{Model: "main", Provider: taskProvider{}, Tools: reg})
	if err != nil {
		t.Fatal(err)
	}
	tasks := agent.NewSubagents(func() *agent.Agent { return a })
	defer tasks.Stop()
	h := start(t, &taskBackend{ag: a}, tasks)
	h.send(`{"jsonrpc":"2.0","id":1,"method":"turn/start","params":{"text":"派出"}}`)
	next := func() map[string]any {
		for {
			m := h.next()
			if m["method"] != "event" || m["params"].(map[string]any)["kind"] != "subagent" {
				return m
			}
		}
	}
	for {
		m := next()
		if m["method"] == "event" && m["params"].(map[string]any)["kind"] == "turn.finished" {
			break
		}
	}
	h.send(`{"jsonrpc":"2.0","id":2,"method":"subagent/list"}`)
	result := next()["result"].(map[string]any)
	if types := result["types"].([]any); len(types) != 1 || types[0].(map[string]any)["name"] != "general" {
		t.Fatal(types)
	}
	if list := result["tasks"].([]any); len(list) != 1 || list[0].(map[string]any)["id"] != "j" {
		t.Fatal(list)
	}
	h.send(`{"jsonrpc":"2.0","id":3,"method":"subagent/send","params":{"id":"j","text":"补充"}}`)
	if m := next(); m["error"] != nil {
		t.Fatal(m)
	}
	h.send(`{"jsonrpc":"2.0","id":4,"method":"subagent/cancel","params":{"id":"j"}}`)
	if m := next(); m["error"] != nil {
		t.Fatal(m)
	}
	if e := next()["params"].(map[string]any); e["kind"] != "background.finished" || e["turn"] != float64(0) || e["cancelled"] != true || e["id"] != "j" {
		t.Fatal(e)
	}
	h.send(`{"jsonrpc":"2.0","id":5,"method":"subagent/send","params":{"id":"j","text":"太迟"}}`)
	if m := next(); errCode(m) != CodeInvalidParams {
		t.Fatal(m)
	}
}
