package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/shumengya/sprout/internal/agent"
	"github.com/shumengya/sprout/internal/agent/config"
	"github.com/shumengya/sprout/internal/agent/session"
	"github.com/shumengya/sprout/internal/tui"
)

// titler 把 app 适配成 tui.Titler：/title 让模型总结会话并写回名字。
//
// 两个方法都在 TUI 的 tea.Cmd 里调用，期间 TUI 处于忙碌状态，不会热加载 models.jsonc 或切换模型，
// 所以这里读 a.cfg 不会和替换它的代码同时发生。
type titler struct{ a *app }

var _ tui.Titler = titler{}

// Targets 返回要起标题的会话。all 为 false 时只有当前会话（起过名字也重起）；
// 否则是当前工作目录下还没起名、至少有一轮对话的会话，重复执行只补新会话。
func (t titler) Targets(all bool) ([]tui.SessionInfo, error) {
	list, err := sessionStore(t).List(false)
	if err != nil {
		return nil, err
	}
	var out []tui.SessionInfo
	for _, s := range list {
		switch {
		case !all && s.Current:
			if s.Turns == 0 {
				return nil, agent.ErrNothingToTitle
			}
			return []tui.SessionInfo{s}, nil
		case all && s.Name == "" && s.Turns > 0:
			out = append(out, s)
		}
	}
	if !all {
		return nil, agent.ErrNothingToTitle // 当前会话还没写进文件：一轮都没聊完
	}
	return out, nil
}

// Title 读出会话 path 的历史，让模型起标题并写回会话文件，返回新名字。
func (t titler) Title(ctx context.Context, path string) (string, error) {
	st, err := session.Load(path)
	if err != nil {
		return "", err
	}
	sel, key, err := t.a.fastModel()
	if err != nil {
		return "", err
	}
	prov, err := newProvider(sel, key, t.a.env, t.a.log)
	if err != nil {
		return "", err
	}
	name, err := agent.Title(ctx, prov, agent.TitleRequest{
		Model: sel.ModelName, MaxOutputTokens: sel.Model.MaxOutput, MaxTokensParam: sel.Model.MaxTokensParam,
	}, st.History)
	if err != nil {
		return "", err
	}
	if err := session.Rename(config.SessionsDir(t.a.dataDir), path, name); err != nil {
		return "", err
	}
	return name, nil
}

// fastModel 返回小任务（起标题、挑垃圾会话）用的模型：models.jsonc 的 fastModel，没写时用当前对话的模型。
// 调用方都在 TUI 忙碌期间运行，不会和热加载替换 a.cfg 同时发生。
func (a *app) fastModel() (config.Selection, string, error) {
	if ref := a.cfg.FastModel; ref != "" {
		sel, err := a.cfg.Select(ref)
		if err != nil {
			return config.Selection{}, "", fmt.Errorf("fastModel 无效：%w", err)
		}
		key, err := sel.APIKey(a.env.getenv)
		if err != nil {
			return config.Selection{}, "", fmt.Errorf("fastModel %s：%w（%s）", sel.Ref(), err, sel.KeyHint())
		}
		return sel, key, nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.key == "" {
		return config.Selection{}, "", errors.New("当前模型不可用，可以在 models.jsonc 里用 fastModel 指定一个模型")
	}
	return a.sel, a.key, nil
}
