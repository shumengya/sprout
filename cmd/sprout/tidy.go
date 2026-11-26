package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/shumengya/sprout/internal/agent"
	"github.com/shumengya/sprout/internal/agent/session"
	"github.com/shumengya/sprout/internal/tui"
)

// tidier 把 app 适配成 tui.Tidier：/tidy 让模型挑出当前工作目录下没用的会话并归档。
type tidier struct{ a *app }

var _ tui.Tidier = tidier{}

const (
	// tidyMaxTurns 以内的会话才交给模型判断：再长的基本都有实际内容，也省得把大会话塞进请求。
	tidyMaxTurns = 3
	// tidyBatch 是一次请求判断的会话数。每个摘录约一千字，二十个放一起仍然很小，比逐个请求省得多。
	tidyBatch = 20
)

// Tidy 只看当前工作目录下没起名、不超过 tidyMaxTurns 轮、不是当前会话的会话：起过名字说明用户在意它。
// 模型判定没用的直接归档（可以在 /resume 的归档区移回）。一批请求失败只记下原因，继续下一批。
func (t tidier) Tidy(ctx context.Context, progress func(done, total int)) (tui.TidyResult, error) {
	list, err := sessionStore(t).List(false)
	if err != nil {
		return tui.TidyResult{}, err
	}
	var cands []tui.SessionInfo
	for _, s := range list {
		if !s.Current && s.Name == "" && s.Turns <= tidyMaxTurns {
			cands = append(cands, s)
		}
	}
	res := tui.TidyResult{Candidates: len(cands)}
	if len(cands) == 0 {
		return res, nil
	}
	sel, key, err := t.a.fastModel()
	if err != nil {
		return res, err
	}
	prov, err := newProvider(sel, key, t.a.env, t.a.log)
	if err != nil {
		return res, err
	}
	req := agent.FastRequest{Model: sel.ModelName, MaxOutputTokens: sel.Model.MaxOutput, MaxTokensParam: sel.Model.MaxTokensParam}

	progress(0, len(cands))
	for start := 0; start < len(cands); start += tidyBatch {
		if ctx.Err() != nil {
			break
		}
		batch := cands[start:min(start+tidyBatch, len(cands))]
		var items []agent.JunkCandidate
		var loaded []tui.SessionInfo
		for _, s := range batch {
			st, err := session.Load(s.Path)
			if err != nil {
				res.Failed = append(res.Failed, fmt.Sprintf("%s：读取失败：%v", s.Title(), err))
				continue
			}
			items = append(items, agent.JunkCandidate{Turns: st.Turns, History: st.History})
			loaded = append(loaded, s)
		}
		junk, err := agent.JunkSessions(ctx, prov, req, items)
		switch {
		case errors.Is(err, context.Canceled):
			return res, nil
		case err != nil:
			res.Failed = append(res.Failed, fmt.Sprintf("第 %d–%d 个会话判断失败：%v", start+1, start+len(batch), err))
		default:
			res.Checked += len(loaded)
			for _, i := range junk {
				if err := sessionStore(t).Archive(loaded[i].Path); err != nil {
					res.Failed = append(res.Failed, fmt.Sprintf("%s：归档失败：%v", loaded[i].Title(), err))
					continue
				}
				res.Archived = append(res.Archived, loaded[i])
			}
		}
		progress(start+len(batch), len(cands))
	}
	return res, nil
}
