// Package hook 执行 hook.jsonc 声明的短命命令，不依赖界面或模型协议。
package hook

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/shumengya/sprout/internal/agent/tool/shell"
)

const (
	BeforeModelRequest = "BeforeModelRequest"
	BeforeTool         = "BeforeTool"
	AfterTool          = "AfterTool"
	TurnFinished       = "TurnFinished"
)

type Rule struct {
	Enable  *bool    `json:"enable"`
	Matcher string   `json:"matcher"`
	Command string   `json:"command"`
	Args    []string `json:"args"`
	Timeout int      `json:"timeout"`
}

type command struct {
	label string
	match *regexp.Regexp
	opts  shell.Options
}

// Set 构造后只读，可由主代理、子代理和后台工具共享。
type Set map[string][]command

func Compile(dir string, rules map[string][]Rule) (Set, error) {
	set := make(Set)
	for name, list := range rules {
		switch name {
		case BeforeModelRequest, BeforeTool, AfterTool, TurnFinished:
		default:
			return nil, fmt.Errorf("未知事件 %q", name)
		}
		for i, r := range list {
			label := fmt.Sprintf("hook.jsonc: hooks.%s[%d]", name, i)
			if strings.TrimSpace(r.Command) == "" {
				return nil, fmt.Errorf("%s.command 不能为空", label)
			}
			if r.Timeout < 0 || r.Timeout > 600000 {
				return nil, fmt.Errorf("%s.timeout 必须在 0 到 600000 毫秒之间", label)
			}
			if r.Timeout == 0 {
				r.Timeout = 5000
			}
			var match *regexp.Regexp
			if r.Matcher != "" {
				if name != BeforeTool && name != AfterTool {
					return nil, fmt.Errorf("%s 不支持 matcher", label)
				}
				if r.Matcher != "*" {
					var err error
					match, err = regexp.Compile("^(?:" + r.Matcher + ")$")
					if err != nil {
						return nil, fmt.Errorf("%s.matcher: %w", label, err)
					}
				}
			}
			if r.Enable != nil && !*r.Enable {
				continue
			}
			if !filepath.IsAbs(r.Command) && filepath.Base(r.Command) != r.Command {
				r.Command = filepath.Join(dir, r.Command)
			}
			// shell.Run 将 80% 分给 stdout，留出 1 MiB 供改写长文本参数。
			opts := shell.Options{Dir: dir, Path: r.Command, Args: r.Args, Timeout: time.Duration(r.Timeout) * time.Millisecond, MaxOutput: 1280 * 1024}
			set[name] = append(set[name], command{label: label, match: match, opts: opts})
		}
	}
	return set, nil
}

type Meta struct {
	Cwd       string `json:"cwd"`
	SessionID string `json:"session_id,omitempty"`
	TurnID    string `json:"turn_id"`
	AgentID   string `json:"agent_id,omitempty"`
	Model     string `json:"model"`
}

type Input struct {
	Meta
	Event             string  `json:"event"`
	Prompt            string  `json:"prompt,omitempty"`
	AdditionalContext string  `json:"additional_context,omitempty"`
	Tool              *Tool   `json:"tool,omitempty"`
	Result            *Result `json:"result,omitempty"`
	Reason            string  `json:"reason,omitempty"`
	Answer            string  `json:"answer,omitempty"`
}

type Tool struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

type Result struct {
	Content    string `json:"content"`
	Error      string `json:"error,omitempty"`
	ExitCode   int    `json:"exit_code"`
	TimedOut   bool   `json:"timed_out"`
	Cancelled  bool   `json:"cancelled"`
	Background bool   `json:"background"`
	DurationMS int64  `json:"duration_ms"`
}

type decision struct {
	Action       string          `json:"action"`
	Reason       string          `json:"reason"`
	Arguments    json.RawMessage `json:"arguments"`
	AppendSystem string          `json:"appendSystem"`
}

// Run 仅改写本次输入副本。观察者失败互不影响；决策失败或拒绝立即结束当前链。
func (s Set) Run(ctx context.Context, in *Input, log *slog.Logger) error {
	for _, c := range s[in.Event] {
		if c.match != nil && !c.match.MatchString(in.Tool.Name) {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := c.run(ctx, in); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			err = fmt.Errorf("%s: %w", c.label, err)
			if in.Event == BeforeTool || in.Event == BeforeModelRequest {
				return err
			}
			log.Warn("Hook 执行失败", "error", err, "turn", in.TurnID)
		}
	}
	return nil
}

func (c command) run(ctx context.Context, in *Input) error {
	data, err := json.Marshal(in)
	if err != nil {
		return errors.New("Hook 输入包含无效的 JSON 参数")
	}
	opts := c.opts
	opts.Stdin = string(data) + "\n"
	out, err := shell.Run(ctx, opts)
	switch {
	case err != nil:
		return err
	case out.TimedOut:
		return fmt.Errorf("执行超时（%s）", opts.Timeout)
	case out.ExitCode != 0:
		return fmt.Errorf("退出码 %d", out.ExitCode)
	case out.Truncated:
		return errors.New("输出超过上限")
	}
	text := strings.TrimSpace(out.Stdout)
	if text == "" {
		return nil
	}
	var d decision
	dec := json.NewDecoder(strings.NewReader(text))
	dec.DisallowUnknownFields()
	if text[0] != '{' || dec.Decode(&d) != nil || dec.Decode(new(any)) != io.EOF {
		return errors.New("stdout 应为空或单个符合协议的 JSON 对象")
	}
	switch d.Action {
	case "deny":
		if in.Event != BeforeTool && in.Event != BeforeModelRequest {
			return errors.New("观察事件不能拒绝执行")
		}
		if d.Reason == "" {
			d.Reason = "Hook 拒绝执行"
		}
		return errors.New(d.Reason)
	case "rewrite":
		if in.Event != BeforeTool || d.Reason != "" || len(d.Arguments) == 0 || d.Arguments[0] != '{' || d.AppendSystem != "" {
			return errors.New("只有 BeforeTool 可用 rewrite，arguments 必须为对象")
		}
		in.Tool.Arguments = d.Arguments
	case "", "allow":
		if d.Arguments != nil || d.Reason != "" {
			return errors.New("替换参数须指定 rewrite，拒绝须指定 deny")
		}
		if d.AppendSystem != "" {
			if in.Event != BeforeModelRequest {
				return errors.New("只有 BeforeModelRequest 可用 appendSystem")
			}
			if in.AdditionalContext != "" {
				in.AdditionalContext += "\n\n"
			}
			in.AdditionalContext += d.AppendSystem
		}
	default:
		return errors.New("不支持的 action，应为 allow、deny 或 rewrite")
	}
	return nil
}
