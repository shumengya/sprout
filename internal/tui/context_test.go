package tui

import (
	"errors"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// fakeContexts 是可编程的上下文窗口替身。只用于测试。
type fakeContexts struct {
	cur    int
	setErr error
	sets   []string
}

func (f *fakeContexts) Current() int { return f.cur }
func (f *fakeContexts) Usage() ContextReport {
	return ContextReport{Model: "p/m", Window: 100000, Budget: 80000, ModelWindow: 100000, Current: 30000, Estimated: 30000, Messages: 4,
		Parts: []ContextPart{{Name: "系统提示词", Tokens: 2000}, {Name: "AGENTS.md", Tokens: 0}, {Name: "技能目录", Tokens: 0}, {Name: "工具定义", Tokens: 8000}, {Name: "对话摘要", Tokens: 0},
			{Name: "用户消息", Tokens: 1000}, {Name: "助手回复", Tokens: 3000}, {Name: "思维链", Tokens: 0}, {Name: "工具调用", Tokens: 1000}, {Name: "工具结果", Tokens: 15000}, {Name: "图片", Tokens: 0}},
		Tools: []ContextPart{{Name: "bash", Tokens: 3000}, {Name: "edit", Tokens: 2000}}, ToolCount: 6}
}
func (f *fakeContexts) Choices() []ContextChoice {
	return []ContextChoice{{Value: "256k", Detail: "256000 tokens"}, {Value: "1m", Detail: "1000000 tokens", Current: f.cur == 1000000}}
}
func (f *fakeContexts) Set(arg string) (string, error) {
	f.sets = append(f.sets, arg)
	if f.setErr != nil {
		return "", f.setErr
	}
	f.cur = 1000000
	return "全局上下文上限：1M", nil
}

func contextModel(t *testing.T, c ContextWindows) *Model {
	info := testInfo
	info.ContextWindow = 400000
	return newSized(t, Options{Runner: scriptRunner(), Info: info, Contexts: c}, 100, 30)
}

func TestContextCmdDescribeAndSet(t *testing.T) {
	c := &fakeContexts{cur: 400000}
	m := contextModel(t, c)

	submit(m, "/context")
	if m.ctxPanel == nil || strings.Contains(m.content, "上下文占用") {
		t.Fatalf("应打开面板而不是写进对话区：panel=%v", m.ctxPanel != nil)
	}
	mustContain(t, plain(m), "上下文占用 · p/m · 4 条消息", "按任意键关闭", "当前占用  30k / 100k（30.0%）", "工具结果", "15k", "剩余可用", "压缩预留")
	if len(c.sets) != 0 {
		t.Fatal("不带参数不应设置")
	}
	m.Update(press('x', 0)) // 任意键关闭，这个键不进输入框
	if m.ctxPanel != nil || m.in.Value() != "" || strings.Contains(plain(m), "按任意键关闭") {
		t.Fatalf("按键后面板应关闭：panel=%v input=%q", m.ctxPanel != nil, m.in.Value())
	}

	submit(m, "/context 1m")
	if len(c.sets) != 1 || c.sets[0] != "1m" || m.opts.Info.ContextWindow != 1000000 {
		t.Fatalf("sets=%v info=%d", c.sets, m.opts.Info.ContextWindow)
	}
	mustContain(t, plain(m), "全局上下文上限：1M", "/1M")

	c.setErr = errors.New("看不懂")
	submit(m, "/context abc")
	mustContain(t, plain(m), "设置上下文上限失败：看不懂")
	if m.opts.Info.ContextWindow != 1000000 {
		t.Fatal("失败时信息栏不应变")
	}
}

func TestContextCmdRefusedWhileSwitching(t *testing.T) {
	c := &fakeContexts{cur: 400000}
	m := contextModel(t, c)
	m.switching = true
	submit(m, "/context 1m")
	if len(c.sets) != 0 || m.status == "" {
		t.Fatalf("切换中应拒绝：sets=%v status=%q", c.sets, m.status)
	}
}

func TestContextCmdUnavailable(t *testing.T) {
	m := contextModel(t, nil)
	submit(m, "/context 1m")
	mustContain(t, plain(m), "当前不能查看或设置上下文")
}

func TestContextSuggestions(t *testing.T) {
	c := &fakeContexts{cur: 1000000}
	m := contextModel(t, c)
	items, _ := m.suggestionsFor("/context ")
	if len(items) != 2 || items[0].value != "/context 256k" || !items[1].current {
		t.Fatalf("候选 = %+v", items)
	}
	if items, _ := m.suggestionsFor("/context 1"); len(items) != 1 || items[0].label != "1m" {
		t.Fatalf("前缀过滤 = %+v", items)
	}
}

// 生成中不统计：读历史要等这一轮结束，在界面线程里等会卡住整个界面。设置上限照常可以。
func TestContextUsageRefusedWhileBusy(t *testing.T) {
	c := &fakeContexts{cur: 400000}
	m := contextModel(t, c)
	m.running = true
	n := len(m.entries)
	submit(m, "/context")
	if len(m.entries) != n || m.status == "" {
		t.Fatalf("生成中应只给状态提示：entries %d → %d status=%q", n, len(m.entries), m.status)
	}
}

// 分布图：格子按累计值铺，各类按顺序配色、为 0 的不出现；窄终端里格子和图例上下排。
func TestContextPanelLayout(t *testing.T) {
	r := (&fakeContexts{}).Usage()
	wide := strings.Split(ansi.Strip(drawContext(&r, 100)), "\n")
	if len(wide) < ctxGridSide || !strings.Contains(wide[0], "■") || !strings.Contains(wide[0], "当前占用") {
		t.Fatalf("宽终端应左右排：\n%s", strings.Join(wide, "\n"))
	}
	full := strings.Join(wide, "\n")
	if strings.Count(full, "■") != 30+6 /* 图例里每类一个 */ || strings.Contains(full, "AGENTS.md") || strings.Contains(full, "思维链") {
		t.Errorf("格子或图例不对：\n%s", full)
	}
	// 压缩线 80k：30 格占用、50 格剩余、20 格预留。
	if strings.Count(full, "□") != 70+2 {
		t.Errorf("空格子数不对：\n%s", full)
	}
	mustContain(t, full, "自动压缩线 80k（窗口的 80%）", "最大的工具定义：bash 3k · edit 2k（共 6 个）", "/context 256k")

	narrow := strings.Split(ansi.Strip(drawContext(&r, 40)), "\n")
	if strings.Contains(narrow[0], "当前占用") || len(narrow) < ctxGridSide+8 {
		t.Errorf("窄终端应上下排：\n%s", strings.Join(narrow, "\n"))
	}
	for _, l := range narrow {
		if ansi.StringWidth(l) > 40 {
			t.Errorf("超宽：%q", l)
		}
	}
}
