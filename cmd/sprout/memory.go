package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/shumengya/sprout/internal/agent"
	"github.com/shumengya/sprout/internal/agent/config"
	"github.com/shumengya/sprout/internal/agent/memory"
	"github.com/shumengya/sprout/internal/agent/platform"
	"github.com/shumengya/sprout/internal/agent/session"
	"github.com/shumengya/sprout/internal/agent/tool/file"
	"github.com/shumengya/sprout/internal/tui"
)

// 和 /tidy 一样，仅在 TUI 的 chore 期间执行，避免和模型热加载并发。
func (a *app) organizeMemory(ctx context.Context, scope memory.Scope) (tui.MemoryReport, error) {
	var report tui.MemoryReport
	cfg, err := scope.Settings()
	if err != nil {
		return report, err
	}
	if !cfg.Enable {
		return report, errors.New("该层记忆已停用")
	}
	global := scope == a.memories[0]
	// 两层各自的处理进度都属于当前工作目录，不能在全局目录建立项目索引。
	stateName := ".project-progress.json"
	if global {
		stateName = ".global-progress.json"
	}
	statePath := filepath.Join(a.memories[len(a.memories)-1].Dir(), stateName)
	progress := map[string]int{}
	if b, err := os.ReadFile(statePath); err == nil {
		if err := json.Unmarshal(b, &progress); err != nil || progress == nil {
			return report, fmt.Errorf("无法解析整理进度 %s", statePath)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return report, err
	}
	list, active, err := a.listSessions(false)
	if err != nil {
		return report, err
	}
	var sources []memory.Source
	changed := false
	for _, s := range slices.Backward(list) {
		if ctx.Err() != nil {
			return report, ctx.Err()
		}
		if s.ID == "" || s.Path == active || !platform.SamePath(s.Cwd, a.cwd) || s.Turns <= progress[s.ID] {
			continue
		}
		prompts, last, err := session.MemoryPrompts(s.Path, progress[s.ID])
		if err != nil {
			return report, err
		}
		if last > progress[s.ID] {
			progress[s.ID] = last
			changed = true
		}
		if len(prompts) > 0 {
			sources = append(sources, memory.Source{ID: s.ID, Prompts: prompts})
		}
		if len(sources) == 5 {
			break
		}
	}
	if !changed {
		return report, nil
	}
	if len(sources) > 0 {
		var sel config.Selection
		var key string
		if cfg.Model == "" {
			sel, key, err = a.fastModel()
		} else {
			sel, err = a.cfg.Select(cfg.Model)
			if err == nil {
				key, err = sel.APIKey(a.env.getenv)
			}
		}
		if err != nil {
			return report, err
		}
		prov, err := newProvider(sel, key, a.env, a.log)
		if err != nil {
			return report, err
		}
		req := agent.FastRequest{Model: sel.ModelName, MaxOutputTokens: sel.Model.MaxOutput, MaxTokensParam: sel.Model.MaxTokensParam}
		report.Sessions, report.Model, report.Price = len(sources), sel.Ref(), tuiPrice(sel.Model.Price)
		report.Usage, err = scope.Organize(ctx, prov, req, sources, global, a.env.now().Format(time.DateOnly))
		if err != nil {
			return report, err
		}
	}
	data, err := json.Marshal(progress)
	if err != nil {
		return report, err
	}
	return report, file.WriteAtomic(statePath, string(data)+"\n", 0600)
}
