package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/shumengya/sprout/internal/agent/memory"
)

func TestMemoryPanel(t *testing.T) {
	g := memory.Scope{Base: t.TempDir(), Label: "全局"}
	p := memory.Scope{Base: filepath.Join(t.TempDir(), ".sprout"), Label: "项目"}
	m := newSized(t, Options{Memories: []memory.Scope{g, p}}, 92, 34)
	m.slash("/memory")
	if m.memoryPick == nil || len(m.memoryPick.rows) != 2 {
		t.Fatal(plain(m))
	}
	m.Update(press(tea.KeyDown, 0))
	m.Update(keyEnter)
	m.Update(tea.PasteMsg{Content: "第一行\n第二行"})
	if !strings.Contains(plain(m), "第二行") {
		t.Fatal(plain(m))
	}
	m.Update(ctrl('s'))
	if text, err := p.Read(memory.Index); err != nil || text != "第一行\n第二行" {
		t.Fatal(text, err, plain(m))
	}
	m.Update(keyEnter)
	m.Update(typed("改"))
	m.Update(keyEsc)
	m.Update(press(tea.KeySpace, 0))
	if on, err := p.Enabled(); err != nil || on {
		t.Fatal(on, err)
	}
	if on, err := g.Enabled(); err != nil || !on {
		t.Fatal(on, err)
	}
	m.Update(typed("d"))
	m.Update(keyEnter)
	if text, err := p.Read(memory.Index); err != nil || text != "第一行\n第二行" {
		t.Fatal(text, err)
	}
	m.Update(typed("d"))
	m.Update(typed("y"))
	if _, err := os.Stat(filepath.Join(p.Dir(), memory.Index)); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	m.Update(keyEsc)
	if m.memoryPick != nil || m.in.Value() != "" {
		t.Fatal(plain(m))
	}
}
