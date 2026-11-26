package tui

import (
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestListNavKeysAndWindow(t *testing.T) {
	var l listNav
	vim := navKeys{ctrl: true, vim: true}
	for _, k := range []string{"down", "j", "ctrl+n"} {
		if !l.key(k, 10, 3, vim) {
			t.Fatalf("%s 应算移动", k)
		}
	}
	if l.cursor != 3 {
		t.Fatalf("cursor = %d", l.cursor)
	}
	if l.key("j", 10, 3, navKeys{}) || l.key("ctrl+p", 10, 3, navKeys{}) {
		t.Error("没打开时字母键与 Ctrl+P 不该被占用")
	}
	l.key("end", 10, 3, vim)
	if l.cursor != 9 {
		t.Errorf("End 后 cursor = %d", l.cursor)
	}
	if from, to := l.window(10, 4); from != 6 || to != 10 {
		t.Errorf("光标在末尾时窗口 = [%d,%d)", from, to)
	}
	l.key("pgup", 10, 3, vim) // 6：仍在窗口里，窗口不动
	if from, _ := l.window(10, 4); from != 6 {
		t.Errorf("光标没移出窗口时不该滚动，from = %d", from)
	}
	l.key("home", 10, 3, vim)
	if from, to := l.window(10, 4); from != 0 || to != 4 {
		t.Errorf("Home 后窗口 = [%d,%d)", from, to)
	}
	// 列表变短：光标收回范围内。
	l.cursor = 8
	if from, to := l.window(2, 4); l.cursor != 1 || from != 0 || to != 2 {
		t.Errorf("变短后 cursor=%d 窗口=[%d,%d)", l.cursor, from, to)
	}
	if from, to := l.window(0, 4); from != 0 || to != 0 || l.cursor != 0 {
		t.Errorf("空列表 cursor=%d 窗口=[%d,%d)", l.cursor, from, to)
	}
}

func TestCenterWindow(t *testing.T) {
	for _, c := range []struct{ cur, n, h, from, to int }{
		{0, 10, 4, 0, 4},
		{5, 10, 4, 3, 7},
		{9, 10, 4, 6, 10},
		{1, 2, 4, 0, 2},
	} {
		if from, to := centerWindow(c.cur, c.n, c.h); from != c.from || to != c.to {
			t.Errorf("centerWindow(%d,%d,%d) = [%d,%d)，期望 [%d,%d)", c.cur, c.n, c.h, from, to, c.from, c.to)
		}
	}
}

func TestLineEdit(t *testing.T) {
	var e lineEdit
	for _, k := range []tea.KeyPressMsg{typed("搜"), typed("索"), press(tea.KeyBackspace, 0), typed("x")} {
		if !e.key(k) {
			t.Fatalf("%v 应被处理", k)
		}
	}
	if e.text != "搜x" {
		t.Errorf("text = %q", e.text)
	}
	if e.key(press(tea.KeyUp, 0)) || e.key(keyEnter) {
		t.Error("方向键和回车不是编辑键")
	}
	e.paste("  多行\n粘贴  ")
	if e.text != "搜x多行 粘贴" {
		t.Errorf("粘贴后 = %q", e.text)
	}
	e.key(press('u', tea.ModCtrl))
	if e.text != "" {
		t.Errorf("Ctrl+U 应清空，得到 %q", e.text)
	}
}

func TestPanelFooterAndView(t *testing.T) {
	var n panelNote
	if got := panelFooter(0, 0, "", n); got != "" {
		t.Errorf("什么都没有时应为空，得到 %q", got)
	}
	n.fromErr("已保存", nil)
	if got := ansi.Strip(panelFooter(9, 3, "", n)); got != "(3/3)  已保存" {
		t.Errorf("footer = %q", got)
	}
	if got := ansi.Strip(panelFooter(0, 3, "正在保存…", n)); got != "(1/3)  正在保存…" {
		t.Errorf("进行中优先显示，得到 %q", got)
	}
	n.fromErr("", errors.New("写入失败"))
	if n.ok || n.text != "写入失败" {
		t.Errorf("note = %+v", n)
	}
	out := panelView([]string{"标题", "", strings.Repeat("长", 20)}, 10)
	if lines := strings.Split(ansi.Strip(out), "\n"); len(lines) != 2 || ansi.StringWidth(lines[1]) > 10 {
		t.Errorf("panelView = %q", out)
	}
}
