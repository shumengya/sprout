package rpc

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"

	"github.com/shumengya/sprout/internal/agent/memory"
)

type memoryScope struct {
	Scope   string   `json:"scope"`
	Dir     string   `json:"dir"`
	Enabled bool     `json:"enabled"`
	Auto    bool     `json:"auto"`
	Files   []string `json:"files"`
}

func (s *Server) memoryCommand(id json.RawMessage, method string, params json.RawMessage) (any, func(), *Error) {
	if method == "memory/list" {
		list := make([]memoryScope, 0, len(s.Memories))
		for _, scope := range s.Memories {
			cfg, err := scope.Settings()
			if err != nil {
				return nil, nil, errorf(CodeSettings, "%v", err)
			}
			files, err := scope.Files()
			if err != nil {
				return nil, nil, errorf(CodeSettings, "%v", err)
			}
			list = append(list, memoryScope{scope.Label, scope.Dir(), cfg.Enable, cfg.Auto, files})
		}
		return map[string]any{"scopes": list}, nil, nil
	}
	var p struct {
		Scope   string  `json:"scope"`
		Name    string  `json:"name"`
		Before  *string `json:"before"`
		Text    *string `json:"text"`
		Enabled *bool   `json:"enabled"`
		Auto    *bool   `json:"auto"`
	}
	if err := decodeParams(params, &p); err != nil {
		return nil, nil, err
	}
	i := slices.IndexFunc(s.Memories, func(m memory.Scope) bool { return m.Label == p.Scope })
	if i < 0 {
		return nil, nil, errorf(CodeInvalidParams, "未知记忆范围")
	}
	scope := s.Memories[i]
	if method != "memory/read" && s.busy() {
		return nil, nil, errBusy()
	}
	var err error
	switch method {
	case "memory/set":
		switch {
		case p.Enabled != nil && p.Auto == nil:
			err = scope.SetEnabled(*p.Enabled)
		case p.Auto != nil && p.Enabled == nil:
			err = scope.SetAuto(*p.Auto)
		default:
			return nil, nil, errorf(CodeInvalidParams, "请指定 enabled 或 auto 其中一项")
		}
	case "memory/organize":
		if s.OrganizeMemory == nil || !s.b.Info().Available {
			return nil, nil, errorf(CodeUnavailable, "当前不能整理记忆")
		}
		ctx, finish := s.begin()
		go func() {
			report, err := s.OrganizeMemory(ctx, scope)
			var rpcErr *Error
			if ctx.Err() != nil {
				rpcErr = errorf(CodeCancelled, "记忆整理已取消")
			} else if err != nil {
				rpcErr = errorf(CodeSettings, "%s", report.Summary(err))
			}
			finish(func() {
				if len(id) > 0 {
					s.reply(id, map[string]string{"notice": report.Summary(nil)}, rpcErr)
				}
			})
		}()
		return pending{}, nil, nil
	default:
		// 外部请求只接受当前层列出的文件名；尚未创建的索引也在列表中。
		files, readErr := scope.Files()
		if readErr != nil {
			return nil, nil, errorf(CodeSettings, "%v", readErr)
		}
		if !slices.Contains(files, p.Name) {
			return nil, nil, errorf(CodeInvalidParams, "未知记忆文件")
		}
		st, statErr := os.Lstat(filepath.Join(scope.Dir(), p.Name))
		if (statErr == nil && !st.Mode().IsRegular()) || (statErr != nil && !errors.Is(statErr, os.ErrNotExist)) {
			return nil, nil, errorf(CodeSettings, "无法访问普通记忆文件")
		}
		switch method {
		case "memory/read":
			var text string
			text, err = scope.Read(p.Name)
			if err == nil {
				return map[string]string{"text": text}, nil, nil
			}
		case "memory/save":
			if p.Before == nil || p.Text == nil {
				return nil, nil, errorf(CodeInvalidParams, "需要 before 和 text")
			}
			err = scope.Save(p.Name, *p.Before, *p.Text)
		case "memory/delete":
			err = scope.Delete(p.Name)
		}
	}
	if err != nil {
		return nil, nil, errorf(CodeSettings, "%v", err)
	}
	return struct{}{}, nil, nil
}
