package session

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/shumengya/sprout/internal/agent"
	"github.com/shumengya/sprout/internal/agent/event"
	"github.com/shumengya/sprout/internal/agent/tool"
)

// signalSink 把事件转给 Recorder，写完指定工具的 ToolFinished 之后关闭 done。
type signalSink struct {
	rec  *Recorder
	id   string
	done chan struct{}
	once sync.Once
}

func (s *signalSink) Emit(e event.Event) {
	s.rec.Emit(e)
	if f, ok := e.(event.ToolFinished); ok && f.ID == s.id {
		s.once.Do(func() { close(s.done) })
	}
}

type kinds struct{ got []event.Kind }

func (k *kinds) Emit(e event.Event) { k.got = append(k.got, e.Kind()) }

func (k *kinds) count(kind event.Kind) int {
	n := 0
	for _, g := range k.got {
		if g == kind {
			n++
		}
	}
	return n
}

// 黄金对照：用真实 agent 跑一段对话并落盘，再重放，恢复出的历史和摘要必须与运行时逐条一致。
// 对话里同时有：并行工具（完成顺序与调用顺序相反）、思维链、很大的工具输出（触发裁剪）、
// 多轮长回答（触发摘要压缩）。任何一处重放规则和运行时不一致，这里都会露出来。
func TestReplayReproducesLiveHistoryExactly(t *testing.T) {
	// a 一直等到 b 的 ToolFinished 已经写进会话记录才返回，所以记录里 b 一定先于 a。
	// 不靠 sleep：用包装过的 Recorder 在写完 b 的记录后发信号，顺序是确定的。
	bRecorded := make(chan struct{})
	slowA := funcTool{name: "a", run: func(ctx context.Context) (tool.Result, error) {
		select {
		case <-bRecorded:
		case <-ctx.Done():
		}
		return tool.Result{Command: "a", Stdout: "A 的输出"}, nil
	}}
	fastB := funcTool{name: "b", run: func(context.Context) (tool.Result, error) {
		return tool.Result{Command: "b", Stdout: "B 的输出"}, nil
	}}
	huge := funcTool{name: "huge", run: func(context.Context) (tool.Result, error) {
		// 单独不超预算，但后面的短轮次会把它推到“最近 6 条”之外，那时它就成了裁剪的对象。
		return tool.Result{Command: "huge", Stdout: strings.Repeat("大", 2400)}, nil
	}}

	prov := funcProvider(func(req agent.Request) agent.Response {
		if isSummaryRequest(req) {
			return answer("这是压缩后的摘要")
		}
		last := req.Messages[len(req.Messages)-1]
		switch {
		case last.Role == agent.RoleUser && last.Text() == "并行":
			return calls("先同时跑两个", agent.ToolCall{ID: "ca", Name: "a", Arguments: "{}"}, agent.ToolCall{ID: "cb", Name: "b", Arguments: "{}"})
		case last.Role == agent.RoleUser && last.Text() == "大输出":
			return calls("", agent.ToolCall{ID: "ch", Name: "huge", Arguments: ""})
		case last.Role == agent.RoleTool:
			return answer("工具都跑完了：" + strings.Repeat("字", 120))
		}
		return agent.Response{Message: agent.Message{Reasoning: "想一想", Content: []agent.Block{agent.TextBlock(strings.Repeat("长回答", 20))}}, StopReason: agent.StopStop}
	})

	dir := t.TempDir()
	rec := NewRecorder(dir, Info{Provider: "p", Model: "m", Cwd: `D:\proj`, Tools: []string{"a", "b", "huge"}}, nil)
	// 窗口要让这段对话先触发裁剪、再触发摘要。内容几乎全是汉字，窗口大小随汉字的估算系数变；
	// 系数是 0.7、裁剪策略版本 2、预算按固定余量算（contextBudget）时 3000–4200 都成立，取中间值留余量。
	ag, err := agent.New(agent.Config{
		Provider: prov, Model: "m", System: "SYS", Recorder: &signalSink{rec: rec, id: "cb", done: bRecorded}, ContextWindow: 3600,
		Tools: registryOf(t, slowA, fastB, huge), Retry: &agent.RetryPolicy{},
	})
	if err != nil {
		t.Fatal(err)
	}

	var ev kinds
	questions := []string{"你好", "并行", "大输出"}
	for i := 1; i <= 40; i++ { // 先累积到越过预算触发裁剪，再继续累积触发摘要
		questions = append(questions, fmt.Sprintf("继续聊 %d", i))
	}
	for _, q := range questions {
		if err := ag.Run(context.Background(), agent.Input{Text: q}, &ev); err != nil {
			t.Fatalf("%q: %v", q, err)
		}
	}
	rec.Close()
	if ev.count(event.KindCompacted) == 0 {
		t.Fatal("测试前提不成立：这段对话应当触发过上下文压缩")
	}
	assertGoldenPremises(t, rec.Path())

	st, err := Load(rec.Path())
	if err != nil {
		t.Fatal(err)
	}
	live := ag.History()
	if len(st.History) != len(live) {
		t.Fatalf("历史条数不同：重放 %d，运行时 %d", len(st.History), len(live))
	}
	for i := range live {
		if !reflect.DeepEqual(st.History[i], live[i]) {
			t.Fatalf("第 %d 条不一致：\n重放:   %+v\n运行时: %+v", i, st.History[i], live[i])
		}
	}
	if st.Summary != ag.Summary() || st.Summary == "" {
		t.Errorf("摘要不一致：重放 %q，运行时 %q", st.Summary, ag.Summary())
	}
	if st.Turns != len(questions) || st.Skipped != 0 || st.ID == "" || st.Info.Model != "m" {
		t.Errorf("元信息不对: %+v", st)
	}
}

// assertGoldenPremises 确认黄金对照确实覆盖了它声称覆盖的场景。否则对照一致可能只是因为场景太简单。
func assertGoldenPremises(t *testing.T, path string) {
	t.Helper()
	modes := map[string]int{}
	var toolOrder []string
	for _, r := range readRecords(t, path) {
		switch r["type"] {
		case "compact":
			modes[r["mode"].(string)]++
		case "tool":
			if id := r["tool_call_id"].(string); id == "ca" || id == "cb" {
				toolOrder = append(toolOrder, id)
			}
		}
	}
	if modes["summary"] == 0 || modes["prune"] == 0 {
		t.Fatalf("前提不成立：应同时发生过裁剪和摘要，实际 %v", modes)
	}
	if len(toolOrder) != 2 || toolOrder[0] != "cb" {
		t.Fatalf("前提不成立：并行工具在日志里应是 b 先于 a（完成顺序），实际 %v", toolOrder)
	}
}

// 部分裁剪的重放：三个大输出里只裁了最旧的几个，最终历史里还留着没裁的。
// 重放必须按记录里的条数从最旧的开始裁同样多条，既不能多裁（照旧版本裁光），也不能少裁。
func TestReplayReappliesPartialPruneExactly(t *testing.T) {
	prov := funcProvider(func(req agent.Request) agent.Response {
		last := req.Messages[len(req.Messages)-1]
		if last.Role == agent.RoleUser && last.Text() == "大输出" {
			return calls("", agent.ToolCall{ID: "ch", Name: "huge", Arguments: "{}"})
		}
		return answer("好的：" + strings.Repeat("字", 30))
	})
	huge := funcTool{name: "huge", run: func(context.Context) (tool.Result, error) {
		return tool.Result{Command: "huge", Stdout: strings.Repeat("大", 2400)}, nil
	}}
	dir := t.TempDir()
	rec := NewRecorder(dir, Info{Provider: "p", Model: "m", Cwd: `D:\proj3`}, nil)
	// 窗口要让三个大输出都攒下来之后才越线，且越线时裁掉最旧的一两个就够（策略版本 2 时 5200–6900 都成立）。
	ag, err := agent.New(agent.Config{
		Provider: prov, Model: "m", Recorder: rec, ContextWindow: 6000,
		Tools: registryOf(t, huge), Retry: &agent.RetryPolicy{},
	})
	if err != nil {
		t.Fatal(err)
	}
	var ev kinds
	questions := []string{"大输出", "大输出", "大输出"}
	for i := 1; i <= 7; i++ {
		questions = append(questions, fmt.Sprintf("短问题 %d", i))
	}
	for _, q := range questions {
		if err := ag.Run(context.Background(), agent.Input{Text: q}, &ev); err != nil {
			t.Fatal(err)
		}
	}
	rec.Close()

	modes := map[string]int{}
	for _, r := range readRecords(t, rec.Path()) {
		if r["type"] == "compact" {
			modes[r["mode"].(string)]++
		}
	}
	if modes["prune"] == 0 || modes["summary"] != 0 {
		t.Fatalf("前提不成立：应只发生裁剪、不发生摘要，实际 %v", modes)
	}
	pruned, kept := 0, 0
	for _, m := range ag.History() {
		switch {
		case m.Role != agent.RoleTool:
		case strings.Contains(m.Text(), "已裁剪以节省上下文"):
			pruned++
		case len([]rune(m.Text())) > 600:
			kept++
		}
	}
	if pruned == 0 || kept == 0 {
		t.Fatalf("前提不成立：应有被裁的、也应有够不上被裁而保留原文的大输出，实际 裁剪 %d 保留 %d", pruned, kept)
	}

	st, err := Load(rec.Path())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(st.History, ag.History()) {
		t.Fatalf("重放没有还原部分裁剪：\n重放:   %+v\n运行时: %+v", st.History, ag.History())
	}
}

// 分层摘要的重放：多次压缩后摘要被合并过，Compacted 事件带的是合并后的完整摘要，
// 重放直接采用它，恢复出的历史和摘要必须与运行时逐条一致。
func TestReplayReproducesLayeredSummaryExactly(t *testing.T) {
	summaries, merges := 0, 0
	prov := funcProvider(func(req agent.Request) agent.Response {
		switch {
		case isMergeRequest(req):
			merges++
			return answer(fmt.Sprintf("合并摘要%d", merges))
		case isSummaryRequest(req):
			summaries++
			return answer(fmt.Sprintf("摘要%d", summaries))
		}
		return answer("好的：" + strings.Repeat("字", 120))
	})
	dir := t.TempDir()
	rec := NewRecorder(dir, Info{Provider: "p", Model: "m", Cwd: `D:\proj4`}, nil)
	// 窗口很小，每隔三四轮就压缩一次，摘要层数很快越过上限。
	ag, err := agent.New(agent.Config{
		Provider: prov, Model: "m", Recorder: rec, ContextWindow: 700, Retry: &agent.RetryPolicy{},
	})
	if err != nil {
		t.Fatal(err)
	}
	var ev kinds
	for i := 1; i <= 40; i++ {
		if err := ag.Run(context.Background(), agent.Input{Text: fmt.Sprintf("继续聊 %d", i)}, &ev); err != nil {
			t.Fatal(err)
		}
	}
	rec.Close()

	// 前提：压缩次数多到摘要层数越过上限，合并确实发生过，且合并后的层数没有超限。
	if summaries < 4 || merges == 0 {
		t.Fatalf("前提不成立：应压缩过多次并合并过摘要，实际摘要 %d 次、合并 %d 次", summaries, merges)
	}
	const separators = 2 // 最多 3 层，层与层之间 2 段分隔文字（对应 agent 包的 maxSummaryLayers）
	if n := strings.Count(ag.Summary(), "（以上是较早的对话摘要，以下是之后的对话摘要）"); n == 0 || n > separators {
		t.Fatalf("前提不成立：运行时摘要应是 2~3 层，分隔文字出现 %d 次：%q", n, ag.Summary())
	}

	st, err := Load(rec.Path())
	if err != nil {
		t.Fatal(err)
	}
	if st.Summary != ag.Summary() {
		t.Errorf("摘要不一致：\n重放:   %q\n运行时: %q", st.Summary, ag.Summary())
	}
	if !reflect.DeepEqual(st.History, ag.History()) {
		t.Fatalf("历史不一致：\n重放:   %+v\n运行时: %+v", st.History, ag.History())
	}
}

// 手动压缩（/compact）发生在两轮之间，把全部历史换成摘要。落盘后重放必须得到同样的历史和摘要，
// 并且事件里的 Manual 标记不能丢，否则恢复会话后界面会把它当成自动压缩来描述。
func TestReplayReproducesManualCompactExactly(t *testing.T) {
	prov := funcProvider(func(req agent.Request) agent.Response {
		if isSummaryRequest(req) {
			return answer("手动摘要")
		}
		return answer("好的：" + strings.Repeat("字", 20))
	})
	dir := t.TempDir()
	rec := NewRecorder(dir, Info{Provider: "p", Model: "m", Cwd: `D:\proj5`}, nil)
	ag, err := agent.New(agent.Config{Provider: prov, Model: "m", Recorder: rec, Retry: &agent.RetryPolicy{}})
	if err != nil {
		t.Fatal(err)
	}
	var ev kinds
	run := func(q string) {
		t.Helper()
		if err := ag.Run(context.Background(), agent.Input{Text: q}, &ev); err != nil {
			t.Fatal(err)
		}
	}
	run("第一个问题")
	run("第二个问题")
	if err := ag.Compact(context.Background(), agent.CompactOptions{}, &ev); err != nil {
		t.Fatal(err)
	}
	run("压缩之后的问题") // 压缩后接着聊，历史里只剩这一轮
	rec.Close()

	manual := 0
	for _, r := range readRecords(t, rec.Path()) {
		if r["type"] == "compact" && r["manual"] == true {
			manual++
		}
	}
	if manual != 1 {
		t.Fatalf("前提不成立：会话里应有一条 manual 为 true 的压缩记录，实际 %d 条", manual)
	}

	st, err := Load(rec.Path())
	if err != nil {
		t.Fatal(err)
	}
	if st.Summary != "手动摘要" || st.Summary != ag.Summary() {
		t.Errorf("摘要不一致：重放 %q，运行时 %q", st.Summary, ag.Summary())
	}
	if !reflect.DeepEqual(st.History, ag.History()) {
		t.Fatalf("历史不一致：\n重放:   %+v\n运行时: %+v", st.History, ag.History())
	}
	if len(st.History) != 2 || st.History[0].Text() != "压缩之后的问题" {
		t.Errorf("压缩之后历史里应只有最后一轮: %+v", st.History)
	}
	var got *event.Compacted
	for _, e := range st.Events {
		if c, ok := e.(event.Compacted); ok {
			got = &c
		}
	}
	if got == nil || !got.Manual || got.Mode != event.CompactSummary || got.Summary != "手动摘要" || got.Dropped != 4 {
		t.Errorf("重放出的压缩事件不对: %+v", got)
	}
	if st.Turns != 3 {
		t.Errorf("手动压缩不是一轮，轮数应为 3，实际 %d", st.Turns)
	}
}

// 保留最近一轮的手动压缩（/compact -k）：记录里的 dropped 是被摘要替代的条数，重放丢掉同样多条，
// 留下的最近一轮原文与运行时一致。
func TestReplayReproducesKeepLastManualCompactExactly(t *testing.T) {
	prov := funcProvider(func(req agent.Request) agent.Response {
		if isSummaryRequest(req) {
			return answer("前面的摘要")
		}
		return answer("好的：" + strings.Repeat("字", 20))
	})
	dir := t.TempDir()
	rec := NewRecorder(dir, Info{Provider: "p", Model: "m", Cwd: `D:\proj7`}, nil)
	ag, err := agent.New(agent.Config{Provider: prov, Model: "m", Recorder: rec, Retry: &agent.RetryPolicy{}})
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"第一个问题", "第二个问题", "第三个问题"} {
		if err := ag.Run(context.Background(), agent.Input{Text: q}, &kinds{}); err != nil {
			t.Fatal(err)
		}
	}
	if err := ag.Compact(context.Background(), agent.CompactOptions{KeepLast: true}, &kinds{}); err != nil {
		t.Fatal(err)
	}
	if err := ag.Run(context.Background(), agent.Input{Text: "压缩之后的问题"}, &kinds{}); err != nil {
		t.Fatal(err)
	}
	rec.Close()

	st, err := Load(rec.Path())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(st.History, ag.History()) || st.Summary != ag.Summary() {
		t.Fatalf("重放不一致：\n重放:   %+v %q\n运行时: %+v %q", st.History, st.Summary, ag.History(), ag.Summary())
	}
	if len(st.History) != 4 || st.History[0].Text() != "第三个问题" || st.History[2].Text() != "压缩之后的问题" {
		t.Errorf("应保留压缩前的最后一轮和之后的新一轮: %+v", st.History)
	}
}

// 旧版本写下的 prune 记录没有 prune_version：重放要按版本 1 的统一策略（只留开头 200 字符）裁，
// 不能套用现在按工具区分的策略，否则恢复出来的历史和当初模型看到的不一样。
func TestReplayLegacyPruneRecordUsesTheOldRule(t *testing.T) {
	out := strings.Repeat("行\n", 500)
	path := filepath.Join(t.TempDir(), "legacy.jsonl")
	lines := []string{
		`{"type":"session","id":"s1","provider":"p","model":"m","cwd":"D:\\old"}`,
		`{"type":"user","content":"跑一下"}`,
		`{"type":"assistant","tool_calls":[{"id":"c1","name":"bash","arguments":"{}"}]}`,
		`{"type":"tool","tool_call_id":"c1","name":"bash","content":` + strconv.Quote(out) + `}`,
		`{"type":"assistant","content":"跑完了"}`,
		`{"type":"turn","reason":"stop"}`,
	}
	for i := 1; i <= 4; i++ { // 把工具输出挤出“最近 6 条”
		lines = append(lines, fmt.Sprintf(`{"type":"user","content":"问 %d"}`, i),
			fmt.Sprintf(`{"type":"assistant","content":"答 %d"}`, i), `{"type":"turn","reason":"stop"}`)
	}
	lines = append(lines, `{"type":"compact","mode":"prune","tokens_before":900,"tokens_after":300,"dropped":1}`)
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	st, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	want := string([]rune(out)[:200]) + "\n" + fmt.Sprintf("…[旧输出已裁剪以节省上下文，原文共 %d 字符]", len([]rune(out)))
	if got := st.History[2].Text(); got != want {
		t.Errorf("旧记录应按版本 1 重放:\n%q\n%q", got, want)
	}
}

// 手动压缩失败（摘要请求出错）：历史不动，但失败要记下来，恢复会话时界面还能看到当时发生过什么。
func TestReplayKeepsFailedManualCompactAsANoticeOnly(t *testing.T) {
	failing := false
	prov := funcProvider(func(req agent.Request) agent.Response {
		if isSummaryRequest(req) {
			failing = true
			return agent.Response{Message: agent.NewTextMessage(agent.RoleAssistant, "   "), StopReason: agent.StopStop} // 空摘要
		}
		return answer("好的")
	})
	dir := t.TempDir()
	rec := NewRecorder(dir, Info{Provider: "p", Model: "m", Cwd: `D:\proj6`}, nil)
	ag, err := agent.New(agent.Config{Provider: prov, Model: "m", Recorder: rec, Retry: &agent.RetryPolicy{}})
	if err != nil {
		t.Fatal(err)
	}
	var ev kinds
	if err := ag.Run(context.Background(), agent.Input{Text: "问题"}, &ev); err != nil {
		t.Fatal(err)
	}
	if err := ag.Compact(context.Background(), agent.CompactOptions{}, &ev); err == nil {
		t.Fatal("空摘要应当失败")
	}
	rec.Close()
	if !failing {
		t.Fatal("前提不成立：应当发出过摘要请求")
	}

	st, err := Load(rec.Path())
	if err != nil {
		t.Fatal(err)
	}
	if len(st.History) != 2 || st.Summary != "" {
		t.Errorf("失败的手动压缩不该动历史: %d 条，摘要 %q", len(st.History), st.Summary)
	}
	var got *event.Compacted
	for _, e := range st.Events {
		if c, ok := e.(event.Compacted); ok {
			got = &c
		}
	}
	if got == nil || !got.Manual || got.Err == "" || got.Dropped != 0 {
		t.Errorf("应保留一条带 Err 的手动压缩事件: %+v", got)
	}
}

// 专门覆盖“裁剪”的重放：对话在裁剪之后立刻结束，没有后续摘要把被裁剪的消息切掉，
// 所以最终历史里一定还留着被裁剪的那条，重放漏掉裁剪就会和运行时不一致。
func TestReplayReappliesPruneExactly(t *testing.T) {
	prov := funcProvider(func(req agent.Request) agent.Response {
		last := req.Messages[len(req.Messages)-1]
		if last.Role == agent.RoleUser && last.Text() == "大输出" {
			return calls("", agent.ToolCall{ID: "ch", Name: "huge", Arguments: "{}"})
		}
		return answer("好的：" + strings.Repeat("字", 30))
	})
	huge := funcTool{name: "huge", run: func(context.Context) (tool.Result, error) {
		return tool.Result{Command: "huge", Stdout: strings.Repeat("大", 2400)}, nil
	}}
	dir := t.TempDir()
	rec := NewRecorder(dir, Info{Provider: "p", Model: "m", Cwd: `D:\proj2`}, nil)
	// 窗口要让大输出被裁剪、但还不到要做摘要的程度。汉字估算系数是 0.7、裁剪策略版本 2 时 2300–2900 都成立，取中间值。
	ag, err := agent.New(agent.Config{
		Provider: prov, Model: "m", Recorder: rec, ContextWindow: 2600,
		Tools: registryOf(t, huge), Retry: &agent.RetryPolicy{},
	})
	if err != nil {
		t.Fatal(err)
	}
	var ev kinds
	questions := []string{"大输出"}
	for i := 1; i <= 18; i++ { // 把大输出挤出“最近 6 条”，并推过预算
		questions = append(questions, fmt.Sprintf("短问题 %d", i))
	}
	for _, q := range questions {
		if err := ag.Run(context.Background(), agent.Input{Text: q}, &ev); err != nil {
			t.Fatal(err)
		}
	}
	rec.Close()

	modes := map[string]int{}
	for _, r := range readRecords(t, rec.Path()) {
		if r["type"] == "compact" {
			modes[r["mode"].(string)]++
		}
	}
	if modes["prune"] == 0 || modes["summary"] != 0 {
		t.Fatalf("前提不成立：应只发生裁剪、不发生摘要，实际 %v", modes)
	}
	pruned := 0
	for _, m := range ag.History() {
		if m.Role == agent.RoleTool && strings.Contains(m.Text(), "已裁剪以节省上下文") {
			pruned++
		}
	}
	if pruned == 0 {
		t.Fatal("前提不成立：运行时历史里应有被裁剪的工具输出")
	}

	st, err := Load(rec.Path())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(st.History, ag.History()) {
		t.Fatalf("重放没有还原裁剪：\n重放:   %+v\n运行时: %+v", st.History, ag.History())
	}
}

// 一轮里十几次工具调用，中途在轮内切开做摘要：留下的历史前面补了这一轮用户消息的副本。
// 落盘后重放必须得到同样的历史和摘要，事件里的 SplitTurn 也不能丢。
func TestReplayReproducesSplitTurnCompactionExactly(t *testing.T) {
	edit := funcTool{name: "edit", run: func(context.Context) (tool.Result, error) {
		return tool.Result{Command: "edit", Stdout: strings.Repeat("出", 1000)}, nil
	}}
	id, step := 0, 0
	prov := funcProvider(func(req agent.Request) agent.Response {
		switch {
		case isMergeRequest(req):
			return answer("合并摘要")
		case isSummaryRequest(req):
			return answer("轮内摘要")
		}
		// 新的一轮：最后一条是用户原话（轮内切开后补上的用户消息在最前面，不会是最后一条）。
		if last := req.Messages[len(req.Messages)-1]; last.Role == agent.RoleUser && (last.Text() == "长任务" || last.Text() == "再来一轮") {
			step = 0
		}
		if step < 12 {
			id++
			step++
			return calls("", agent.ToolCall{ID: fmt.Sprintf("c%d", id), Name: "edit", Arguments: fmt.Sprintf(`{"path":"f%d.go"}`, id)})
		}
		return answer("完成")
	})
	dir := t.TempDir()
	rec := NewRecorder(dir, Info{Provider: "p", Model: "m", Cwd: `D:\proj-split`, Tools: []string{"edit"}}, nil)
	ag, err := agent.New(agent.Config{
		Provider: prov, Model: "m", System: "SYS", Recorder: rec, ContextWindow: 4000,
		Tools: registryOf(t, edit), Retry: &agent.RetryPolicy{},
	})
	if err != nil {
		t.Fatal(err)
	}
	var splits int
	sink := event.SinkFunc(func(e event.Event) {
		if c, ok := e.(event.Compacted); ok && c.SplitTurn && c.Err == "" {
			splits++
		}
	})
	for _, q := range []string{"长任务", "再来一轮"} {
		if err := ag.Run(context.Background(), agent.Input{Text: q}, sink); err != nil {
			t.Fatalf("%q: %v", q, err)
		}
	}
	rec.Close()
	if splits < 2 {
		t.Fatalf("前提不成立：两轮都应在轮内压缩过，实际 %d 次", splits)
	}

	st, err := Load(rec.Path())
	if err != nil {
		t.Fatal(err)
	}
	if st.Summary != ag.Summary() {
		t.Errorf("摘要不一致：\n重放:   %q\n运行时: %q", st.Summary, ag.Summary())
	}
	if !reflect.DeepEqual(st.History, ag.History()) {
		t.Fatalf("历史不一致：\n重放:   %+v\n运行时: %+v", st.History, ag.History())
	}
	n := 0
	for _, e := range st.Events {
		if c, ok := e.(event.Compacted); ok && c.SplitTurn {
			n++
		}
	}
	if n != splits {
		t.Errorf("重放出的 SplitTurn 事件 %d 个，运行时 %d 个", n, splits)
	}
}
