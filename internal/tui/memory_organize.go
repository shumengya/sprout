package tui

import (
	"context"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/shumengya/sprout/internal/agent"
	"github.com/shumengya/sprout/internal/agent/memory"
)

type MemoryReport struct {
	Sessions int
	Model    string
	Price    Price
	Usage    agent.Usage
}

type memoryDoneMsg struct {
	results   []string
	cancelled bool
}

func (m *Model) autoMemory() tea.Cmd {
	if m.opts.OrganizeMemory == nil {
		return nil
	}
	var scopes []memory.Scope
	for _, s := range m.opts.Memories {
		cfg, err := s.Settings()
		if err == nil && cfg.Enable && cfg.Auto {
			scopes = append(scopes, s)
		}
	}
	if len(scopes) == 0 {
		return nil
	}
	return m.organizeMemory(scopes, true)
}

func (m *Model) organizeMemory(scopes []memory.Scope, auto bool) tea.Cmd {
	job, ctx, finished := m.startChore("整理长期记忆")
	run := m.opts.OrganizeMemory
	return tea.Batch(m.sp.Tick, func() (msg tea.Msg) {
		defer close(finished)
		var done memoryDoneMsg
		defer func() {
			if r := recover(); r != nil {
				done.results = append(done.results, fmt.Sprintf("记忆整理失败：%v", r))
				msg = done
			}
		}()
		job.total.Store(int32(len(scopes)))
		for i, s := range scopes {
			if ctx.Err() != nil {
				break
			}
			job.done.Store(int32(i))
			result, err := run(ctx, s)
			line := s.Label + "记忆："
			switch {
			case err != nil:
				line += "整理失败：" + err.Error()
			case result.Sessions == 0 && auto:
				continue
			case result.Sessions == 0:
				line += "没有待整理的历史会话"
			default:
				line += fmt.Sprintf("已整理 %d 个会话", result.Sessions)
			}
			if result.Model != "" {
				var costs costTotals
				u := result.Usage
				costs.add(result.Price, max(0, u.InputTokens-u.CacheReadTokens-u.CacheWriteTokens), u.OutputTokens, u.CacheReadTokens, u.CacheWriteTokens)
				line += fmt.Sprintf(" · %s · 输入 %d / 输出 %d · 费用 %s", result.Model, u.InputTokens, u.OutputTokens, costs.String())
			}
			done.results = append(done.results, line)
		}
		done.cancelled = ctx.Err() == context.Canceled
		return done
	})
}

func (m *Model) onMemoryDone(msg memoryDoneMsg) {
	m.endChore()
	if msg.cancelled {
		msg.results = append(msg.results, "记忆整理已取消")
	}
	if len(msg.results) > 0 {
		m.add(&entry{kind: kindNotice, text: strings.Join(msg.results, "\n")})
		m.refresh()
	}
}
