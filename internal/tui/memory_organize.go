package tui

import (
	"context"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/shumengya/sprout/internal/agent/memory"
	"github.com/shumengya/sprout/internal/workflow"
)

type MemoryReport = workflow.MemoryReport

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
			if result.Sessions == 0 && auto && err == nil {
				continue
			}
			line := s.Label + "记忆：" + result.Summary(err)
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
