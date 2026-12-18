package rpc

import (
	"context"
	"encoding/json"
	"io"
	"testing"

	"github.com/shumengya/sprout/internal/agent/event"
	"github.com/shumengya/sprout/internal/agent/memory"
	"github.com/shumengya/sprout/internal/workflow"
)

func TestMemoryEditsStayInScope(t *testing.T) {
	s := NewServer(&fakeBackend{}, io.Discard, nil)
	s.Memories = []memory.Scope{{Base: t.TempDir(), Label: "全局"}, {Base: t.TempDir(), Label: "项目"}}
	call := func(method, params string, want int) any {
		t.Helper()
		result, _, err := s.call(nil, "memory/"+method, json.RawMessage(params))
		if err == nil && want != 0 || err != nil && err.Code != want {
			t.Fatalf("%s %s: %v", method, params, err)
		}
		return result
	}
	call("save", `{"scope":"项目","name":"MEMORY.md","before":"","text":"项目约定"}`, 0)
	call("save", `{"scope":"项目","name":"MEMORY.md","before":"","text":"过期"}`, CodeSettings)
	call("save", `{"scope":"项目","name":"MEMORY.md","before":"项目约定"}`, CodeInvalidParams)
	call("read", `{"scope":"项目","name":"../AGENTS.md"}`, CodeInvalidParams)
	call("delete", `{"scope":"项目","name":"../settings.jsonc"}`, CodeInvalidParams)
	if got := call("read", `{"scope":"全局","name":"MEMORY.md"}`, 0).(map[string]string); got["text"] != "" {
		t.Fatal(got)
	}
	if got := call("read", `{"scope":"项目","name":"MEMORY.md"}`, 0).(map[string]string); got["text"] != "项目约定" {
		t.Fatal(got)
	}
	call("set", `{"scope":"全局","enabled":false}`, 0)
	call("set", `{"scope":"项目","auto":true}`, 0)
	scopes := call("list", `{}`, 0).(map[string]any)["scopes"].([]memoryScope)
	if scopes[0].Enabled || !scopes[1].Auto || !scopes[1].Enabled {
		t.Fatal(scopes)
	}
	call("delete", `{"scope":"项目","name":"MEMORY.md"}`, 0)
	if got := call("read", `{"scope":"项目","name":"MEMORY.md"}`, 0).(map[string]string); got["text"] != "" {
		t.Fatal(got)
	}
}

func TestMemoryOrganizeCancellable(t *testing.T) {
	h := start(t, &fakeBackend{})
	h.srv.Memories = []memory.Scope{{Label: "项目", Base: t.TempDir()}}
	h.srv.OrganizeMemory = func(ctx context.Context, scope memory.Scope) (workflow.MemoryReport, error) {
		<-ctx.Done()
		return workflow.MemoryReport{}, ctx.Err()
	}
	h.send(`{"jsonrpc":"2.0","id":1,"method":"memory/organize","params":{"scope":"项目"}}`)
	h.request("settings/reload", map[string]string{"kind": "skills"}, CodeBusy)
	h.send(`{"jsonrpc":"2.0","method":"turn/cancel"}`)
	if got := h.until(isResponse(1), nil); errCode(got) != CodeCancelled {
		t.Fatal(got)
	}
}

func TestSessionCostIncludesChildPriceAndResets(t *testing.T) {
	s := NewServer(&fakeBackend{}, io.Discard, nil)
	s.RestoreState([]event.Event{event.Usage{InputTokens: 1000}, event.Subagent{Price: &event.Price{Known: true, Input: 10, CacheRead: 1}, Event: event.Usage{InputTokens: 2000, CacheReadTokens: 1000}}})
	if got := s.cost.String(); got != "≥$0.0110" {
		t.Fatal(got)
	}
	s.RestoreState(nil)
	if got := s.cost.String(); got != "—" {
		t.Fatal(got)
	}
}
