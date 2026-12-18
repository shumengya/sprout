package rpc

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/shumengya/sprout/internal/agent"
	"github.com/shumengya/sprout/internal/agent/event"
)

func (s *Server) unavailable() *Error {
	if info := s.b.Info(); !info.Available {
		return errorf(CodeUnavailable, "%s", info.Disabled)
	}
	return nil
}

func (s *Server) listSessions(params json.RawMessage) (any, func(), *Error) {
	var p struct {
		All      bool `json:"all"`
		Archived bool `json:"archived"`
	}
	if err := decodeParams(params, &p); err != nil {
		return nil, nil, err
	}
	var list []SessionInfo
	var err error
	if p.Archived {
		if s.Archives == nil {
			return nil, nil, errorf(CodeUnavailable, "当前无法管理归档")
		}
		list, err = s.Archives.ListArchived(p.All)
	} else {
		list, err = s.b.ListSessions(p.All)
	}
	if err != nil {
		return nil, nil, errorf(CodeSession, "列出会话失败: %v", err)
	}
	if list == nil {
		list = []SessionInfo{} // 没有会话时给空数组，客户端不必区分 null
	}
	return map[string]any{"sessions": list}, nil, nil
}

func (s *Server) resumeSession(params json.RawMessage) (any, func(), *Error) {
	var p struct {
		Selector string `json:"selector"`
	}
	if err := decodeParams(params, &p); err != nil {
		return nil, nil, err
	}
	if s.busy() {
		return nil, nil, errBusy()
	}
	if err := s.unavailable(); err != nil {
		return nil, nil, err
	}
	r, err := s.b.ResumeSession(p.Selector)
	if err != nil {
		return nil, nil, errorf(CodeSession, "%v", err)
	}
	s.RestoreState(r.Events)
	return restoredResult(r), nil, nil
}

// currentSession 实现 session/current：按会话文件重放当前会话，结果格式与 session/resume 相同。
// 只读，但要在空闲时调：一轮进行中会话文件只写了一半。
func (s *Server) currentSession() (any, func(), *Error) {
	if s.busy() {
		return nil, nil, errBusy()
	}
	r, err := s.b.CurrentSession()
	if err != nil {
		return nil, nil, errorf(CodeSession, "%v", err)
	}
	return restoredResult(r), nil, nil
}

func (s *Server) sessionTree() (any, func(), *Error) {
	if err := s.unavailable(); err != nil {
		return nil, nil, err
	}
	t, err := s.b.SessionTree()
	if err != nil {
		return nil, nil, errorf(CodeSession, "%v", err)
	}
	if t.Nodes == nil {
		t.Nodes = []TreeNode{}
	}
	return t, nil, nil
}

// navigateSession 把当前会话的位置移到第 turn 轮之后，结果格式与 session/resume 相同（events 是新位置上重放出的历史）。
func (s *Server) navigateSession(params json.RawMessage) (any, func(), *Error) {
	var p struct {
		Turn *int `json:"turn"`
	}
	if err := decodeParams(params, &p); err != nil {
		return nil, nil, err
	}
	// turn 为 0 是合法的“回到会话开头”，所以必须显式给出，不能用零值当默认。
	if p.Turn == nil || *p.Turn < 0 {
		return nil, nil, errorf(CodeInvalidParams, "turn 必须是非负整数")
	}
	if s.busy() {
		return nil, nil, errBusy()
	}
	if err := s.unavailable(); err != nil {
		return nil, nil, err
	}
	r, err := s.b.NavigateSession(*p.Turn)
	if err != nil {
		return nil, nil, errorf(CodeSession, "%v", err)
	}
	s.RestoreState(r.Events)
	return restoredResult(r), nil, nil
}

func restoredResult(r Restored) map[string]any {
	// 回放的事件不带 turn：turn 是本进程里 turn/start 的编号，历史轮次没有对应的编号，
	// 硬编一个会和之后实时的编号撞上。客户端按 turn.started 分轮即可。
	evs := make([]map[string]any, 0, len(r.Events))
	for _, e := range r.Events {
		if w := wireEvent(0, e); w != nil {
			delete(w, "turn")
			evs = append(evs, w)
		}
	}
	return map[string]any{"id": r.ID, "path": r.Path, "notice": r.Notice, "turns": r.Turns, "events": evs}
}

func (s *Server) renameSession(params json.RawMessage) (any, func(), *Error) {
	var p struct {
		Path string `json:"path"`
		Name string `json:"name"`
	}
	if err := decodeParams(params, &p); err != nil {
		return nil, nil, err
	}
	if strings.TrimSpace(p.Path) == "" {
		return nil, nil, errorf(CodeInvalidParams, "path 不能为空")
	}
	if err := s.b.RenameSession(p.Path, p.Name); err != nil {
		return nil, nil, errorf(CodeSession, "%v", err)
	}
	return struct{}{}, nil, nil
}

func (s *Server) deleteSession(params json.RawMessage) (any, func(), *Error) {
	var p struct {
		Path string `json:"path"`
	}
	if err := decodeParams(params, &p); err != nil {
		return nil, nil, err
	}
	if strings.TrimSpace(p.Path) == "" {
		return nil, nil, errorf(CodeInvalidParams, "path 不能为空")
	}
	if err := s.b.DeleteSession(p.Path); err != nil {
		return nil, nil, errorf(CodeSession, "%v", err)
	}
	return struct{}{}, nil, nil
}

// compact 在后台生成摘要，结束后才写响应：压缩要调一次模型，可能要几十秒，期间读循环要能收到 turn/cancel。
// 压缩不是一轮对话，不推送 event；结果直接放在响应里。
func (s *Server) compact(id json.RawMessage, params json.RawMessage) (any, func(), *Error) {
	var p struct {
		Focus    string `json:"focus"`
		KeepLast bool   `json:"keepLast"`
	}
	if err := decodeParams(params, &p); err != nil {
		return nil, nil, err
	}
	if s.busy() {
		return nil, nil, errBusy()
	}
	if err := s.unavailable(); err != nil {
		return nil, nil, err
	}
	notify := len(id) == 0
	ctx, finish := s.begin()
	run := func() {
		var got *event.Compacted
		sink := event.SinkFunc(func(e event.Event) {
			if c, ok := e.(event.Compacted); ok {
				got = &c
			}
		})
		err := s.b.Compact(ctx, agent.CompactOptions{Focus: strings.TrimSpace(p.Focus), KeepLast: p.KeepLast}, sink)
		var result any
		var rerr *Error
		switch {
		case err == nil && got != nil:
			result = map[string]any{
				"tokensBefore": got.TokensBefore, "tokensAfter": got.TokensAfter,
				"dropped": got.Dropped, "summary": got.Summary,
			}
		case ctx.Err() != nil:
			rerr = errorf(CodeCancelled, "压缩已取消，历史保持原样")
		case errors.Is(err, agent.ErrNothingToCompact), errors.Is(err, agent.ErrOnlyLastTurn):
			rerr = errorf(CodeCompactFailed, "%v", err)
		case err != nil:
			rerr = errorf(CodeCompactFailed, "生成摘要失败，历史保持原样: %v", err)
		default:
			rerr = errorf(CodeInternal, "压缩结束但没有结果")
		}
		finish(func() {
			if !notify {
				s.reply(id, result, rerr)
			}
		})
	}
	return pending{}, func() { go run() }, nil
}
