package tui

import (
	"errors"
	"testing"
)

// fakeContexts 是可编程的上下文窗口替身。只用于测试。
type fakeContexts struct {
	cur    int
	setErr error
	sets   []string
}

func (f *fakeContexts) Current() int     { return f.cur }
func (f *fakeContexts) Describe() string { return "上下文窗口：400k（配置值）" }
func (f *fakeContexts) Choices() []ContextChoice {
	return []ContextChoice{{Value: "256k", Detail: "256000 tokens"}, {Value: "1m", Detail: "1000000 tokens", Current: f.cur == 1000000}}
}
func (f *fakeContexts) Set(arg string) (string, error) {
	f.sets = append(f.sets, arg)
	if f.setErr != nil {
		return "", f.setErr
	}
	f.cur = 1000000
	return "上下文窗口：400k → 1M", nil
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
	mustContain(t, plain(m), "上下文窗口：400k（配置值）")
	if len(c.sets) != 0 {
		t.Fatal("不带参数不应设置")
	}

	submit(m, "/context 1m")
	if len(c.sets) != 1 || c.sets[0] != "1m" || m.opts.Info.ContextWindow != 1000000 {
		t.Fatalf("sets=%v info=%d", c.sets, m.opts.Info.ContextWindow)
	}
	mustContain(t, plain(m), "上下文窗口：400k → 1M", "/1M")

	c.setErr = errors.New("看不懂")
	submit(m, "/context abc")
	mustContain(t, plain(m), "设置上下文窗口失败：看不懂")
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
	mustContain(t, plain(m), "当前不能设置上下文窗口")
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
