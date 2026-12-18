package workflow

import (
	"context"
	"time"
)

// SessionInfo 是 session/list 里的一项。会话按 Path 定位：重命名、删除都用它。
type SessionInfo struct {
	ID       string    `json:"id"`
	Path     string    `json:"path"`
	Prompt   string    `json:"prompt"` // 第一条提问
	Name     string    `json:"name"`   // 用户起的名字，没起过为空
	Cwd      string    `json:"cwd"`
	Provider string    `json:"provider"`
	Model    string    `json:"model"`
	Updated  time.Time `json:"updated"`
	Turns    int       `json:"turns"`
	Current  bool      `json:"current"` // 是当前正在写的会话
}

// Title 是列表里显示的标题：起过名字用名字，否则用第一条提问。
func (s SessionInfo) Title() string {
	if s.Name != "" {
		return s.Name
	}
	return s.Prompt
}

// Tidier 让模型挑出当前工作目录下没用的会话并归档（/tidy），由宿主提供实现。
type Tidier interface {
	// Tidy 阻塞到处理完或 ctx 取消；progress(done, total) 报告已经判断过的会话数，在后台 goroutine 里调用。
	Tidy(ctx context.Context, progress func(done, total int)) (TidyResult, error)
}

// TidyResult 是 /tidy 的结果。
type TidyResult struct {
	Candidates int           // 符合条件、要交给模型判断的会话数
	Checked    int           // 模型实际判断过的会话数
	Archived   []SessionInfo // 已归档的会话
	Failed     []string      // 读取、判断或归档失败的说明，每项一行
}

// Titler 让模型总结会话并起标题（/title），由宿主提供实现。
type Titler interface {
	// Targets 返回要起标题的会话：all 为 false 时只有当前会话，否则是当前工作目录下还没起名的会话。
	// 当前会话还没有对话时返回 agent.ErrNothingToTitle。
	Targets(all bool) ([]SessionInfo, error)
	// Title 让模型总结会话 path 并写回名字，返回新名字。它会阻塞到模型返回，ctx 用于取消。
	Title(ctx context.Context, path string) (string, error)
}

type TitleResult struct {
	Session SessionInfo
	Name    string
	Err     error
}

// TitleSessions 逐个写回；取消时保留已经完成的标题，单项失败不影响后续会话。
func TitleSessions(ctx context.Context, t Titler, all bool, progress func(done, total int)) (int, []TitleResult, error) {
	targets, err := t.Targets(all)
	if err != nil {
		return 0, nil, err
	}
	progress(0, len(targets))
	var results []TitleResult
	for _, item := range targets {
		if ctx.Err() != nil {
			break
		}
		name, err := t.Title(ctx, item.Path)
		results = append(results, TitleResult{item, name, err})
		progress(len(results), len(targets))
	}
	return len(targets), results, nil
}
