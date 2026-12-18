package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/shumengya/sprout/internal/agent"
	"github.com/shumengya/sprout/internal/agent/event"
	"github.com/shumengya/sprout/internal/workflow"
)

func TestPlanDiscussEditAndConfirm(t *testing.T) {
	dir := t.TempDir()
	var inputs []agent.Input
	r := fakeRunner{run: func(_ context.Context, in agent.Input, sink event.Sink) error {
		inputs = append(inputs, in)
		answer := []string{"# 初稿\n第一步", "# 修订\n只改文档", "执行完成"}[len(inputs)-1]
		sink.Emit(event.MessageCompleted{Content: answer})
		sink.Emit(event.TurnFinished{Reason: event.ReasonStop})
		return nil
	}}
	m := New(Options{Runner: r, Info: Info{DataDir: dir}})
	m.in.SetValue("/plan 调整文档")
	runProgram(t, m, func(send func(tea.Msg)) { send(keyEnter) }, finishedOneTurn)
	if m.plan == nil || m.popup == nil || m.popup.sel != 1 || len(inputs) != 1 || inputs[0].PlanID == "" || inputs[0].Queued != nil {
		t.Fatal("计划应只读并默认继续讨论", inputs)
	}
	path := filepath.Join(dir, "plans", inputs[0].PlanID+".md")
	if got, err := workflow.ReadPlan(path); err != nil || got != "# 初稿\n第一步\n" {
		t.Fatal(got, err)
	}
	m.Update(keyEnter)
	if m.running || m.plan == nil {
		t.Fatal("默认回车不能实施计划")
	}
	if err := os.WriteFile(path, []byte("# 人工修订\n不改代码"), 0600); err != nil {
		t.Fatal(err)
	}
	m.in.SetValue("只改文档")
	runProgram(t, m, func(send func(tea.Msg)) { send(keyEnter) }, func(m *Model) bool { return m.turn == 2 && !m.running })
	if inputs[1].PlanID != inputs[0].PlanID || !strings.Contains(inputs[1].PlanContext, "人工修订") || inputs[1].Text != "只改文档" {
		t.Fatal(inputs[1])
	}
	if got, err := workflow.ReadPlan(path); err != nil || got != "# 修订\n只改文档\n" {
		t.Fatal(got, err)
	}
	if err := os.WriteFile(path, []byte("# 最新版\n只改 README"), 0600); err != nil {
		t.Fatal(err)
	}
	m.Update(press(tea.KeyLeft, 0))
	_, cmd := m.Update(keyEnter)
	runCmd(m, cmd)
	if m.running || m.popup == nil || m.popup.sel != 1 || len(inputs) != 2 {
		t.Fatal("确认前文档被改动，应展示新版并重新确认")
	}
	runProgram(t, m, func(send func(tea.Msg)) { send(press(tea.KeyLeft, 0)); send(keyEnter) }, func(m *Model) bool { return m.turn == 3 && !m.running })
	if m.plan != nil || inputs[2].PlanID != "" || !strings.Contains(inputs[2].Text, "只改 README") {
		t.Fatal("应以重新确认的最新文档执行", inputs[2])
	}
}

func TestPlanPreservesDocument(t *testing.T) {
	for _, tc := range []struct{ name, reason, answer string }{
		{"外部编辑", event.ReasonStop, "# 模型版本"},
		{"取消", event.ReasonCancelled, "# 取消"},
		{"失败", event.ReasonError, "# 失败"},
		{"截断", event.ReasonLength, "# 半截"},
		{"非计划", event.ReasonStop, "请说明你的要求"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &workflow.Plan{Path: filepath.Join(t.TempDir(), "plan.md")}
			want := "# 原稿"
			if err := os.WriteFile(p.Path, []byte(want), 0600); err != nil {
				t.Fatal(err)
			}
			r := fakeRunner{run: func(_ context.Context, _ agent.Input, sink event.Sink) error {
				if tc.name == "外部编辑" {
					want = "# 保留手改"
					if err := os.WriteFile(p.Path, []byte(want), 0600); err != nil {
						t.Fatal(err)
					}
				}
				sink.Emit(event.MessageCompleted{Content: tc.answer})
				sink.Emit(event.TurnFinished{Reason: tc.reason})
				return nil
			}}
			p.Discuss(t.Context(), r, agent.Input{}, event.SinkFunc(func(event.Event) {}))
			if got, err := workflow.ReadPlan(p.Path); err != nil || got != want || p.Reviewed != "" {
				t.Fatal(got, err)
			}
		})
	}
}

func TestPlanCommandsAndResume(t *testing.T) {
	info := testInfo
	info.DataDir = t.TempDir()
	m := newSized(t, Options{Runner: scriptRunner(), Info: info, Sessions: &fakeSessions{}}, 110, 34)
	submit(m, "/plan")
	mustContain(t, plain(m), "计划模式", "只读", "plans")
	submit(m, "/goal 实施")
	submit(m, "/loop 1m 实施")
	if m.auto != nil || m.running {
		t.Fatal("计划模式不能启动自动任务")
	}
	submit(m, "制定计划")
	submit(m, "补充")
	if m.queue.count() != 0 || m.in.Value() != "补充" {
		t.Fatal("不能把讨论意见排到执行轮次")
	}
	m.Update(keyEsc)
	apply(m, event.TurnFinished{Reason: event.ReasonCancelled})
	if m.plan == nil || m.popup != nil {
		t.Fatal("Esc 应只取消本轮")
	}
	submit(m, "/plan stop")
	if m.plan != nil {
		t.Fatal("未退出计划模式")
	}
	events := []event.Event{event.TurnStarted{Prompt: "任务", PlanID: "abc"}, event.MessageCompleted{Content: "# 原文"}, event.TurnFinished{Reason: event.ReasonStop}}
	m.onResumed(resumeDoneMsg{res: &Restored{Events: events}})
	if m.plan == nil || m.plan.Path != filepath.Join(info.DataDir, "plans", "abc.md") || m.popup != nil || m.running {
		t.Fatal("恢复讨论不应弹窗或执行")
	}
	if err := m.plan.Save("", "# 修改版"); err != nil {
		t.Fatal(err)
	}
	m.in.SetValue("/plan run")
	_, cmd := m.Update(keyEnter)
	runCmd(m, cmd)
	if m.popup == nil || m.running || m.plan.Reviewed != "# 修改版" {
		t.Fatal("/plan run 应先读取文档并确认")
	}
	m.Update(keyEsc)
	submit(m, "/new")
	if m.plan != nil {
		t.Fatal("新会话不能保留计划状态")
	}
	m.replay([]event.Event{event.TurnStarted{PlanID: "../unsafe"}})
	if m.plan != nil {
		t.Fatal("不能信任会话里的路径")
	}
	submit(m, "/loop 1m 检查")
	submit(m, "/plan 任务")
	if m.plan != nil || m.auto == nil {
		t.Fatal("自动任务与计划互斥")
	}
}
