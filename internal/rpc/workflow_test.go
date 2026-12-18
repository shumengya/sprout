package rpc

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/shumengya/sprout/internal/agent"
	"github.com/shumengya/sprout/internal/agent/event"
	"github.com/shumengya/sprout/internal/workflow"
)

type workflowBackend struct {
	*fakeBackend
	dir      string
	requests chan agent.Input
	answers  chan string
}

func (b *workflowBackend) Info() Info {
	i := b.fakeBackend.Info()
	i.DataDir = b.dir
	return i
}

func (b *workflowBackend) Run(ctx context.Context, in agent.Input, out event.Sink) error {
	b.requests <- in
	out.Emit(event.TurnStarted{Prompt: in.Text, PlanID: in.PlanID})
	select {
	case <-ctx.Done():
		out.Emit(event.TurnFinished{Reason: event.ReasonCancelled})
		return ctx.Err()
	case answer := <-b.answers:
		out.Emit(event.MessageCompleted{Content: answer})
		out.Emit(event.TurnFinished{Reason: event.ReasonStop})
		return nil
	}
}

func startWorkflowTest(t *testing.T) (*harness, *workflowBackend) {
	b := &workflowBackend{&fakeBackend{}, t.TempDir(), make(chan agent.Input, 1), make(chan string, 1)}
	return start(t, b), b
}

func (h *harness) request(method string, params any, wantCode int) map[string]any {
	h.t.Helper()
	msg, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 91, "method": method, "params": params})
	if err != nil {
		h.t.Fatal(err)
	}
	h.send(string(msg))
	resp := h.until(isResponse(91), nil)
	if errCode(resp) != wantCode {
		h.t.Fatalf("%s 响应：%v", method, resp)
	}
	result, _ := resp["result"].(map[string]any)
	return result
}

func TestGoalQueuesBeforeContinuing(t *testing.T) {
	h, b := startWorkflowTest(t)
	h.request("workflow/start", map[string]string{"kind": "goal", "text": "验证"}, 0)
	h.until(isEvent("turn.started", 1), nil)
	first := <-b.requests
	if !strings.Contains(first.Text, "第 1/10 轮") {
		t.Fatal(first.Text)
	}
	h.request("turn/queue", map[string]any{"text": "/demo 补充", "invokeSkill": true}, 0)
	b.answers <- "继续"
	h.until(isEvent("turn.finished", 1), nil)
	h.until(isEvent("turn.started", 2), nil)
	if in := <-b.requests; in.Text != "技能:demo:补充" {
		t.Fatal(in.Text)
	}
	b.answers <- "[GOAL_DONE]"
	h.until(isEvent("turn.finished", 2), nil)
	h.until(isEvent("turn.started", 3), nil)
	if in := <-b.requests; !strings.Contains(in.Text, "第 2/10 轮") {
		t.Fatal(in.Text)
	}
	b.answers <- "已验证\n[GOAL_DONE]"
	h.until(isEvent("turn.finished", 3), nil)
	if got := h.request("workflow/status", nil, 0)["workflow"]; got != nil {
		t.Fatal(got)
	}
}

func TestLoopTimerAndStopDoNotCancelUserTurn(t *testing.T) {
	h, b := startWorkflowTest(t)
	h.request("workflow/start", map[string]string{"kind": "loop", "text": "500ms 任务"}, CodeInvalidParams)
	h.request("workflow/start", map[string]string{"kind": "loop", "text": "1s 任务"}, 0)
	h.until(isEvent("turn.started", 1), nil)
	<-b.requests
	b.answers <- "等待"
	h.until(isEvent("turn.finished", 1), nil)
	h.until(isEvent("turn.started", 2), nil)
	<-b.requests
	b.answers <- "等待"
	h.until(isEvent("turn.finished", 2), nil)
	h.request("turn/start", map[string]string{"text": "/demo 普通输入"}, 0)
	h.until(isEvent("turn.started", 3), nil)
	if in := <-b.requests; in.Text != "/demo 普通输入" {
		t.Fatal(in.Text)
	}
	h.request("workflow/stop", map[string]string{"kind": "goal"}, CodeInvalidParams)
	h.request("workflow/stop", map[string]string{"kind": "loop"}, 0)
	b.answers <- "正常回答"
	done := h.until(isEvent("turn.finished", 3), nil)
	if done["params"].(map[string]any)["reason"] != event.ReasonStop {
		t.Fatal(done)
	}
}

func TestPlanRequiresMatchingDocumentAndSession(t *testing.T) {
	h, b := startWorkflowTest(t)
	h.request("workflow/start", map[string]string{"kind": "plan", "text": "调研"}, 0)
	h.until(isEvent("turn.started", 1), nil)
	in := <-b.requests
	if in.PlanID == "" || in.PlanContext == "" || in.Queued != nil {
		t.Fatal(in)
	}
	h.request("turn/queue", map[string]string{"text": "不能排队"}, CodeBusy)
	b.answers <- "# 初稿"
	h.until(isEvent("turn.finished", 1), nil)
	h.request("workflow/start", map[string]string{"kind": "goal", "text": "改动"}, CodeInvalidParams)
	plan := h.request("plan/read", nil, 0)
	if plan["text"] != "# 初稿\n" {
		t.Fatal(plan)
	}
	if err := os.WriteFile(plan["path"].(string), []byte("# 手改"), 0600); err != nil {
		t.Fatal(err)
	}
	h.request("plan/execute", plan, CodeInvalidParams)
	h.request("turn/start", map[string]string{"text": "再修订"}, 0)
	h.until(isEvent("turn.started", 2), nil)
	next := <-b.requests
	if next.PlanID != in.PlanID || !strings.Contains(next.PlanContext, "# 手改") {
		t.Fatal(next)
	}
	b.answers <- "# 修订"
	h.until(isEvent("turn.finished", 2), nil)
	plan = h.request("plan/read", nil, 0)
	h.request("plan/execute", map[string]any{"id": "different", "text": plan["text"]}, CodeInvalidParams)
	h.request("plan/execute", plan, 0)
	h.until(isEvent("turn.started", 3), nil)
	exec := <-b.requests
	if exec.PlanID != "" || !strings.Contains(exec.Text, "# 修订") || exec.Queued == nil {
		t.Fatal(exec)
	}
	h.request("plan/read", nil, CodeBusy)
	b.answers <- "完成"
	h.until(isEvent("turn.finished", 3), nil)
	h.request("plan/read", nil, CodeInvalidParams)
}

func TestWorkflowRestoreAndCronParse(t *testing.T) {
	b := &workflowBackend{fakeBackend: &fakeBackend{}, dir: t.TempDir()}
	s := NewServer(b, nil, nil)
	s.auto, _ = workflow.NewAuto("/loop", "1s 任务")
	s.RestoreWorkflow([]event.Event{event.TurnStarted{PlanID: "abc"}, event.TurnFinished{}})
	if s.auto != nil || s.plan == nil || s.plan.ID != "abc" {
		t.Fatal(s.workflowInfo())
	}
	s.RestoreWorkflow([]event.Event{event.TurnStarted{PlanID: "abc"}, event.TurnStarted{}})
	if s.workflowInfo() != nil {
		t.Fatal("普通轮次不应恢复计划")
	}
	h := start(t, &fakeBackend{})
	for text, method := range map[string]string{"daily 08:00 整理日报": "cron/create", "delete 3": "cron/delete"} {
		if got := h.request("cron/parse", map[string]string{"text": text}, 0); got["method"] != method {
			t.Fatal(got)
		}
	}
}
