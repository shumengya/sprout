package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/shumengya/sprout/internal/agent/event"
)

func TestProcessMemoryIsMergedIntoTheMemorySegment(t *testing.T) {
	m := newSized(t, Options{Runner: scriptRunner()}, 200, 24)
	if line := infoText(m, 0); strings.Contains(line, "内存") {
		t.Errorf("还没采样到时不显示内存: %q", line)
	}
	m.res = Resources{Mem: 63, CPU: 1, ProcMB: 48.4}
	if line := infoText(m, 0); !strings.Contains(line, "内存 63% · 48MB") {
		t.Errorf("整机占用后面应跟上进程自己的 MB: %q", line)
	}
	m.res.ProcMB = 2048
	if line := infoText(m, 0); !strings.Contains(line, "内存 63% · 2.0GB") {
		t.Errorf("超过 1024MB 应换成 GB: %q", line)
	}
	// 读不到进程内存时只写百分比，不留一个孤零零的分隔点。
	m.res.ProcMB = -1
	if line := infoText(m, 0); !strings.Contains(line, "内存 63%") || strings.Contains(line, "63% ·") {
		t.Errorf("没有进程内存时应只写百分比: %q", line)
	}
}

func TestOutputSpeedUsesTheLastCall(t *testing.T) {
	m := newSized(t, Options{Runner: scriptRunner()}, 200, 24)
	if line := infoText(m, 2); !strings.Contains(line, "速度 — token/s") {
		t.Errorf("没有数据时速度写占位符: %q", line)
	}
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	m.now = func() time.Time { return now }
	apply(m, event.MessageDelta{Text: "a"})
	now = now.Add(2 * time.Second)
	apply(m, event.MessageCompleted{Content: "a"}, event.Usage{OutputTokens: 100})
	if line := infoText(m, 2); !strings.Contains(line, "速度 50.0 token/s") {
		t.Errorf("100 token / 2 秒应是 50.0 token/s: %q", line)
	}
	// 非流式服务没有增量：保持上一次的值，不编造数字。
	apply(m, event.MessageCompleted{Content: "b"}, event.Usage{OutputTokens: 999})
	if line := infoText(m, 2); !strings.Contains(line, "速度 50.0 token/s") {
		t.Errorf("没有增量时应保持原值: %q", line)
	}
	// 速度在第三行，第二行不该再被它占位。
	if line := infoText(m, 1); strings.Contains(line, "速度") {
		t.Errorf("第二行不应显示速度: %q", line)
	}
}

// 有的网关攒完整段回答才把增量一次性吐出来：首个增量到完成只有几十毫秒，
// 不能按它算出上万 token/s，要按整次调用的时间算。
func TestOutputSpeedOfBurstStreamUsesTheWholeCall(t *testing.T) {
	m := newSized(t, Options{Runner: scriptRunner()}, 200, 40)
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	m.now = func() time.Time { return now }
	m.started, m.stats = now, turnStats{start: now}
	burst := func(wait time.Duration, output int) {
		now = now.Add(wait)
		apply(m, event.ReasoningDelta{Text: "想"})
		now = now.Add(100 * time.Millisecond)
		apply(m, event.MessageDelta{Text: "答"})
		now = now.Add(100 * time.Millisecond)
		apply(m, event.MessageCompleted{Content: "答"}, event.Usage{OutputTokens: output})
	}

	apply(m, event.TurnStarted{Prompt: "问"})
	burst(9800*time.Millisecond, 2000) // 请求发出 10 秒后完成
	if line := infoText(m, 2); !strings.Contains(line, "速度 200.0 token/s") {
		t.Errorf("2000 token / 整次调用 10 秒应是 200.0 token/s: %q", line)
	}
	// 工具执行的 5 秒不算；重试的退避也不算，请求是退避结束才重新发的。
	apply(m, event.ToolRequested{Call: event.ToolCall{ID: "t1", Name: "bash"}})
	now = now.Add(5 * time.Second)
	apply(m, event.ToolFinished{ID: "t1", Name: "bash"})
	now = now.Add(time.Second)
	apply(m, event.Retrying{Attempt: 1, Max: 7, Delay: 3 * time.Second, Reason: "503"})
	burst(3*time.Second+4800*time.Millisecond, 2000) // 重发 5 秒后完成
	if line := infoText(m, 2); !strings.Contains(line, "速度 400.0 token/s") {
		t.Errorf("2000 token / 重发后 5 秒应是 400.0 token/s: %q", line)
	}
	apply(m, event.TurnFinished{Reason: event.ReasonStop})
	if lines := statsLines(m); len(lines) != 1 || !strings.Contains(lines[0], " · 266.7 token/s · ") {
		t.Errorf("统计行应是 4000 token / 15 秒: %q", lines)
	}
}

// 把一个 agent 包成模型接口的网关：工具调用那几次报告输出 0 token，最后一次才报整轮的累计值。
// 累计的输出要除以这几次调用的时间之和，不能只除以最后一次的。
func TestOutputSpeedWaitsForTheCallThatReportsOutput(t *testing.T) {
	m := newSized(t, Options{Runner: scriptRunner()}, 200, 40)
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	m.now = func() time.Time { return now }
	m.started, m.stats = now, turnStats{start: now}

	apply(m, event.TurnStarted{Prompt: "问"})
	// 第一次调用 4 秒：有一句话，报告输出 0。
	now = now.Add(3900 * time.Millisecond)
	apply(m, event.MessageDelta{Text: "我来查"})
	now = now.Add(100 * time.Millisecond)
	apply(m, event.MessageCompleted{Content: "我来查", ToolCalls: []event.ToolCall{{ID: "t1", Name: "bash"}}}, event.Usage{InputTokens: 1000})
	if line := infoText(m, 2); !strings.Contains(line, "速度 — token/s") {
		t.Errorf("没报告输出时算不出速度: %q", line)
	}
	apply(m, event.ToolRequested{Call: event.ToolCall{ID: "t1", Name: "bash"}})
	now = now.Add(5 * time.Second)
	apply(m, event.ToolFinished{ID: "t1", Name: "bash"})
	// 第二次调用 2 秒：只有工具调用，没有增量，报告输出 0。
	now = now.Add(2 * time.Second)
	apply(m, event.MessageCompleted{ToolCalls: []event.ToolCall{{ID: "t2", Name: "bash"}}}, event.Usage{InputTokens: 1200})
	apply(m, event.ToolRequested{Call: event.ToolCall{ID: "t2", Name: "bash"}})
	now = now.Add(5 * time.Second)
	apply(m, event.ToolFinished{ID: "t2", Name: "bash"})
	// 第三次调用 4 秒：报告整轮累计的 2000 token。
	now = now.Add(3900 * time.Millisecond)
	apply(m, event.MessageDelta{Text: "好了"})
	now = now.Add(100 * time.Millisecond)
	apply(m, event.MessageCompleted{Content: "好了"}, event.Usage{InputTokens: 1400, OutputTokens: 2000})
	if line := infoText(m, 2); !strings.Contains(line, "速度 200.0 token/s") {
		t.Errorf("2000 token / 三次调用共 10 秒应是 200.0 token/s: %q", line)
	}
	apply(m, event.TurnFinished{Reason: event.ReasonStop})
	if lines := statsLines(m); len(lines) != 1 || !strings.Contains(lines[0], " · 200.0 token/s · ") {
		t.Errorf("统计行应是 2000 token / 10 秒: %q", lines)
	}

	// 没算完的时间不带进下一轮：上一轮被取消时留下的 4 秒不能算到这一轮头上。
	m.stats = turnStats{start: now}
	apply(m, event.TurnStarted{Prompt: "问"})
	now = now.Add(4 * time.Second)
	apply(m, event.MessageCompleted{ToolCalls: []event.ToolCall{{ID: "t3", Name: "bash"}}}, event.Usage{InputTokens: 1000})
	apply(m, event.TurnFinished{Reason: event.ReasonCancelled})
	m.stats = turnStats{start: now}
	apply(m, event.TurnStarted{Prompt: "问"})
	now = now.Add(1900 * time.Millisecond)
	apply(m, event.MessageDelta{Text: "好"})
	now = now.Add(100 * time.Millisecond)
	apply(m, event.MessageCompleted{Content: "好"}, event.Usage{InputTokens: 1000, OutputTokens: 2000})
	if line := infoText(m, 2); !strings.Contains(line, "速度 1000.0 token/s") {
		t.Errorf("2000 token / 这一轮的 2 秒应是 1000.0 token/s: %q", line)
	}
}

func TestGitSegmentShowsBranchAndCounts(t *testing.T) {
	m := newSized(t, Options{Runner: scriptRunner()}, 200, 24)
	if line := infoText(m, 2); strings.Contains(line, "Git") {
		t.Errorf("没读到时不显示 Git: %q", line)
	}
	m.git = GitInfo{Branch: "main", Added: 1, Modified: 2, Deleted: 3, OK: true}
	if line := infoText(m, 2); !strings.Contains(line, "Git main +1~2-3") {
		t.Errorf("应显示分支和新增/修改/删除数: %q", line)
	}
	// 有上游时在分支名后面带上领先 / 落后；为 0 的不写。
	m.git.Ahead, m.git.Behind = 7, 0
	if line := infoText(m, 2); !strings.Contains(line, "Git main ↑7 +1~2-3") {
		t.Errorf("应显示领先上游的提交数: %q", line)
	}
	m.git.Ahead, m.git.Behind = 0, 2
	if line := infoText(m, 2); !strings.Contains(line, "Git main ↓2 +1~2-3") {
		t.Errorf("应显示落后上游的提交数: %q", line)
	}
}

func TestGitTickStoresInfoAndSchedulesTheNext(t *testing.T) {
	calls := 0
	o := Options{Runner: scriptRunner(), Git: func() GitInfo { calls++; return GitInfo{Branch: "dev", OK: true} }}
	m := newSized(t, o, 200, 24)
	msg := m.gitCmd(0)()
	_, next := m.Update(msg)
	if calls != 1 || m.git.Branch != "dev" || next == nil {
		t.Errorf("calls=%d git=%+v next=%v", calls, m.git, next != nil)
	}
}
