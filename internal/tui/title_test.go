package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/shumengya/sprout/internal/agent"
)

// fakeTitler 返回固定的目标；names 按路径给出标题，errs 按路径给出错误。hook 在每次 Title 前调用。
type fakeTitler struct {
	targets []SessionInfo
	err     error
	names   map[string]string
	errs    map[string]error
	gotAll  []bool
	titled  []string
	hook    func(ctx context.Context)
}

func (f *fakeTitler) Targets(all bool) ([]SessionInfo, error) {
	f.gotAll = append(f.gotAll, all)
	return f.targets, f.err
}

func (f *fakeTitler) Title(ctx context.Context, path string) (string, error) {
	if f.hook != nil {
		f.hook(ctx)
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	f.titled = append(f.titled, path)
	return f.names[path], f.errs[path]
}

// finishTitle 同步跑完 /title 返回的命令（它和转圈动画打包在一起），把结果交回 Update。
func finishTitle(t *testing.T, m *Model, cmd tea.Cmd) {
	t.Helper()
	if cmd == nil {
		t.Fatal("/title 应返回异步命令")
	}
	batch, ok := cmd().(tea.BatchMsg)
	if !ok {
		t.Fatal("应和转圈动画一起返回")
	}
	for _, c := range batch {
		if msg, ok := c().(titleDoneMsg); ok {
			m.Update(msg)
			return
		}
	}
	t.Fatal("没有收到 titleDoneMsg")
}

func titleModel(t *testing.T, f *fakeTitler) *Model {
	t.Helper()
	return newSized(t, Options{Runner: scriptRunner(), Titler: f}, 120, 40)
}

func TestTitleCurrentSession(t *testing.T) {
	f := &fakeTitler{targets: []SessionInfo{{Path: "a.jsonl", Prompt: "面板删不掉技能", Current: true}},
		names: map[string]string{"a.jsonl": "给技能面板加删除"}}
	m := titleModel(t, f)
	m.in.SetValue("/title")
	_, cmd := m.Update(keyEnter)
	if !m.busy() {
		t.Fatal("起标题期间应处于忙碌状态")
	}
	mustContain(t, plain(m), "起标题", "Esc 取消")
	finishTitle(t, m, cmd)
	if m.busy() || len(f.gotAll) != 1 || f.gotAll[0] {
		t.Fatalf("busy=%v gotAll=%v", m.busy(), f.gotAll)
	}
	mustContain(t, plain(m), "已把当前会话命名为「给技能面板加删除」")
}

// 批量：成功的列出原提问 → 新名字，失败的列出原因并提示重试。
func TestTitleAllReportsEach(t *testing.T) {
	f := &fakeTitler{
		targets: []SessionInfo{{Path: "a", Prompt: "第一个会话的提问"}, {Path: "b", Prompt: "第二个会话的提问"}},
		names:   map[string]string{"a": "标题甲"},
		errs:    map[string]error{"b": errors.New("服务端 429")},
	}
	m := titleModel(t, f)
	m.in.SetValue("/title all")
	_, cmd := m.Update(keyEnter)
	finishTitle(t, m, cmd)
	if len(f.gotAll) != 1 || !f.gotAll[0] || len(f.titled) != 2 {
		t.Fatalf("gotAll=%v titled=%v", f.gotAll, f.titled)
	}
	mustContain(t, plain(m), "已为 1 个会话起标题", "第一个会话的提问 → 标题甲", "1 个失败", "第二个会话的提问：服务端 429")
}

// Esc 取消：进行中的那个不算失败，剩下的不再处理，提示还剩几个。
func TestTitleAllCancel(t *testing.T) {
	var m *Model
	f := &fakeTitler{targets: []SessionInfo{{Path: "a", Prompt: "p1"}, {Path: "b", Prompt: "p2"}, {Path: "c", Prompt: "p3"}},
		names: map[string]string{"a": "标题甲"}}
	calls := 0
	f.hook = func(context.Context) {
		if calls++; calls == 2 {
			m.Update(keyEsc) // 处理第二个时用户按了 Esc
		}
	}
	m = titleModel(t, f)
	m.in.SetValue("/title all")
	_, cmd := m.Update(keyEnter)
	finishTitle(t, m, cmd)
	if len(f.titled) != 1 {
		t.Fatalf("取消后不该继续: %v", f.titled)
	}
	s := plain(m)
	mustContain(t, s, "已为 1 个会话起标题（已取消，还有 2 个没处理）", "p1 → 标题甲")
	mustNotContain(t, s, "失败")
}

func TestTitleEdgeCases(t *testing.T) {
	m := titleModel(t, &fakeTitler{err: agent.ErrNothingToTitle})
	m.in.SetValue("/title")
	_, cmd := m.Update(keyEnter)
	finishTitle(t, m, cmd)
	mustContain(t, plain(m), "当前会话还没有对话")

	m = titleModel(t, &fakeTitler{})
	m.in.SetValue("/title all")
	_, cmd = m.Update(keyEnter)
	finishTitle(t, m, cmd)
	mustContain(t, plain(m), "没有还没起名的会话")

	m = titleModel(t, &fakeTitler{})
	submit(m, "/title foo")
	if m.busy() || !strings.Contains(plain(m), "用法：/title") {
		t.Error("未知参数应提示用法")
	}

	m = titleModel(t, &fakeTitler{})
	m.running = true
	submit(m, "/title")
	if m.titling != nil {
		t.Error("忙时不该开始起标题")
	}

	m = newSized(t, Options{Runner: scriptRunner()}, 120, 40)
	submit(m, "/title")
	mustContain(t, plain(m), "当前不能起标题")
}
