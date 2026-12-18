package rpc

import (
	"context"
	"errors"
	"testing"

	"github.com/shumengya/sprout/internal/workflow"
)

type testSessions struct{ archived string }

func (x *testSessions) Archive(path string) error { x.archived = path; return nil }
func (x *testSessions) Unarchive(path string) error {
	if path != x.archived {
		return errors.New("未找到")
	}
	x.archived = ""
	return nil
}
func (x *testSessions) ListArchived(all bool) ([]SessionInfo, error) {
	if x.archived != "" && all {
		return []SessionInfo{{Path: x.archived}}, nil
	}
	return nil, nil
}
func (x *testSessions) Targets(all bool) ([]SessionInfo, error) {
	if !all {
		return nil, errors.New("当前会话为空")
	}
	return []SessionInfo{{ID: "1", Path: "one"}, {ID: "2", Path: "two"}}, nil
}
func (x *testSessions) Title(ctx context.Context, path string) (string, error) {
	if path == "one" {
		return "第一条", nil
	}
	return "", errors.New("第二条失败")
}
func (x *testSessions) Tidy(ctx context.Context, progress func(int, int)) (workflow.TidyResult, error) {
	progress(0, 1)
	<-ctx.Done()
	return workflow.TidyResult{}, ctx.Err()
}

func TestSessionChoresAndArchive(t *testing.T) {
	h := start(t, &fakeBackend{})
	ops := &testSessions{}
	h.srv.Archives, h.srv.Titler, h.srv.Tidier = ops, ops, ops
	path := map[string]string{"path": "one"}
	options := map[string]bool{"all": true, "archived": true}
	h.request("session/archive", path, 0)
	if items := h.request("session/list", options, 0)["sessions"].([]any); len(items) != 1 {
		t.Fatal(items)
	}
	h.request("session/unarchive", path, 0)
	if items := h.request("session/list", options, 0)["sessions"].([]any); len(items) != 0 {
		t.Fatal(items)
	}
	h.request("session/title", nil, CodeSession)
	result := h.request("session/title", map[string]bool{"all": true}, 0)
	if result["names"].(map[string]any)["one"] != "第一条" || len(result["failed"].([]any)) != 1 {
		t.Fatal(result)
	}
	h.send(`{"jsonrpc":"2.0","id":1,"method":"session/tidy"}`)
	h.until(func(m map[string]any) bool { return m["method"] == "chore/progress" }, nil)
	h.request("session/archive", path, CodeBusy)
	h.request("session/rename", path, CodeBusy)
	if got := h.request("initialize", nil, 0)["chore"]; got != "整理会话" {
		t.Fatal(got)
	}
	h.send(`{"jsonrpc":"2.0","method":"turn/cancel"}`)
	if got := h.until(isResponse(1), nil); errCode(got) != CodeCancelled {
		t.Fatal(got)
	}
	if got := h.request("initialize", nil, 0)["chore"]; got != nil {
		t.Fatal(got)
	}
}
