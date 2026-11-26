package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// popupModel 打开一个三按钮弹窗，chosen 记录选中的按钮。
func popupModel(t *testing.T) (*Model, *[]int) {
	t.Helper()
	m := newSized(t, Options{Runner: scriptRunner()}, 80, 24)
	for range 12 {
		m.add(&entry{kind: kindAssistant, text: strings.Repeat("下面的对话内容 ", 8)})
	}
	m.refresh()
	var chosen []int
	m.openPopup(&popup{
		title: "选择", body: "要怎么处理？", buttons: []string{"甲", "乙", "丙"}, sel: 0, cancel: 2,
		keys:   map[string]int{"b": 1},
		choose: func(i int) tea.Cmd { chosen = append(chosen, i); return nil },
	})
	return m, &chosen
}

// 弹窗居中盖在对话区上，边框、标题、正文、按钮都在，宽字符边界不让后面的内容错位，每行宽度不超过屏幕。
func TestPopupRendersCentered(t *testing.T) {
	m, _ := popupModel(t)
	view := plain(m)
	mustContain(t, view, "╭─ 选择 ", "要怎么处理？", "[ 甲 ]", "[ 乙 ]", "[ 丙 ]", "╰")
	lines := strings.Split(view, "\n")
	for i, l := range lines[:m.vp.Height()] {
		if w := ansi.StringWidth(l); w > m.w {
			t.Errorf("第 %d 行宽 %d，超过屏幕 %d: %q", i, w, m.w, l)
		}
	}
	top := strings.Index(view, "╭")
	if top < 0 || !strings.Contains(lines[m.popup.btnRow], "[ 甲 ]") {
		t.Errorf("按钮行位置不对: btnRow=%d %q", m.popup.btnRow, lines[m.popup.btnRow])
	}
	if c := m.View().Cursor; c != nil {
		t.Error("弹窗打开时不该显示输入光标")
	}
}

func TestPopupKeys(t *testing.T) {
	m, chosen := popupModel(t)
	m.Update(typed("x")) // 不是快捷键：不关闭，也不进输入框
	if m.popup == nil || m.in.Value() != "" {
		t.Fatal("普通按键不该关闭弹窗或漏到输入框")
	}
	m.Update(press(tea.KeyRight, 0))
	m.Update(press(tea.KeyTab, 0))
	m.Update(press(tea.KeyLeft, 0))
	m.Update(keyEnter)
	if m.popup != nil || len(*chosen) != 1 || (*chosen)[0] != 1 {
		t.Fatalf("→ Tab ← 后回车应选第 2 个，得到 %v", *chosen)
	}

	m, chosen = popupModel(t)
	m.Update(keyEsc)
	if len(*chosen) != 1 || (*chosen)[0] != 2 {
		t.Errorf("Esc 应选取消按钮，得到 %v", *chosen)
	}
	m, chosen = popupModel(t)
	m.Update(typed("b"))
	if len(*chosen) != 1 || (*chosen)[0] != 1 {
		t.Errorf("快捷键 b 应选第 2 个，得到 %v", *chosen)
	}
	m, _ = popupModel(t)
	m.Update(tea.PasteMsg{Content: "粘贴"})
	if m.in.Value() != "" {
		t.Error("弹窗打开时粘贴不该进输入框")
	}
}

// 点按钮就选它；点弹窗外不选、也不开始拖选下面的文字。
func TestPopupMouse(t *testing.T) {
	m, chosen := popupModel(t)
	m.View() // 渲染一次才知道按钮位置
	m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: 0, Y: 0})
	if m.popup == nil || m.sel.dragging || len(*chosen) != 0 {
		t.Fatal("点弹窗外不该关闭弹窗或开始拖选")
	}
	c := m.popup.btnCols[2]
	m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: c[0] + 1, Y: m.popup.btnRow})
	if m.popup != nil || len(*chosen) != 1 || (*chosen)[0] != 2 {
		t.Fatalf("点第 3 个按钮应选它，得到 %v", *chosen)
	}
}

// confirmPopup 默认停在取消上，y 确认、n 取消，取消时调用 onCancel。
func TestConfirmPopup(t *testing.T) {
	m := newSized(t, Options{Runner: scriptRunner()}, 80, 24)
	ok, cancelled := 0, 0
	open := func() {
		m.openPopup(confirmPopup("删除", "确定？", "删除", func() tea.Cmd { ok++; return nil }, func() { cancelled++ }))
	}
	open()
	m.Update(keyEnter)
	open()
	m.Update(typed("n"))
	open()
	m.Update(typed("y"))
	if ok != 1 || cancelled != 2 {
		t.Errorf("ok=%d cancelled=%d", ok, cancelled)
	}
}

func TestOverlayAtWideCharBoundary(t *testing.T) {
	row := "中文中文中文" // 每字两列，共 12 列
	got := overlayAt(row, "AB", 3, 2)
	if w := ansi.StringWidth(got); w != 12 {
		t.Errorf("盖在半个宽字符上之后宽度 %d，应保持 12: %q", w, ansi.Strip(got))
	}
	if got := ansi.Strip(overlayAt("短", "XYZ", 6, 3)); got != "短    XYZ" {
		t.Errorf("行不够长时应补空格: %q", got)
	}
}
