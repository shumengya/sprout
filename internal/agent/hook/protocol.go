package hook

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/shumengya/sprout/internal/agent/tool/shell"
)

type Meta struct {
	Cwd             string   `json:"cwd"`
	SessionID       string   `json:"session_id,omitempty"`
	TurnID          string   `json:"turn_id,omitempty"`
	AgentID         string   `json:"agent_id,omitempty"`
	AgentType       string   `json:"agent_type,omitempty"`
	Transcript      string   `json:"transcript_path"`
	AgentTranscript string   `json:"agent_transcript_path,omitempty"`
	PermissionMode  string   `json:"permission_mode"`
	Model           string   `json:"model"`
	Session         *Session `json:"-"`
}

type Input struct {
	Meta
	Event             string         `json:"event"`
	Prompt            string         `json:"prompt,omitempty"`
	AdditionalContext string         `json:"additional_context,omitempty"`
	Tool              *Tool          `json:"tool,omitempty"`
	Result            *Result        `json:"result,omitempty"`
	Reason            string         `json:"reason,omitempty"`
	Answer            string         `json:"answer,omitempty"`
	Source            string         `json:"source,omitempty"`
	Trigger           string         `json:"trigger,omitempty"`
	Summary           string         `json:"compact_summary,omitempty"`
	Status            string         `json:"status,omitempty"`
	Error             string         `json:"error,omitempty"`
	TokenUsage        map[string]int `json:"token_usage,omitempty"`
	StopActive        bool           `json:"stop_hook_active"`
	Block             string         `json:"-"`
}

type Tool struct {
	Alias     string          `json:"-"`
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

func (t *Tool) compatName() string {
	if t.Alias != "" {
		return t.Alias
	}
	name := t.Name
	switch name {
	case "bash", "read", "write", "edit", "glob", "grep", "delete", "agent":
		return strings.ToUpper(name[:1]) + name[1:]
	case "powershell":
		return "PowerShell"
	}
	return name
}

// 只投影已知的内置文件工具，不碰 MCP 和用户自定义参数。
func fileArgs(name string, raw json.RawMessage, from, to string) (json.RawMessage, error) {
	switch name {
	case "read", "write", "edit", "delete":
	default:
		return raw, nil
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil || obj[from] == nil {
		return raw, nil
	}
	if obj[to] != nil {
		return nil, errors.New("参数不能同时包含 path 和 file_path")
	}
	obj[to] = obj[from]
	delete(obj, from)
	return json.Marshal(obj)
}

type payload struct{ text, cwd, event string }

func (in *Input) encode(legacy bool) (payload, error) {
	wire := struct {
		*Input
		HookEventName string          `json:"hook_event_name"`
		ToolName      string          `json:"tool_name,omitempty"`
		ToolUseID     string          `json:"tool_use_id,omitempty"`
		ToolInput     json.RawMessage `json:"tool_input,omitempty"`
		ToolResponse  string          `json:"tool_response,omitempty"`
		LastMessage   string          `json:"last_assistant_message,omitempty"`
	}{Input: in, HookEventName: in.Event, LastMessage: in.Answer}
	if in.Tool != nil && !legacy {
		wire.ToolName, wire.ToolUseID = in.Tool.compatName(), in.Tool.ID
		var err error
		wire.ToolInput, err = fileArgs(in.Tool.Name, in.Tool.Arguments, "path", "file_path")
		if err != nil {
			return payload{}, err
		}
	}
	if in.Result != nil {
		wire.ToolResponse = in.Result.Content
	}
	var data []byte
	var err error
	if legacy {
		data, err = json.Marshal(in)
	} else {
		data, err = json.Marshal(wire)
	}
	if err != nil {
		return payload{}, errors.New("Hook 输入包含无效的 JSON 参数")
	}
	return payload{string(data) + "\n", in.Cwd, in.Event}, nil
}

type specific struct {
	Event      string          `json:"hookEventName"`
	Permission string          `json:"permissionDecision"`
	Reason     string          `json:"permissionDecisionReason"`
	Updated    json.RawMessage `json:"updatedInput"`
	Context    string          `json:"additionalContext"`
}

type decision struct {
	Decision       string          `json:"decision"`
	Continue       *bool           `json:"continue"`
	StopReason     string          `json:"stopReason"`
	SystemMessage  string          `json:"systemMessage"`
	SuppressOutput bool            `json:"suppressOutput"`
	Specific       *specific       `json:"hookSpecificOutput"`
	Action         string          `json:"action"`
	Reason         string          `json:"reason"`
	Arguments      json.RawMessage `json:"arguments"`
	AppendSystem   string          `json:"appendSystem"`
}

func (c command) run(ctx context.Context, p payload) (decision, error) {
	var d decision
	opts := c.opts
	opts.Stdin = p.text
	if !c.legacy {
		if !c.direct {
			opts.Dir = p.cwd
		}
		opts.Env = append(opts.Env, "SPROUT_HOOK_DIR="+c.opts.Dir, "CLAUDE_PROJECT_DIR="+p.cwd)
	}
	out, err := shell.Run(ctx, opts)
	switch {
	case err != nil:
		return d, err
	case out.TimedOut:
		return d, fmt.Errorf("执行超时（%s）", opts.Timeout)
	case out.Truncated:
		return d, errors.New("输出超过上限")
	case out.ExitCode == 2 && !c.legacy:
		d.Decision = "block"
		d.Reason = strings.TrimSpace(out.Stderr)
		return d, nil
	case out.ExitCode != 0:
		return d, fmt.Errorf("退出码 %d", out.ExitCode)
	}
	text := strings.TrimSpace(out.Stdout)
	if text == "" {
		return d, nil
	}
	if !c.legacy && text[0] != '{' {
		switch p.event {
		case SessionStart, UserPromptSubmit, SubagentStart:
			d.Specific = &specific{Event: p.event, Context: text}
			return d, nil
		case PostToolUse, PostToolUseFailure, SessionEnd, PreModelRequest, PostModelRequest, Interrupt:
			return d, nil
		}
	}
	dec := json.NewDecoder(strings.NewReader(text))
	dec.DisallowUnknownFields()
	if text[0] != '{' || !json.Valid([]byte(text)) || dec.Decode(&d) != nil {
		return decision{}, errors.New("stdout 应为空或单个符合协议的 JSON 对象")
	}
	return d, nil
}

func addText(base, extra string) string {
	if base == "" {
		return extra
	}
	if extra == "" {
		return base
	}
	return base + "\n\n" + extra
}

func (d decision) apply(in *Input, rewrite *json.RawMessage, log *slog.Logger) error {
	if d.SystemMessage != "" && !d.SuppressOutput {
		log.Info("Hook 消息", "message", d.SystemMessage)
	}
	var s specific
	if d.Specific != nil {
		s = *d.Specific
		if s.Event != "" && s.Event != in.Event {
			return errors.New("hookEventName 与当前事件不符")
		}
	}
	switch d.Action {
	case "", "allow", "deny", "rewrite":
	default:
		return errors.New("不支持的 action")
	}
	switch d.Decision {
	case "", "approve", "block":
	default:
		return errors.New("不支持的 decision")
	}
	switch s.Permission {
	case "", "allow", "deny", "ask":
	default:
		return errors.New("不支持的 permissionDecision")
	}
	if s.Permission != "" && in.Event != PreToolUse && in.Event != BeforeTool {
		return errors.New("只有工具执行前可返回 permissionDecision")
	}
	if d.Action == "deny" || d.Decision == "block" || s.Permission == "deny" || s.Permission == "ask" || d.Continue != nil && !*d.Continue {
		reason := d.Reason
		if s.Reason != "" {
			reason = s.Reason
		}
		if d.StopReason != "" {
			reason = d.StopReason
		}
		if reason == "" {
			reason = "Hook 拒绝执行"
		}
		switch in.Event {
		case Stop, SubagentStop:
			if d.Continue == nil || *d.Continue {
				in.Block = addText(in.Block, reason)
			}
			return nil
		case PostToolUse, PostToolUseFailure:
			in.AdditionalContext = addText(in.AdditionalContext, addText(reason, s.Context))
			return nil
		default:
			return errors.New(reason)
		}
	}
	if (d.Action == "rewrite") != (d.Arguments != nil) || (d.Reason != "" && d.Decision == "") {
		return errors.New("替换参数须指定 rewrite，拒绝须指定 deny")
	}
	raw := d.Arguments
	if s.Updated != nil {
		if raw != nil {
			return errors.New("不能同时使用 arguments 和 updatedInput")
		}
		raw = s.Updated
	}
	if raw != nil {
		if (in.Event != PreToolUse && in.Event != BeforeTool) || raw[0] != '{' {
			return errors.New("工具执行前的改写必须是参数对象")
		}
		if s.Updated != nil {
			var err error
			raw, err = fileArgs(in.Tool.Name, raw, "file_path", "path")
			if err != nil {
				return err
			}
		}
		if *rewrite != nil && !bytes.Equal(*rewrite, raw) {
			return errors.New("并行 Hook 改写冲突，请设置 sequential: true")
		}
		*rewrite = raw
	}
	if d.AppendSystem != "" && in.Event != BeforeModelRequest {
		return errors.New("只有 BeforeModelRequest 可用 appendSystem")
	}
	in.AdditionalContext = addText(in.AdditionalContext, addText(d.AppendSystem, s.Context))
	return nil
}
