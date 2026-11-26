package tui

import (
	"context"
	"errors"
	"testing"

	tea "charm.land/bubbletea/v2"
)

type fakeTidier struct {
	res  TidyResult
	err  error
	hook func(ctx context.Context, progress func(int, int))
}

func (f *fakeTidier) Tidy(ctx context.Context, progress func(done, total int)) (TidyResult, error) {
	if f.hook != nil {
		f.hook(ctx, progress)
	}
	return f.res, f.err
}

// finishTidy 同步跑完 /tidy 的命令（和转圈动画打包在一起），把结果交回 Update。
func finishTidy(t *testing.T, m *Model, cmd tea.Cmd) {
	t.Helper()
	batch, ok := cmd().(tea.BatchMsg)
	if !ok {
		t.Fatal("/tidy 应和转圈动画一起返回")
	}
	for _, c := range batch {
		if msg, ok := c().(tidyDoneMsg); ok {
			m.Update(msg)
			return
		}
	}
	t.Fatal("没有收到 tidyDoneMsg")
}

func tidyModel(t *testing.T, f *fakeTidier) *Model {
	t.Helper()
	return newSized(t, Options{Runner: scriptRunner(), Tidier: f}, 120, 40)
}

// 进行中显示进度；结束后列出归档了哪些、怎么找回，以及失败项。
func TestTidyReportsArchived(t *testing.T) {
	var m *Model
	f := &fakeTidier{res: TidyResult{Candidates: 30, Checked: 30,
		Archived: []SessionInfo{{Prompt: "你好啊"}, {Prompt: "你是什么模型", Name: ""}},
		Failed:   []string{"第 21–30 个会话判断失败：429"}}}
	f.hook = func(_ context.Context, progress func(int, int)) {
		progress(20, 30)
		mustContain(t, plain(m), "整理会话 21/30", "Esc 取消")
	}
	m = tidyModel(t, f)
	m.in.SetValue("/tidy")
	_, cmd := m.Update(keyEnter)
	if !m.busy() {
		t.Fatal("整理期间应处于忙碌状态")
	}
	finishTidy(t, m, cmd)
	if m.busy() {
		t.Fatal("结束后应回到空闲")
	}
	mustContain(t, plain(m), "检查了 30 个会话，归档了 2 个", "你好啊", "你是什么模型", "Ctrl+O", "1 项失败", "429")
}

func TestTidyEdgeCases(t *testing.T) {
	m := tidyModel(t, &fakeTidier{})
	m.in.SetValue("/tidy")
	_, cmd := m.Update(keyEnter)
	finishTidy(t, m, cmd)
	mustContain(t, plain(m), "没有需要检查的会话")

	m = tidyModel(t, &fakeTidier{res: TidyResult{Candidates: 3, Checked: 3}})
	m.in.SetValue("/tidy")
	_, cmd = m.Update(keyEnter)
	finishTidy(t, m, cmd)
	mustContain(t, plain(m), "检查了 3 个会话，没有要归档的")

	m = tidyModel(t, &fakeTidier{err: errors.New("fastModel 无效")})
	m.in.SetValue("/tidy")
	_, cmd = m.Update(keyEnter)
	finishTidy(t, m, cmd)
	mustContain(t, plain(m), "整理会话失败：fastModel 无效")

	// 取消：说明还剩几个没检查。
	var mc *Model
	f := &fakeTidier{res: TidyResult{Candidates: 40, Checked: 20}}
	f.hook = func(context.Context, func(int, int)) { mc.Update(keyEsc) }
	mc = tidyModel(t, f)
	mc.in.SetValue("/tidy")
	_, cmd = mc.Update(keyEnter)
	finishTidy(t, mc, cmd)
	mustContain(t, plain(mc), "已取消，还有 20 个没检查")

	m = tidyModel(t, &fakeTidier{})
	submit(m, "/tidy now")
	mustContain(t, plain(m), "用法：/tidy")

	m = newSized(t, Options{Runner: scriptRunner()}, 120, 40)
	submit(m, "/tidy")
	mustContain(t, plain(m), "当前不能整理会话")
}
