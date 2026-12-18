package tui

import (
	"fmt"
	"path/filepath"
	"strings"

	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"

	"github.com/shumengya/sprout/internal/agent/memory"
)

type memoryRow struct {
	scope   memory.Scope
	name    string
	enabled bool
	auto    bool
}

type memoryPicker struct {
	rows     []memoryRow
	nav      listNav
	note     panelNote
	editor   *textarea.Model
	original string
}

func (m *Model) memoryCmd() {
	if len(m.opts.Memories) == 0 {
		m.add(&entry{kind: kindNotice, text: "当前不能管理记忆。"})
		return
	}
	if m.busy() {
		m.status = "请在空闲时管理记忆"
		return
	}
	m.memoryPick = &memoryPicker{}
	m.reloadMemories()
}

func (m *Model) reloadMemories() {
	p := m.memoryPick
	p.rows = nil
	for _, s := range m.opts.Memories {
		cfg, err := s.Settings()
		if err != nil {
			p.note.set(err.Error(), false)
			cfg.Enable = false
		}
		files, err := s.Files()
		if err != nil {
			p.note.set(err.Error(), false)
			continue
		}
		for _, name := range files {
			p.rows = append(p.rows, memoryRow{s, name, cfg.Enable, cfg.Auto})
		}
	}
	p.nav.clamp(len(p.rows))
}

func (m *Model) memoryKey(k tea.KeyPressMsg) tea.Cmd {
	p := m.memoryPick
	key := k.String()
	if p.editor != nil {
		switch key {
		case "esc", "ctrl+c":
			p.editor = nil
			p.note = panelNote{}
		case "ctrl+s":
			row := p.rows[p.nav.cursor]
			text := p.editor.Value()
			if strings.Contains(p.original, "\r\n") {
				text = strings.ReplaceAll(text, "\n", "\r\n")
			}
			if err := row.scope.Save(row.name, p.original, text); err != nil {
				p.note.set(err.Error(), false)
				return nil
			}
			p.editor = nil
			p.note.set("已保存，下轮生效", true)
			m.reloadMemories()
		default:
			var cmd tea.Cmd
			*p.editor, cmd = p.editor.Update(k)
			return cmd
		}
		return nil
	}
	if p.nav.key(key, len(p.rows), m.panelRows(15, 12), navKeys{ctrl: true, vim: true}) {
		return nil
	}
	switch key {
	case "esc", "ctrl+c":
		m.memoryPick = nil
		return nil
	case "r":
		p.note = panelNote{}
		m.reloadMemories()
		return nil
	}
	if len(p.rows) == 0 {
		return nil
	}
	row := p.rows[p.nav.cursor]
	switch key {
	case "a":
		p.note.fromErr("已更新自动整理开关，下次启动生效", row.scope.SetAuto(!row.auto))
		m.reloadMemories()
	case "g":
		if !row.enabled || m.busy() || m.opts.OrganizeMemory == nil {
			p.note.set("请在记忆已启用且模型空闲时整理", false)
			return nil
		}
		m.memoryPick = nil
		return m.organizeMemory([]memory.Scope{row.scope}, false)
	case "space":
		p.note.fromErr("已更新"+row.scope.Label+"记忆开关", row.scope.SetEnabled(!row.enabled))
		m.reloadMemories()
	case "enter":
		text, err := row.scope.Read(row.name)
		if err != nil {
			p.note.set(err.Error(), false)
			return nil
		}
		p.original = text
		editor := textarea.New()
		editor.SetWidth(max(m.w, 1))
		editor.SetHeight(m.panelRows(15, 16))
		editor.MaxContentHeight = 0
		editor.SetValue(strings.ReplaceAll(text, "\r\n", "\n"))
		editor.MoveToBegin()
		editor.CursorStart()
		editor.Focus()
		p.editor = &editor
		p.note = panelNote{}
	case "d":
		m.openPopup(confirmPopup("删除长期记忆", fmt.Sprintf("删除%s记忆 %s？仅删除此文件，不修改其他文件或历史会话。", row.scope.Label, row.name), "删除", func() tea.Cmd {
			p.note.fromErr("已删除，请同步检查索引中的引用", row.scope.Delete(row.name))
			m.reloadMemories()
			return nil
		}, nil))
	}
	return nil
}

func (m *Model) memoryView(w int) string {
	p := m.memoryPick
	if p.editor != nil {
		row := p.rows[p.nav.cursor]
		header := panelView([]string{styBrowseTitle.Render(row.scope.Label + "记忆 · " + row.name), styFaint.Render("Ctrl+S 保存 · Esc 取消"), p.note.render()}, w)
		return header + "\n" + p.editor.View()
	}
	lines := []string{styBrowseTitle.Render("长期记忆"), styFaint.Render("↑↓ 选择 · Enter 查看/编辑 · 空格 启停整层 · d 删除 · r 刷新 · Esc 关闭")}
	lines = append(lines, styFaint.Render("g 整理历史 · a 切换启动时自动整理（发送历史提问，单独计费）"))
	from, to := p.nav.window(len(p.rows), m.panelRows(15, 12))
	for i := from; i < to; i++ {
		row := p.rows[i]
		mark := "○"
		if row.enabled {
			mark = "●"
		}
		text := fmt.Sprintf("%s %s  %s", mark, row.scope.Label, row.name)
		if row.name == memory.Index && row.auto {
			text += "  [自动整理]"
		}
		if i == p.nav.cursor {
			lines = append(lines, selectedRow("❯ "+text, w))
		} else {
			lines = append(lines, "  "+text)
		}
	}
	if len(p.rows) > 0 {
		row := p.rows[p.nav.cursor]
		lines = append(lines, styFaint.Render(filepath.Join(row.scope.Dir(), row.name)))
	}
	lines = append(lines, panelFooter(p.nav.cursor, len(p.rows), "", p.note))
	return panelView(lines, w)
}
