package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/shumengya/sprout/internal/agent"
	"github.com/shumengya/sprout/internal/agent/event"
	"github.com/shumengya/sprout/internal/workflow"
)

func TestGoalThroughProgram(t *testing.T) {
	var prompts []string
	m := newProgModel(fakeRunner{run: func(_ context.Context, in agent.Input, sink event.Sink) error {
		prompts = append(prompts, in.Text)
		answer := "验证通过\r\n[GOAL_DONE]\n"
		if len(prompts) == 1 {
			sink.Emit(event.MessageCompleted{Content: "[GOAL_DONE]", ToolCalls: []event.ToolCall{{ID: "1"}}})
			answer = "尚未满足 [GOAL_DONE]，还要验证"
		}
		sink.Emit(event.MessageCompleted{Content: answer})
		sink.Emit(event.TurnFinished{Reason: event.ReasonStop})
		return nil
	}})
	m.in.SetValue("/goal 修好测试")
	runProgram(t, m, func(send func(tea.Msg)) { send(keyEnter) }, finishedOneTurn)
	if len(prompts) != 2 || m.auto != nil {
		t.Fatalf("目标应在第二轮结束，实际请求：%v", prompts)
	}
	for _, p := range prompts {
		mustContain(t, p, "修好测试", "实际验证", "[GOAL_DONE]", "[GOAL_BLOCKED]")
	}
	mustContain(t, plain(m), "第 2/10 轮", "模型报告目标已达成")
}

func TestGoalQueueAndLimit(t *testing.T) {
	m := newSized(t, Options{Runner: scriptRunner()}, 100, 32)
	submit(m, "/goal 推进")
	submit(m, "优先处理这条")
	apply(m, event.TurnFinished{Reason: event.ReasonStop})
	if !m.running || m.auto.Running || m.queue.count() != 0 {
		t.Fatal("应先处理用户队列")
	}
	apply(m, event.MessageCompleted{Content: "[GOAL_DONE]"}, event.TurnFinished{Reason: event.ReasonStop})
	for i := 2; i <= workflow.GoalLimit; i++ {
		if m.auto == nil || !m.auto.Running || m.auto.Round != i {
			t.Fatalf("应继续第 %d 轮，得到 %+v", i, m.auto)
		}
		apply(m, event.MessageCompleted{Content: "继续"}, event.TurnFinished{Reason: event.ReasonStop})
	}
	if m.auto != nil || m.running {
		t.Fatal("达到上限后仍在运行")
	}
	mustContain(t, plain(m), "尚未确认目标完成")
}

func TestAutoStopReasons(t *testing.T) {
	for _, tc := range []struct{ command, answer, reason string }{
		{"/goal 构建", "缺少依赖\n[GOAL_BLOCKED]", event.ReasonStop},
		{"/loop 5m 查看构建，完成后停止", "构建成功\n[LOOP_STOP]", event.ReasonStop},
		{"/goal 构建", "", event.ReasonError},
		{"/goal 构建", "", event.ReasonCancelled},
		{"/loop 1s 检查", "", event.ReasonLength},
		{"/loop 1s 检查", "", event.ReasonMaxSteps},
	} {
		m := newSized(t, Options{Runner: scriptRunner()}, 100, 30)
		submit(m, tc.command)
		apply(m, event.MessageCompleted{Content: tc.answer}, event.TurnFinished{Reason: tc.reason})
		if m.auto != nil || m.running || m.turn != 1 {
			t.Errorf("%+v 未在第一轮停止", tc)
		}
	}
}

func TestLoopTimingAndOrdinaryTurn(t *testing.T) {
	m := newSized(t, Options{Runner: scriptRunner()}, 110, 32)
	clk := withClock(m)
	submit(m, "/loop 1m30s 检查 进度")
	clk.add(3 * time.Minute)
	m.Update(resourceMsg{})
	if m.turn != 1 || !m.running {
		t.Fatal("应立即执行一次，且不重叠")
	}
	apply(m, event.TurnFinished{Reason: event.ReasonStop})
	clk.add(89 * time.Second)
	submit(m, "/loop status")
	mustContain(t, plain(m), "检查 进度", "1 秒后再次执行", "/loop stop")
	submit(m, "普通问题")
	clk.add(10 * time.Minute)
	m.Update(resourceMsg{})
	if m.turn != 2 || m.auto.Running {
		t.Fatal("到点应等普通对话结束")
	}
	apply(m, event.MessageCompleted{Content: "[LOOP_STOP]"}, event.TurnFinished{Reason: event.ReasonStop})
	if m.turn != 3 || !m.auto.Running || m.auto.Round != 2 {
		t.Fatal("普通对话的输出不应停止任务")
	}
	apply(m, event.TurnFinished{Reason: event.ReasonStop})
	m.Update(resourceMsg{})
	if m.running {
		t.Fatal("不可补跑错过的周期")
	}
	m.Update(keyEsc)
	clk.add(time.Hour)
	m.Update(resourceMsg{})
	if m.auto != nil || m.turn != 3 {
		t.Fatal("等待时 Esc 应停止循环")
	}
}

func TestAutoStopCancelsOnlyOwnedTurn(t *testing.T) {
	m := newSized(t, Options{Runner: scriptRunner()}, 100, 30)
	submit(m, "/goal 任务")
	cancelled := false
	m.cancel = func() { cancelled = true }
	submit(m, "/loop stop")
	submit(m, "/loop 1s 新任务")
	if cancelled || m.auto.Name != "/goal" || m.turn != 1 {
		t.Fatal("另一命令不应替换或停止当前任务")
	}
	submit(m, "/goal stop")
	if !cancelled || m.auto != nil {
		t.Fatal("应取消目标轮次并清除任务")
	}
	apply(m, event.TurnFinished{Reason: event.ReasonStop})
	submit(m, "/loop 1s 查看进度")
	apply(m, event.TurnFinished{Reason: event.ReasonStop})
	submit(m, "普通问题")
	m.cancel = func() { t.Fatal("误取消了普通提问") }
	submit(m, "/loop stop")
	if !m.running || m.auto != nil {
		t.Fatal("应只停止循环")
	}
}

func TestLoopDoesNotFollowSession(t *testing.T) {
	for _, command := range []string{"/new", "/resume latest"} {
		m := sessionsModel(t, &fakeSessions{res: &Restored{Events: oldConversation()}})
		clk := withClock(m)
		submit(m, "/loop 1s 检查")
		apply(m, event.TurnFinished{Reason: event.ReasonStop})
		m.in.SetValue(command)
		_, cmd := m.Update(keyEnter)
		runCmd(m, cmd)
		clk.add(time.Minute)
		m.Update(resourceMsg{})
		if m.auto != nil || m.turn != 1 {
			t.Errorf("%s 后不应重新执行任务", command)
		}
	}
}

func TestLoopWaitsForPanelAndPreservesDraft(t *testing.T) {
	m := sessionsModel(t, &fakeSessions{})
	clk := withClock(m)
	submit(m, "/loop 30s 任务")
	apply(m, event.TurnFinished{Reason: event.ReasonStop})
	submit(m, "/resume")
	clk.add(time.Minute)
	m.Update(resourceMsg{})
	if m.running || m.browser == nil {
		t.Fatal("选择会话期间不应自动发起对话")
	}
	m.in.SetValue("未发送的草稿")
	m.Update(keyEsc)
	if !m.running || m.turn != 2 || m.in.Value() != "未发送的草稿" {
		t.Fatal("关闭面板后应恢复循环且不动输入框")
	}
}

func TestAutoUsageAndInvalidIntervals(t *testing.T) {
	for _, s := range []string{"/goal", "/goal status", "/loop", "/loop 5m", "/loop -1s x", "/loop 500ms x", "/loop 3 x"} {
		m := newSized(t, Options{Runner: scriptRunner()}, 100, 30)
		submit(m, s)
		if m.auto != nil || m.turn != 0 || !strings.Contains(plain(m), "用法") {
			t.Errorf("%q 不应启动任务，应给出用法", s)
		}
	}
	m := newSized(t, Options{Disabled: "未配置模型"}, 100, 30)
	submit(m, "/goal 编译")
	mustContain(t, plain(m), "无法发送：未配置模型")
	if m.auto != nil {
		t.Fatal("缺少模型时不应启动任务")
	}
}
