package rpc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/shumengya/sprout/internal/workflow"
)

func (s *Server) archiveSession(method string, params json.RawMessage) (any, func(), *Error) {
	var p struct {
		Path string `json:"path"`
	}
	if err := decodeParams(params, &p); err != nil {
		return nil, nil, err
	}
	if strings.TrimSpace(p.Path) == "" {
		return nil, nil, errorf(CodeInvalidParams, "path 不能为空")
	}
	if s.Archives == nil {
		return nil, nil, errorf(CodeUnavailable, "当前无法管理归档")
	}
	if s.busy() {
		return nil, nil, errBusy()
	}
	move := s.Archives.Archive
	if method == "session/unarchive" {
		move = s.Archives.Unarchive
	}
	if err := move(p.Path); err != nil {
		return nil, nil, errorf(CodeSession, "%v", err)
	}
	return struct{}{}, nil, nil
}

// 和压缩一样让出读循环，允许 turn/cancel；所有调用方只在空闲时启动。
func (s *Server) runChore(id json.RawMessage, name string, work func(context.Context) (any, *Error)) (any, func(), *Error) {
	ctx, finish := s.begin()
	s.mu.Lock()
	s.chore = name
	s.mu.Unlock()
	s.notify("chore", map[string]string{"name": name})
	go func() {
		var result any
		var rpcErr *Error
		defer func() {
			if r := recover(); r != nil {
				rpcErr = errorf(CodeInternal, "%s失败：%v", name, r)
			} else if ctx.Err() != nil {
				rpcErr = errorf(CodeCancelled, "%s已取消，已完成的操作保留", name)
			}
			finish(func() {
				s.notify("chore", map[string]string{"name": ""})
				if len(id) > 0 {
					s.reply(id, result, rpcErr)
				}
			})
		}()
		result, rpcErr = work(ctx)
	}()
	return pending{}, nil, nil
}

func (s *Server) sessionChore(id json.RawMessage, method string, params json.RawMessage) (any, func(), *Error) {
	if s.busy() {
		return nil, nil, errBusy()
	}
	if err := s.unavailable(); err != nil {
		return nil, nil, err
	}
	if method == "session/tidy" {
		if s.Tidier == nil {
			return nil, nil, errorf(CodeUnavailable, "当前无法整理会话")
		}
		return s.runChore(id, "整理会话", func(ctx context.Context) (any, *Error) {
			r, err := s.Tidier.Tidy(ctx, s.choreProgress)
			if err != nil {
				return nil, errorf(CodeSession, "%v", err)
			}
			return map[string]any{"notice": fmt.Sprintf("已检查 %d 个会话，归档 %d 个", r.Checked, len(r.Archived)), "failed": r.Failed, "archived": r.Archived}, nil
		})
	}
	var p struct {
		All bool `json:"all"`
	}
	if err := decodeParams(params, &p); err != nil {
		return nil, nil, err
	}
	if s.Titler == nil {
		return nil, nil, errorf(CodeUnavailable, "当前无法起标题")
	}
	return s.runChore(id, "生成标题", func(ctx context.Context) (any, *Error) {
		_, results, err := workflow.TitleSessions(ctx, s.Titler, p.All, s.choreProgress)
		if err != nil {
			return nil, errorf(CodeSession, "%v", err)
		}
		names := map[string]string{}
		var failed []string
		for _, r := range results {
			if r.Err == nil {
				names[r.Session.Path] = r.Name
			} else if !errors.Is(r.Err, context.Canceled) {
				failed = append(failed, r.Session.ID+"："+r.Err.Error())
			}
		}
		if !p.All && len(failed) > 0 {
			return nil, errorf(CodeSession, "%s", failed[0])
		}
		return map[string]any{"notice": fmt.Sprintf("已为 %d 个会话生成标题", len(names)), "names": names, "failed": failed}, nil
	})
}

func (s *Server) choreProgress(done, total int) {
	s.notify("chore/progress", map[string]int{"done": done, "total": total})
}
