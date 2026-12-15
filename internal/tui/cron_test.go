package tui

import (
	"errors"
	"log/slog"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/shumengya/sprout/internal/cron"
)

func TestCronPanelAndCommands(t *testing.T) {
	dir := t.TempDir()
	s, err := cron.Open(t.Context(), dir, nil, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	m := newSized(t, Options{Runner: scriptRunner(), Cron: func(method string, req cron.Request) (cron.Result, error) { req.Cwd = dir; return s.Call(method, req) }}, 115, 36)
	key := func(k tea.KeyPressMsg) { _, cmd := m.Update(k); runCmd(m, cmd) }
	typeText(m, "/cron dai")
	m.Update(keyTab)
	if m.in.Value() != "/cron daily " {
		t.Fatal(m.in.Value())
	}
	typeText(m, "08:00 搜索今天的 AI 新闻")
	key(keyEnter)
	mustContain(t, plain(m), "已创建定时任务 #1", "daily 08:00", "下次")
	typeText(m, "/cron")
	key(keyEnter)
	if m.cronPick == nil || m.running {
		t.Fatal("应打开管理面板，不应占用对话")
	}
	mustContain(t, plain(m), "定时任务 · /cron", "搜索今天的 AI 新闻")
	key(press(tea.KeySpace, 0))
	if m.cronPick.jobs[0].Enabled {
		t.Fatal("未暂停")
	}
	key(press(tea.KeySpace, 0))
	if !m.cronPick.jobs[0].Enabled {
		t.Fatal("未恢复")
	}
	key(typed("d"))
	key(keyEnter)
	if len(m.cronPick.jobs) != 1 {
		t.Fatal("删除应默认取消")
	}
	key(typed("d"))
	key(typed("y"))
	if len(m.cronPick.jobs) != 0 {
		t.Fatal("确认后未删除")
	}
	key(keyEsc)
	if m.panelOpen() {
		t.Fatal("未关闭面板")
	}
	typeText(m, "/cron list")
	key(keyEnter)
	mustContain(t, plain(m), "定时任务（0）")
}

func TestCronNoDaemon(t *testing.T) {
	m := newSized(t, Options{Runner: scriptRunner(), Cron: func(string, cron.Request) (cron.Result, error) {
		return cron.Result{}, errors.New("请先执行 sprout serve start")
	}}, 100, 30)
	m.in.SetValue("/cron")
	_, cmd := m.Update(keyEnter)
	runCmd(m, cmd)
	if m.panelOpen() || m.running {
		t.Fatal("连接失败不应卡在面板或发给模型")
	}
	mustContain(t, plain(m), "sprout serve start")
}
