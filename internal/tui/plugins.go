package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
)

type PluginInfo struct {
	ID, Name, Version, Author, Description string
	Root, Registry, Source                 string
	Enabled                                bool
	Err                                    string
	Hooks                                  int
	Servers, Skills, Prompts, Agents       []string
}

type pluginPicker struct {
	nav     listNav
	note    panelNote
	details bool
	busy    string
}

type pluginDoneMsg struct {
	notice string
	err    error
}

func (m *Model) pluginsCmd() {
	switch {
	case m.opts.ReloadPlugins == nil:
		m.add(&entry{kind: kindNotice, text: "当前不能管理插件。"})
	case m.busy():
		m.status = "请在空闲时管理插件"
	default:
		m.pluginPick = &pluginPicker{}
		m.status = ""
	}
}

func (m *Model) pluginKey(k tea.KeyPressMsg) tea.Cmd {
	p := m.pluginPick
	if p.busy != "" {
		return nil
	}
	list := m.opts.Info.Plugins
	key := k.String()
	if p.nav.key(key, len(list), m.panelRows(18, 12), navKeys{ctrl: true, vim: true}) {
		return nil
	}
	var id string
	var on bool
	switch key {
	case "esc", "ctrl+c":
		m.pluginPick = nil
		return nil
	case "enter":
		p.details = !p.details
		return nil
	case "space":
		if len(list) == 0 {
			return nil
		}
		item := list[p.nav.cursor]
		id, on = item.ID, !item.Enabled
	case "r":
	default:
		return nil
	}
	if m.busy() {
		p.note.set("请在空闲时重试", false)
		return nil
	}
	m.switching = true
	p.busy = "正在重载插件…"
	reload := m.opts.ReloadPlugins
	return func() tea.Msg {
		notice, err := reload(id, on)
		return pluginDoneMsg{notice, err}
	}
}

func (m *Model) pluginCount() string {
	list := m.opts.Info.Plugins
	if len(list) == 0 {
		return placeholder
	}
	n := 0
	for _, item := range list {
		if item.Enabled && item.Err == "" {
			n++
		}
	}
	return fmt.Sprintf("%d/%d", n, len(list))
}

func (m *Model) pluginView(w int) string {
	p, list := m.pluginPick, m.opts.Info.Plugins
	p.nav.clamp(len(list))
	lines := []string{spread(styBrowseTitle.Render("轻量插件"), styFaint.Render("已加载 "+m.pluginCount()), w), styFaint.Render("↑↓ 选择 · 空格 启停 · Enter 详情 · r 重载 · Esc 关闭")}
	if len(list) == 0 {
		lines = append(lines, "  把插件放入数据目录的 plugins/ 或项目 .sprout/plugins/ 后按 r。")
	}
	from, to := p.nav.window(len(list), m.panelRows(18, 12))
	for i := from; i < to; i++ {
		item := list[i]
		mark := "○"
		if item.Enabled {
			mark = "●"
		}
		if item.Err != "" {
			mark = "✗"
		}
		row := fmt.Sprintf("%s %s  %s  %s  %s", mark, item.ID, item.Version, item.Source, item.Name)
		if i == p.nav.cursor {
			lines = append(lines, selectedRow("❯ "+row, w))
		} else {
			lines = append(lines, "  "+row)
		}
	}
	if len(list) > 0 {
		item := list[p.nav.cursor]
		if item.Err != "" {
			lines = append(lines, styWarn.Render(firstLine(item.Err)))
		} else if item.Enabled {
			lines = append(lines, fmt.Sprintf("%d Hook  ·  %d MCP  ·  %d Prompt  ·  %d Skill  ·  %d Agent", item.Hooks, len(item.Servers), len(item.Prompts), len(item.Skills), len(item.Agents)))
		}
		if p.details {
			lines = append(lines, item.Root, firstLine(strings.TrimSpace(item.Author+"  "+item.Description)))
			for _, group := range []struct {
				label string
				names []string
			}{{"Prompt", item.Prompts}, {"Skill", item.Skills}, {"Agent", item.Agents}, {"MCP", item.Servers}} {
				if len(group.names) > 0 {
					lines = append(lines, group.label+"  "+strings.Join(group.names, "  "))
				}
			}
		}
	}
	lines = append(lines, panelFooter(p.nav.cursor, len(list), p.busy, p.note))
	return panelView(lines, w)
}
