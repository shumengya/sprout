package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// stickyModel 放两轮对话，每轮的回答都比一屏长。
func stickyModel(t *testing.T) *Model {
	t.Helper()
	m := newSized(t, Options{Runner: scriptRunner()}, 80, 24)
	for _, q := range []string{"第一个问题\n第二行不显示", "第二个问题"} {
		m.add(&entry{kind: kindUser, text: q})
		m.add(&entry{kind: kindAssistant, text: strings.Repeat("回答内容\n\n", 30)})
	}
	m.refresh()
	return m
}

func firstRow(m *Model) string {
	row, _, _ := strings.Cut(plain(m), "\n")
	return row
}

func userIndex(m *Model, text string) int {
	for i, e := range m.entries {
		if e.kind == kindUser && e.text == text {
			return i
		}
	}
	panic("没有这条用户消息: " + text)
}

// 第二个问题的开头滚出屏幕后，第一行钉着它；点一下跳回它的开头，跳过去后它自己看得见就不再钉。
func TestStickyPromptJumpsBack(t *testing.T) {
	m := stickyModel(t)
	if row := firstRow(m); !strings.Contains(row, "❯ 第二个问题") || !strings.Contains(row, "点击跳转") {
		t.Fatalf("底部时应钉着当前这轮的问题: %q", row)
	}

	m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: 5, Y: 0})
	second := m.spans[userIndex(m, "第二个问题")].start
	if m.vp.YOffset() != second || m.follow || m.sel.dragging {
		t.Fatalf("点击后应停在第二个问题开头且不开始拖选: offset=%d start=%d sel=%+v", m.vp.YOffset(), second, m.sel)
	}
	if row := firstRow(m); strings.Contains(row, "❯") || !strings.Contains(row, "第二个问题") {
		t.Errorf("问题本身在第一行时不该再钉: %q", row)
	}

	// 再往上翻一行就属于上一轮：钉上一轮的问题，只取首行。
	m.scrollBy(-1)
	row := firstRow(m)
	if !strings.Contains(row, "❯ 第一个问题") || strings.Contains(row, "第二行") {
		t.Errorf("应钉上一轮问题的首行: %q", row)
	}
}

// 顶端还在第一个问题之前、或者没有用户消息时不钉。
func TestStickyPromptHiddenAtTop(t *testing.T) {
	m := stickyModel(t)
	m.scrollTop()
	if row := firstRow(m); strings.Contains(row, "❯") {
		t.Errorf("顶部时不该钉: %q", row)
	}
	m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: 5, Y: 0})
	if m.vp.YOffset() != 0 || !m.sel.dragging {
		t.Error("没有钉住的消息时第一行照常开始拖选")
	}

	m2 := newSized(t, Options{Runner: scriptRunner()}, 80, 24)
	fillTranscript(m2, 100)
	if row := firstRow(m2); strings.Contains(row, "❯") {
		t.Errorf("没有用户消息时不该钉: %q", row)
	}
}
