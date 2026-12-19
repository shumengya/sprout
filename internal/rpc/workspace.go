package rpc

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"

	"github.com/shumengya/sprout/internal/agent/platform"
)

type workspaceFolder struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// 只浏览一层，不装配项目、不触发项目里的配置；选定后才由 session/new 切换。
func listWorkspace(params json.RawMessage) (any, func(), *Error) {
	var p struct {
		Path string `json:"path"`
	}
	if err := decodeParams(params, &p); err != nil {
		return nil, nil, err
	}
	if p.Path == "" {
		roots, err := platform.WorkspaceRoots()
		if err != nil {
			return nil, nil, errorf(CodeSession, "读取磁盘失败：%v", err)
		}
		home, _ := os.UserHomeDir()
		return map[string]any{"roots": roots, "home": home}, nil, nil
	}
	if !filepath.IsAbs(p.Path) {
		return nil, nil, errorf(CodeInvalidParams, "工作目录必须是绝对路径")
	}
	dir := filepath.Clean(p.Path)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil, errorf(CodeSession, "无法打开文件夹：%v", err)
	}
	folders := []workspaceFolder{}
	for _, entry := range entries {
		path := filepath.Join(dir, entry.Name())
		if !entry.IsDir() {
			if entry.Type()&os.ModeSymlink == 0 {
				continue
			}
			if target, err := os.Stat(path); err != nil || !target.IsDir() {
				continue
			}
		}
		folders = append(folders, workspaceFolder{entry.Name(), path})
	}
	var trail []workspaceFolder
	for {
		parent := filepath.Dir(dir)
		if parent == dir {
			trail = append(trail, workspaceFolder{dir, dir})
			break
		}
		trail = append(trail, workspaceFolder{filepath.Base(dir), dir})
		dir = parent
	}
	slices.Reverse(trail)
	return map[string]any{"trail": trail, "folders": folders}, nil, nil
}

// 系统对话框可能长时间等待用户操作，不占用 RPC 读循环或对话轮次。
func (s *Server) pickWorkspace(id json.RawMessage) (any, func(), *Error) {
	if s.PickFolder == nil || len(id) == 0 {
		return map[string]bool{"supported": false}, nil, nil
	}
	if s.busy() || !s.picking.CompareAndSwap(false, true) {
		return nil, nil, errBusy()
	}
	cwd := s.b.Info().Cwd
	go func() {
		path, err := s.PickFolder(cwd, s.closed)
		s.picking.Store(false)
		select {
		case <-s.closed:
			return
		default:
		}
		if err != nil {
			s.reply(id, nil, errorf(CodeSession, "%v", err))
			return
		}
		s.reply(id, map[string]any{"supported": true, "path": path}, nil)
	}()
	return pending{}, nil, nil
}
