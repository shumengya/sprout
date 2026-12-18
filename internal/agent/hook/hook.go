// Package hook 实现 hooks.jsonc 的命令执行和决策协议，不依赖界面或模型厂商。
package hook

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/shumengya/sprout/internal/agent/platform"
	"github.com/shumengya/sprout/internal/agent/tool/shell"
)

const (
	SessionStart       = "SessionStart"
	SessionEnd         = "SessionEnd"
	UserPromptSubmit   = "UserPromptSubmit"
	PreToolUse         = "PreToolUse"
	PostToolUse        = "PostToolUse"
	PostToolUseFailure = "PostToolUseFailure"
	PreModelRequest    = "PreModelRequest"
	PostModelRequest   = "PostModelRequest"
	PreCompact         = "PreCompact"
	PostCompact        = "PostCompact"
	SubagentStart      = "SubagentStart"
	SubagentStop       = "SubagentStop"
	Stop               = "Stop"
	Interrupt          = "Interrupt"
	BeforeModelRequest = "BeforeModelRequest"
	BeforeTool         = "BeforeTool"
	AfterTool          = "AfterTool"
	TurnFinished       = "TurnFinished"
)

// Rule 的扁平字段保留首版直接执行和毫秒超时语义，不与分组格式混用。
type Rule struct {
	Matcher    string    `json:"matcher"`
	Sequential bool      `json:"sequential"`
	Hooks      []Handler `json:"hooks"`
	Enable     *bool     `json:"enable"`
	Command    string    `json:"command"`
	Args       []string  `json:"args"`
	Timeout    int       `json:"timeout"`
}

type Handler struct {
	Type           string   `json:"type"`
	Name           string   `json:"name"`
	Enable         *bool    `json:"enable"`
	Command        string   `json:"command"`
	CommandWindows string   `json:"commandWindows"`
	Args           []string `json:"args"`
	Shell          string   `json:"shell"`
	Timeout        int      `json:"timeout"`
	StatusMessage  string   `json:"statusMessage"`
	Async          bool     `json:"async"`
}

type command struct {
	label, status, name   string
	opts                  shell.Options
	legacy, async, direct bool
}

type group struct {
	match      *regexp.Regexp
	sequential bool
	commands   []command
}

type Set map[string][]group

// Description 只公开已编译的处理器元数据，命令、参数和环境变量可能包含凭证。
type Description struct {
	Event, Name, Dir, Matcher string
	Timeout                   time.Duration
	Async, Sequential         bool
}

func (s Set) Describe() []Description {
	var out []Description
	for _, event := range slices.Sorted(maps.Keys(s)) {
		for _, g := range s[event] {
			matcher := "*"
			if g.match != nil {
				matcher = g.match.String()
			}
			for _, c := range g.commands {
				out = append(out, Description{Event: event, Name: c.name, Dir: c.opts.Dir, Matcher: matcher,
					Timeout: c.opts.Timeout, Async: c.async, Sequential: g.sequential})
			}
		}
	}
	return out
}

// SetPluginEnv 只修改当前包编译出的命令，不污染其他插件或宿主进程。
func (s Set) SetPluginEnv(root, data string) {
	for _, groups := range s {
		for _, g := range groups {
			for i := range g.commands {
				g.commands[i].opts.Env = []string{"SPROUT_PLUGIN_ROOT=" + root, "SPROUT_PLUGIN_DATA=" + data}
			}
		}
	}
}

func Compile(dir string, rules map[string][]Rule, shells platform.Shells) (Set, error) {
	set := make(Set)
	for name, list := range rules {
		switch name {
		case SessionStart, SessionEnd, UserPromptSubmit, PreToolUse, PostToolUse, PostToolUseFailure, PreModelRequest, PostModelRequest, SubagentStart, SubagentStop, PreCompact, PostCompact, Stop, Interrupt, BeforeModelRequest, BeforeTool, AfterTool, TurnFinished:
		default:
			return nil, fmt.Errorf("未知事件 %q", name)
		}
		for i, r := range list {
			label := fmt.Sprintf("%s: hooks.%s[%d]", filepath.Join(dir, "hooks.jsonc"), name, i)
			g := group{sequential: r.Sequential}
			if r.Matcher != "" {
				switch name {
				case BeforeTool, AfterTool, PreToolUse, PostToolUse, PostToolUseFailure, SessionStart, SessionEnd, SubagentStart, SubagentStop, PreCompact, PostCompact:
				default:
					return nil, fmt.Errorf("%s 不支持 matcher", label)
				}
				if r.Matcher != "*" {
					pattern := r.Matcher
					if r.Hooks == nil {
						pattern = "^(?:" + pattern + ")$"
					}
					var err error
					g.match, err = regexp.Compile(pattern)
					if err != nil {
						return nil, fmt.Errorf("%s.matcher: %w", label, err)
					}
				}
			}
			legacy := r.Hooks == nil
			if legacy {
				if name != BeforeTool && name != AfterTool && name != BeforeModelRequest && name != TurnFinished {
					return nil, fmt.Errorf("%s 需要 hooks 命令数组", label)
				}
				if r.Sequential {
					return nil, fmt.Errorf("%s.sequential 只能用于 hooks 分组", label)
				}
				r.Hooks = []Handler{{Type: "command", Command: r.Command, Args: r.Args, Timeout: r.Timeout, Enable: r.Enable}}
			} else if r.Command != "" || r.Args != nil || r.Timeout != 0 || r.Enable != nil || len(r.Hooks) == 0 {
				return nil, fmt.Errorf("%s 需要非空 hooks 数组，不能同时声明扁平命令", label)
			}
			for j, h := range r.Hooks {
				id := label
				if !legacy {
					id += fmt.Sprintf(".hooks[%d]", j)
				}
				if h.Type != "command" {
					return nil, fmt.Errorf("%s.type 只支持 command", id)
				}
				if h.Enable != nil && !*h.Enable {
					continue
				}
				if h.Name != "" {
					id += " (" + h.Name + ")"
				}
				if h.Async && (legacy || name == PreToolUse || name == BeforeTool || name == UserPromptSubmit || name == BeforeModelRequest || name == PreCompact || name == SessionEnd || name == Interrupt) {
					return nil, fmt.Errorf("%s 不支持异步决策或退出后运行", id)
				}
				opts, err := h.options(dir, legacy, shells)
				if err != nil {
					return nil, fmt.Errorf("%s: %w", id, err)
				}
				g.commands = append(g.commands, command{label: id, name: h.Name, status: h.StatusMessage, opts: opts, legacy: legacy, async: h.Async, direct: h.Args != nil})
			}
			if len(g.commands) > 0 {
				set[name] = append(set[name], g)
			}
		}
	}
	return set, nil
}

func (h Handler) options(dir string, legacy bool, sh platform.Shells) (shell.Options, error) {
	// shell.Run 将 80% 分给 stdout，留出 1 MiB 供改写长文本参数。
	opts := shell.Options{Dir: dir, MaxOutput: 1280 * 1024}
	unit, defaultTimeout := time.Second, 600
	if legacy {
		unit, defaultTimeout = time.Millisecond, 5000
	}
	if h.Timeout == 0 {
		h.Timeout = defaultTimeout
	}
	if h.Timeout < 0 || h.Timeout > int(10*time.Minute/unit) {
		return opts, errors.New("timeout 无效，最长 10 分钟（分组用秒，旧式命令用毫秒）")
	}
	opts.Timeout = time.Duration(h.Timeout) * unit
	windowsOverride := sh.Windows && h.CommandWindows != ""
	if windowsOverride {
		h.Command = h.CommandWindows
	}
	if strings.TrimSpace(h.Command) == "" {
		return opts, errors.New("command 不能为空")
	}
	if legacy || h.Args != nil {
		if h.Shell != "" {
			return opts, errors.New("args 直接执行，不能同时指定 shell")
		}
		opts.Path, opts.Args = h.Command, h.Args
		if !filepath.IsAbs(opts.Path) && filepath.Base(opts.Path) != opts.Path {
			opts.Path = filepath.Join(dir, opts.Path)
		}
		return opts, nil
	}
	if h.Shell == "" {
		h.Shell = "bash"
		if windowsOverride || (sh.Bash == nil && sh.PowerShell != nil) {
			h.Shell = "powershell"
		}
	}
	switch h.Shell {
	case "bash":
		if sh.Bash == nil {
			return opts, errors.New("未检测到 Bash，请指定可用的 shell 或使用 args")
		}
		opts.Path = sh.Bash.Path
		opts.Args = []string{"--noprofile", "--norc", "-c", h.Command}
	case "powershell":
		if sh.PowerShell == nil {
			return opts, errors.New("未检测到 PowerShell，请使用 args 指定解释器")
		}
		opts.Path = sh.PowerShell.Path
		opts.Args = []string{"-NoProfile", "-NonInteractive", "-Command", h.Command}
	default:
		return opts, errors.New("shell 应为 bash 或 powershell")
	}
	return opts, nil
}

func (g group) matches(in *Input) bool {
	if g.match == nil {
		return true
	}
	switch in.Event {
	case SessionStart:
		return g.match.MatchString(in.Source)
	case SessionEnd:
		return g.match.MatchString(in.Reason)
	case SubagentStart, SubagentStop:
		return g.match.MatchString(in.AgentType)
	case PreCompact, PostCompact:
		return g.match.MatchString(in.Trigger)
	default:
		return g.match.MatchString(in.Tool.Name) || (!g.commands[0].legacy && g.match.MatchString(in.Tool.compatName()))
	}
}

// 同一并行组看到相同输入，按声明顺序合并。任意拒绝优先，互相冲突的改写不能悄悄覆盖。
func (s Set) Run(ctx context.Context, in *Input, log *slog.Logger) error {
	for _, g := range s[in.Event] {
		if !g.matches(in) {
			continue
		}
		for cmds := g.commands; len(cmds) > 0; {
			batch := cmds
			if g.sequential {
				batch = batch[:1]
			}
			cmds = cmds[len(batch):]
			if err := ctx.Err(); err != nil {
				return err
			}
			type result struct {
				d   decision
				err error
			}
			data, err := in.encode(batch[0].legacy)
			if err != nil {
				return fmt.Errorf("%s: %w", batch[0].label, err)
			}
			results := make([]result, len(batch))
			var wg sync.WaitGroup
			for i, c := range batch {
				if c.status != "" {
					log.Info("Hook", "hook", c.label, "status", c.status)
				}
				if c.async {
					if in.Session == nil || !in.Session.active {
						results[i].err = errors.New("异步 Hook 缺少活动会话")
						continue
					}
					in.Session.launch(func(bg context.Context) {
						if _, err := c.run(bg, data); err != nil && bg.Err() == nil {
							log.Warn("异步 Hook 失败", "hook", c.label, "error", err)
						}
					})
					continue
				}
				run := func() { results[i].d, results[i].err = c.run(ctx, data) }
				if len(batch) == 1 {
					run()
				} else {
					wg.Go(run)
				}
			}
			wg.Wait()
			if ctx.Err() != nil {
				return ctx.Err()
			}
			var rewrite json.RawMessage
			for i, res := range results {
				c := batch[i]
				if res.err == nil {
					res.err = res.d.apply(in, &rewrite, log)
				}
				if res.err == nil {
					if (in.Event == Stop || in.Event == SubagentStop) && res.d.Continue != nil && !*res.d.Continue {
						in.Block = ""
						return nil
					}
					continue
				}
				err := fmt.Errorf("%s: %w", c.label, res.err)
				switch in.Event {
				case PreToolUse, BeforeTool, BeforeModelRequest, UserPromptSubmit, PreCompact:
					return err
				default:
					log.Warn("Hook 执行失败", "error", err, "turn", in.TurnID)
				}
			}
			if rewrite != nil {
				in.Tool.Arguments = rewrite
			}
		}
	}
	return nil
}
