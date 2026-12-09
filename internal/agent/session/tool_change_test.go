package session

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/shumengya/sprout/internal/agent"
	"github.com/shumengya/sprout/internal/agent/event"
	"github.com/shumengya/sprout/internal/agent/tool"
)

// edit / write 的改动随 tool 记录落盘，恢复会话后 ToolFinished 里原样还原；不进模型看到的历史。
func TestToolChangeIsRecordedAndReplayed(t *testing.T) {
	change := &event.FileChange{Path: `D:\proj\a.go`, Added: 1, Removed: 1,
		Hunks: []event.DiffHunk{{OldStart: 3, NewStart: 3, Lines: []string{" a", "-b", "+c"}}}}
	edit := funcTool{name: "edit", run: func(context.Context) (tool.Result, error) {
		return tool.Result{Command: "edit a.go", Stdout: "已修改", Change: change}, nil
	}}
	prov := funcProvider(func(req agent.Request) agent.Response {
		if req.Messages[len(req.Messages)-1].Role == agent.RoleTool {
			return answer("改好了")
		}
		return calls("", agent.ToolCall{ID: "c1", Name: "edit", Arguments: "{}"})
	})
	rec := NewRecorder(t.TempDir(), Info{Provider: "p", Model: "m", Cwd: `D:\proj`, Tools: []string{"edit"}}, nil)
	ag, err := agent.New(agent.Config{Provider: prov, Model: "m", Recorder: rec, Tools: registryOf(t, edit), Retry: &agent.RetryPolicy{}})
	if err != nil {
		t.Fatal(err)
	}
	if err := ag.Run(context.Background(), agent.Input{Text: "改一下"}, nil); err != nil {
		t.Fatal(err)
	}
	rec.Close()

	for _, m := range ag.History() {
		if strings.Contains(m.Text(), "+c") {
			t.Fatalf("diff 不应进模型的历史: %q", m.Text())
		}
	}
	st, err := Load(rec.Path())
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range st.Events {
		if f, ok := e.(event.ToolFinished); ok {
			found = true
			if !reflect.DeepEqual(f.Change, change) {
				t.Errorf("重放的 Change = %+v，want %+v", f.Change, change)
			}
		}
	}
	if !found {
		t.Fatal("没有重放出 ToolFinished")
	}
}
