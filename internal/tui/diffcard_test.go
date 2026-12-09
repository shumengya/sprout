package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/shumengya/sprout/internal/agent/event"
)

func changeEntry(name string, c *event.FileChange) *entry {
	return &entry{kind: kindTool, name: name, command: "a.go", fin: event.ToolFinished{Name: name, Duration: 3 * time.Millisecond, Change: c}}
}

// 改动卡片：状态行写增删行数，下面是带行号的片段；删除行用原文行号，片段之间用 ⋯ 隔开。
func TestChangeCardShowsDiff(t *testing.T) {
	c := &event.FileChange{Path: "/p/a.go", Added: 2, Removed: 1, Hunks: []event.DiffHunk{
		{OldStart: 9, NewStart: 9, Lines: []string{" keep", "-old", "+new1", "+new2", " tail"}},
		{OldStart: 40, NewStart: 41, Lines: []string{" ctx"}},
	}}
	got := strings.Split(ansi.Strip(changeEntry("edit", c).render(60)), "\n")
	want := []string{
		"edit(a.go)",
		"  └ 已修改 +2 -1 · 3ms",
		"     9   keep",
		"    10 - old",
		"    10 + new1",
		"    11 + new2",
		"    12   tail",
		"       ⋯",
		"    41   ctx",
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("卡片 =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	created := &event.FileChange{Created: true, Added: 1, Hunks: []event.DiffHunk{{OldStart: 1, NewStart: 1, Lines: []string{"+hi"}}}}
	mustContain(t, ansi.Strip(changeEntry("write", created).render(60)), "已新建 +1 · ", "1 + hi")
	overwrite := &event.FileChange{Added: 1, Removed: 1}
	mustContain(t, ansi.Strip(changeEntry("write", overwrite).render(60)), "已覆盖 +1 -1")
}

// 收起时只显示前 diffPreviewMax 行，展开后全部显示；记录被截断时说明后面没记。
func TestChangeCardFoldsAndNotesTruncation(t *testing.T) {
	var lines []string
	for i := 0; i < diffPreviewMax+5; i++ {
		lines = append(lines, fmt.Sprintf("+l%d", i))
	}
	e := changeEntry("write", &event.FileChange{Created: true, Added: 500, Hunks: []event.DiffHunk{{OldStart: 1, NewStart: 1, Lines: lines}}, Truncated: true})
	text := ansi.Strip(e.render(60))
	mustContain(t, text, "… 还有 5 行，点击展开")
	if strings.Contains(text, "l"+fmt.Sprint(diffPreviewMax)) {
		t.Error("收起时不应显示超出预览的行")
	}
	e.open = true
	e.touch()
	text = ansi.Strip(e.render(60))
	mustContain(t, text, fmt.Sprintf("l%d", diffPreviewMax+4), "改动较多，后面的没有记录")
}

// 失败或取消的调用不画改动，退回原来的状态行。
func TestChangeCardIgnoredOnFailure(t *testing.T) {
	e := changeEntry("edit", &event.FileChange{Added: 1})
	e.fin.Err = "找不到 old_string"
	text := ansi.Strip(e.render(60))
	if strings.Contains(text, "已修改") || !strings.Contains(text, "失败：找不到 old_string") {
		t.Fatalf("失败时 = %q", text)
	}
}
