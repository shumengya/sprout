package workflow

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/shumengya/sprout/internal/agent"
	"github.com/shumengya/sprout/internal/agent/event"
	"github.com/shumengya/sprout/internal/agent/tool/file"
)

const planInstructions = `

【/plan · 只读讨论】本轮只调研和修订方案，绝不实施。可用 read 列目录、按 query 搜索或阅读文件；不能运行命令。基于实际证据区分已知事实和假设。
最终回答直接输出以“# 标题”开头的完整 Markdown 文档，不加外层代码围栏或寒暄，Sprout 会把它保存为计划。写明目标和范围、现状与依据、分步改动、验证方法和待确认问题。根据本轮意见修改，保留未受影响的决定和用户手工修改；信息不足时列出待讨论项，不要编造。
以下是本轮开始时的 Markdown，以此为准（空表示新计划）：
`

type Plan struct {
	ID, Path string
	// 生成期间由该轮独占；TurnFinished 送达后才由界面用于确认。
	Reviewed string
}

var planIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

func NewPlan(dir string, now time.Time) *Plan {
	return RestorePlan(dir, now.Format("20060102-150405")+"-"+rand.Text()[:10])
}

func RestorePlan(dir, id string) *Plan {
	// 会话文件可以来自外部，只接受标识，不从历史恢复任意可写路径。
	if dir == "" || !planIDPattern.MatchString(id) {
		return nil
	}
	return &Plan{ID: id, Path: filepath.Join(dir, "plans", id+".md")}
}

func LastPlanID(events []event.Event) string {
	for i := len(events) - 1; i >= 0; i-- {
		if ts, ok := events[i].(event.TurnStarted); ok {
			return ts.PlanID
		}
	}
	return ""
}

func ReadPlan(path string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return "", errors.New("计划必须是 1 MiB 以内的普通 Markdown 文件")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	if !utf8.Valid(b) || strings.TrimSpace(string(b)) == "" {
		return "", errors.New("计划文件为空或不是 UTF-8 文本")
	}
	return string(b), nil
}

func (p *Plan) Discuss(ctx context.Context, runner interface {
	Run(context.Context, agent.Input, event.Sink) error
}, in agent.Input, sink event.Sink) error {
	in.PlanID, in.Queued = p.ID, nil
	p.Reviewed = ""
	before, err := ReadPlan(p.Path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		sink.Emit(event.Error{Message: "读取计划失败：" + err.Error()})
		sink.Emit(event.TurnFinished{Reason: event.ReasonError})
		return err
	}
	in.PlanContext = planInstructions + before
	var draft string
	var end event.TurnFinished
	runErr := runner.Run(ctx, in, event.SinkFunc(func(ev event.Event) {
		switch e := ev.(type) {
		case event.MessageCompleted:
			if len(e.ToolCalls) == 0 {
				draft = strings.TrimSpace(e.Content) + "\n"
			}
		case event.TurnFinished:
			// 不在内核持有会话锁时写 Markdown；保存完成前界面仍处于生成中。
			end = e
			return
		}
		sink.Emit(ev)
	}))
	if end.Reason == event.ReasonStop && ctx.Err() == nil {
		if err := p.Save(before, draft); err != nil {
			sink.Emit(event.Error{Message: "计划未保存：" + err.Error()})
		} else {
			p.Reviewed = draft
		}
	}
	if end.Reason != "" {
		sink.Emit(end)
	}
	return runErr
}

func (p *Plan) Save(before, draft string) error {
	if !strings.HasPrefix(draft, "# ") {
		return errors.New("本轮回答不是以一级标题开头的 Markdown 计划，请继续讨论")
	}
	if len(draft) > 1<<20 {
		return errors.New("文档超过 1 MiB，请让模型精简计划")
	}
	current, err := ReadPlan(p.Path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if current != before {
		return errors.New("生成期间文档已被外部修改，未覆盖。请用 /plan 查看后继续讨论")
	}
	return file.WriteAtomic(p.Path, draft, 0600)
}

// Execution 只使用刚重读且与用户确认版本逐字一致的正文。
func Execution(approved, current string) (agent.Input, bool) {
	if approved == "" || approved != current {
		return agent.Input{}, false
	}
	return agent.Input{Text: "已退出只读计划模式。请按以下已确认的 Markdown 方案实施并验证，报告结果和未完成项。以本次确认的正文为准：\n\n" + current}, true
}
