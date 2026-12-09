package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// 提示有自己的首行标记和缩进；连续的提示之间、回答和它的统计行之间不空行，其余条目照旧空一行。
func TestNoticeStyleAndCompactGaps(t *testing.T) {
	m := newSized(t, Options{Runner: scriptRunner(), Info: testInfo}, 60, 24)
	m.entries = nil
	m.add(&entry{kind: kindNotice, text: "第一条提示"})
	m.add(&entry{kind: kindNotice, text: "第二条提示\n第二行"})
	m.add(&entry{kind: kindError, text: "坏了"})
	m.add(&entry{kind: kindUser, text: "你好"})
	m.add(&entry{kind: kindAssistant, text: "回答"})
	m.add(&entry{kind: kindStats, text: "耗时 1s"})
	m.refresh()

	got := strings.Split(ansi.Strip(m.content), "\n")
	want := []string{"› 第一条提示", "› 第二条提示", "  第二行", "✗ 错误：坏了", "", "你好", "", "回答", "耗时 1s"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("排版 = %q\nwant %q", got, want)
	}

	// 点击定位用的行范围必须和实际排版一致。
	spans := []rowSpan{{0, 1}, {1, 3}, {3, 4}, {5, 6}, {7, 8}, {8, 9}}
	for i, s := range spans {
		if m.spans[i] != s {
			t.Errorf("spans[%d] = %v，want %v", i, m.spans[i], s)
		}
	}
}

// 提示正文折行后，续行也缩进两格，不顶到标记那一列。
func TestNoticeWrapIndents(t *testing.T) {
	e := &entry{kind: kindNotice, text: strings.Repeat("长", 30)}
	lines := strings.Split(ansi.Strip(e.render(20)), "\n")
	if len(lines) < 2 || !strings.HasPrefix(lines[0], "› ") {
		t.Fatalf("lines = %q", lines)
	}
	for _, l := range lines[1:] {
		if !strings.HasPrefix(l, "  ") || ansi.StringWidth(l) > 20 {
			t.Errorf("续行应缩进且不超宽：%q", l)
		}
	}
}
