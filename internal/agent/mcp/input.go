package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
)

// 服务端向客户端要输入的两种请求：elicitation（向用户收集信息）与 sampling（借用客户端的模型生成）。
// 旧版协议里它们是服务端发来的真正的 JSON-RPC 请求；2026-07-28 里改成工具调用结果里的 input_required
// （MRTR），客户端补全后带着答案重发原请求。两条路最终都落到 Client.input。

// ElicitRequest 的 URL 非空时只确认打开外部页面，不收集表单内容。
type ElicitRequest struct {
	Mode    string `json:"mode"`
	URL     string `json:"url"`
	ID      string `json:"elicitationId"`
	Message string `json:"message"`
	// Schema 是 requestedSchema：扁平对象，属性只有 string / number / integer / boolean 与枚举。
	Schema json.RawMessage `json:"requestedSchema"`
}

// ElicitResult 是用户的回答。Action 取 accept、decline、cancel；只有 accept 带 Content。
type ElicitResult struct {
	Action  string         `json:"action"`
	Content map[string]any `json:"content,omitempty"`
}

// Elicitation 的三种动作。
const (
	ElicitAccept  = "accept"
	ElicitDecline = "decline"
	ElicitCancel  = "cancel"
)

// Text 用于确认摘要，原始块保留给模型。
type SampleMessage struct {
	Role   string
	Text   string
	Blocks []SampleBlock
}

type SampleBlock struct {
	Content
	ID         string          `json:"id"`
	Input      json.RawMessage `json:"input"`
	ToolUseID  string          `json:"toolUseId"`
	Result     []Content       `json:"content"`
	Structured json.RawMessage `json:"structuredContent"`
	IsError    bool            `json:"isError"`
}

type SampleCall struct {
	ID, Name string
	Input    json.RawMessage
}

// SampleRequest 是服务端请求客户端用模型生成一段回复。
type SampleRequest struct {
	Tools        []ToolInfo
	ToolChoice   string
	SystemPrompt string
	Messages     []SampleMessage
	MaxTokens    int
	// ModelHints 是 modelPreferences.hints 里的模型名提示。客户端只有当前这一个模型，仅作展示。
	ModelHints []string
}

// SampleResult 是生成的回复。
type SampleResult struct {
	Calls      []SampleCall
	Text       string
	Model      string
	StopReason string
}

// ElicitFunc 与 SampleFunc 由界面层提供。返回 error 表示用户拒绝或无法处理，
// 会原样转成给服务端的错误。
type (
	ElicitFunc func(ctx context.Context, server string, req ElicitRequest) (ElicitResult, error)
	SampleFunc func(ctx context.Context, server string, req SampleRequest) (SampleResult, error)
)

// clientCapabilities 返回握手时声明的客户端能力：只声明界面真的接了的，
// 规范要求服务端不得使用未声明的能力。
func (s Spec) clientCapabilities() map[string]any {
	caps := map[string]any{}
	if s.Elicit != nil {
		caps["elicitation"] = map[string]any{"form": map[string]any{}, "url": map[string]any{}}
	}
	if s.Sample != nil {
		caps["sampling"] = map[string]any{"tools": map[string]any{}}
	}
	return caps
}

// 用户拒绝采样时用的错误码，沿用规范示例里的 -1。
const codeUserRejected = -1

// input 处理一条服务端发来的输入请求，旧版的服务端请求与 MRTR 的 inputRequests 共用。
// 返回值是要放进 result 的对象；失败时是要回给服务端的 JSON-RPC 错误。
func (c *Client) input(ctx context.Context, method string, params json.RawMessage) (any, *rpcError) {
	switch method {
	case "ping":
		return map[string]any{}, nil
	case "roots/list":
		return map[string]any{"roots": []any{}}, nil
	case "elicitation/create":
		if c.spec.Elicit == nil {
			return nil, &rpcError{Code: -32601, Message: "客户端没有启用 elicitation"}
		}
		var p ElicitRequest
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, &rpcError{Code: -32602, Message: "elicitation/create 参数无效: " + err.Error()}
		}
		switch p.Mode {
		case "url":
			u, err := url.Parse(p.URL)
			if err != nil || u.Hostname() == "" || u.User != nil || checkEndpoint(p.URL) != nil || strings.ContainsAny(p.URL, "\\\" ") || strings.IndexFunc(p.URL, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) >= 0 || len(p.Schema) > 0 || (!c.stateless && p.ID == "") {
				return nil, &rpcError{Code: -32602, Message: "URL 请求无效：需要安全的 HTTPS 或回环 HTTP 地址及协议要求的标识"}
			}
		case "", "form":
			if p.URL != "" {
				return nil, &rpcError{Code: -32602, Message: "表单不能带 URL"}
			}
		default:
			return nil, &rpcError{Code: -32602, Message: "不支持的 elicitation 模式"}
		}
		res, err := c.spec.Elicit(ctx, c.spec.Name, p)
		if err != nil {
			return nil, &rpcError{Code: -32603, Message: "elicitation 失败: " + err.Error()}
		}
		switch res.Action {
		case ElicitAccept, ElicitDecline, ElicitCancel:
		default:
			return nil, &rpcError{Code: -32603, Message: "elicitation 返回了未知动作 " + res.Action}
		}
		if res.Action != ElicitAccept || p.Mode == "url" {
			res.Content = nil
		}
		return res, nil
	case "sampling/createMessage":
		if c.spec.Sample == nil {
			return nil, &rpcError{Code: -32601, Message: "客户端没有启用 sampling"}
		}
		req, err := parseSampleRequest(params)
		if err != nil {
			return nil, &rpcError{Code: -32602, Message: "sampling/createMessage 参数无效: " + err.Error()}
		}
		res, err := c.spec.Sample(ctx, c.spec.Name, req)
		if err != nil {
			return nil, &rpcError{Code: codeUserRejected, Message: err.Error()}
		}
		stop := res.StopReason
		if stop == "" {
			stop = "endTurn"
		}
		model := res.Model
		if model == "" {
			model = "unknown"
		}
		var content any = map[string]any{"type": "text", "text": res.Text}
		if len(res.Calls) > 0 {
			var blocks []any
			if res.Text != "" {
				blocks = append(blocks, content)
			}
			allowed := map[string]bool{}
			for _, t := range req.Tools {
				allowed[t.Name] = true
			}
			ids := map[string]bool{}
			for _, call := range res.Calls {
				var obj map[string]json.RawMessage
				if req.ToolChoice == "none" || !allowed[call.Name] || call.ID == "" || ids[call.ID] || json.Unmarshal(call.Input, &obj) != nil || obj == nil {
					return nil, &rpcError{Code: -32603, Message: "模型返回了无效或未声明的工具调用"}
				}
				ids[call.ID] = true
				blocks = append(blocks, map[string]any{"type": "tool_use", "id": call.ID, "name": call.Name, "input": call.Input})
			}
			content, stop = blocks, "toolUse"
		} else if req.ToolChoice == "required" && stop != "maxTokens" {
			return nil, &rpcError{Code: -32603, Message: "模型未按要求返回工具调用"}
		}
		return map[string]any{
			"role":       "assistant",
			"content":    content,
			"model":      model,
			"stopReason": stop,
		}, nil
	}
	return nil, &rpcError{Code: -32601, Message: "不支持的方法: " + method}
}

// parseSampleRequest 解析 sampling/createMessage 的参数。content 可能是单个对象，也可能是数组。
func parseSampleRequest(params json.RawMessage) (SampleRequest, error) {
	var p struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
		SystemPrompt string     `json:"systemPrompt"`
		Tools        []ToolInfo `json:"tools"`
		ToolChoice   struct {
			Mode string `json:"mode"`
		} `json:"toolChoice"`
		MaxTokens        int `json:"maxTokens"`
		ModelPreferences struct {
			Hints []struct {
				Name string `json:"name"`
			} `json:"hints"`
		} `json:"modelPreferences"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return SampleRequest{}, err
	}
	if len(p.Messages) == 0 {
		return SampleRequest{}, fmt.Errorf("messages 为空")
	}
	req := SampleRequest{SystemPrompt: p.SystemPrompt, MaxTokens: p.MaxTokens, Tools: p.Tools, ToolChoice: p.ToolChoice.Mode}
	switch req.ToolChoice {
	case "", "none", "auto":
	case "required":
		if len(req.Tools) == 0 {
			return SampleRequest{}, fmt.Errorf("required 需要 tools")
		}
	default:
		return SampleRequest{}, fmt.Errorf("未知的 toolChoice.mode")
	}
	names := map[string]bool{}
	for _, t := range req.Tools {
		var schema struct{ Type string }
		if t.Name == "" || names[t.Name] || json.Unmarshal(t.InputSchema, &schema) != nil || schema.Type != "object" {
			return SampleRequest{}, fmt.Errorf("采样工具名重复或 inputSchema 无效")
		}
		names[t.Name] = true
	}
	pending := map[string]bool{}
	for _, h := range p.ModelPreferences.Hints {
		if h.Name != "" {
			req.ModelHints = append(req.ModelHints, h.Name)
		}
	}
	for _, m := range p.Messages {
		if m.Role != "user" && m.Role != "assistant" {
			return SampleRequest{}, fmt.Errorf("不认识的角色 %q", m.Role)
		}
		blocks := []SampleBlock{}
		raw := strings.TrimSpace(string(m.Content))
		switch {
		case raw == "" || raw == "null":
		case raw[0] == '[':
			if err := json.Unmarshal(m.Content, &blocks); err != nil {
				return SampleRequest{}, err
			}
		default:
			var one SampleBlock
			if err := json.Unmarshal(m.Content, &one); err != nil {
				return SampleRequest{}, err
			}
			blocks = append(blocks, one)
		}
		var text strings.Builder
		if len(blocks) == 0 {
			return SampleRequest{}, fmt.Errorf("采样内容为空")
		}
		results := len(pending) > 0
		for _, b := range blocks {
			if results != (b.Type == "tool_result") {
				return SampleRequest{}, fmt.Errorf("工具结果必须紧跟工具调用并单独成组")
			}
			switch b.Type {
			case "text":
				text.WriteString(b.Text)
			case "tool_use":
				if m.Role != "assistant" || b.Name == "" || b.ID == "" || pending[b.ID] || !strings.HasPrefix(strings.TrimSpace(string(b.Input)), "{") {
					return SampleRequest{}, fmt.Errorf("tool_use 的角色、名称、ID 或参数无效")
				}
				pending[b.ID] = true
				fmt.Fprintf(&text, "[调用 %s]", b.Name)
			case "tool_result":
				if m.Role != "user" || !pending[b.ToolUseID] {
					return SampleRequest{}, fmt.Errorf("tool_result 无匹配调用")
				}
				delete(pending, b.ToolUseID)
				fmt.Fprintf(&text, "[工具结果 %s]", b.ToolUseID)
			case "image", "audio":
				fmt.Fprintf(&text, "[%s：%s]", b.Type, b.MimeType)
			default:
				return SampleRequest{}, fmt.Errorf("不支持的采样内容类型 %q", b.Type)
			}
		}
		if results && len(pending) > 0 {
			return SampleRequest{}, fmt.Errorf("缺少工具结果")
		}
		req.Messages = append(req.Messages, SampleMessage{Role: m.Role, Text: text.String(), Blocks: blocks})
	}
	if len(pending) > 0 {
		return SampleRequest{}, fmt.Errorf("缺少工具结果")
	}
	return req, nil
}

// maxInputRounds 是一次调用最多经历几轮 input_required。服务端一直要输入时不能无限循环。
const maxInputRounds = 8

// inputRequired 是 MRTR 的中间结果。
type inputRequired struct {
	InputRequests map[string]struct {
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	} `json:"inputRequests"`
	RequestState *string `json:"requestState"`
}

// parseInputRequired 判断结果是不是 input_required；不是时 ok 为 false。
func parseInputRequired(raw json.RawMessage) (req inputRequired, ok bool, err error) {
	var probe struct {
		ResultType string `json:"resultType"`
	}
	if json.Unmarshal(raw, &probe) != nil || probe.ResultType != "input_required" {
		return inputRequired{}, false, nil
	}
	if err := json.Unmarshal(raw, &req); err != nil {
		return inputRequired{}, true, fmt.Errorf("解析 input_required 结果失败: %w", err)
	}
	if len(req.InputRequests) == 0 && req.RequestState == nil {
		return inputRequired{}, true, fmt.Errorf("input_required 结果既没有 inputRequests 也没有 requestState")
	}
	return req, true, nil
}

// rpc 发一个允许 MRTR 的请求（tools/call、resources/read、prompts/get）：
// 结果是 input_required 时向用户收集输入，带着 inputResponses 用新请求重发，直到拿到最终结果。
//
// 超时按每一次请求单独算：等用户回答的时间不计入服务端的响应时间。
func (c *Client) rpc(ctx context.Context, method, name string, params map[string]any) (json.RawMessage, error) {
	base := params
	for round := 0; ; round++ {
		attempt := make(map[string]any, len(base)+2)
		for k, v := range base {
			attempt[k] = v
		}
		raw, err := c.send(ctx, method, name, attempt)
		if err != nil {
			var re *rpcError
			if errors.As(err, &re) && re.Code == -32042 {
				var data struct {
					Elicitations []json.RawMessage `json:"elicitations"`
				}
				if json.Unmarshal(re.Data, &data) != nil || len(data.Elicitations) == 0 {
					return nil, fmt.Errorf("服务端要求网页操作，但没有提供有效请求")
				}
				for _, p := range data.Elicitations {
					var req ElicitRequest
					if json.Unmarshal(p, &req) != nil || req.Mode != "url" {
						return nil, fmt.Errorf("无效的网页操作请求")
					}
					answer, rerr := c.input(ctx, "elicitation/create", p)
					if rerr != nil {
						return nil, rerr
					}
					if answer.(ElicitResult).Action != ElicitAccept {
						return nil, fmt.Errorf("用户未同意网页操作，不要重试")
					}
				}
				return nil, fmt.Errorf("需用户在网页完成操作，等待用户确认后再重试")
			}
			return nil, err
		}
		req, isInput, err := parseInputRequired(raw)
		if err != nil {
			return nil, err
		}
		if !isInput {
			return raw, nil
		}
		if round >= maxInputRounds {
			return nil, fmt.Errorf("%s 连续 %d 轮要求补充输入，已放弃", method, maxInputRounds)
		}
		responses := make(map[string]any, len(req.InputRequests))
		keys := make([]string, 0, len(req.InputRequests))
		for k := range req.InputRequests {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			ir := req.InputRequests[k]
			res, rerr := c.input(ctx, ir.Method, ir.Params)
			if rerr != nil {
				return nil, fmt.Errorf("%s 需要补充输入（%s），无法完成: %w", method, ir.Method, rerr)
			}
			responses[k] = res
		}
		// 重发带的是原参数加答案；requestState 必须原样回传，且只在服务端给了的时候带。
		next := make(map[string]any, len(params)+2)
		for k, v := range params {
			next[k] = v
		}
		if len(responses) > 0 {
			next["inputResponses"] = responses
		}
		if req.RequestState != nil {
			next["requestState"] = *req.RequestState
		}
		base = next
	}
}

// send 发一次请求，带上协议要求的 _meta 和本次请求自己的超时。
func (c *Client) send(ctx context.Context, method, name string, params map[string]any) (json.RawMessage, error) {
	ctx, done := c.withTimeout(ctx)
	defer done()
	return c.request(ctx, method, name, c.wrap(params))
}

// serverRequest 是传输层收到服务端请求时调用的入口（旧版协议）。
// 等用户回答期间暂停所有进行中请求的计时：用户想一分钟不该让工具调用超时。
func (c *Client) serverRequest(method string, params json.RawMessage) (any, *rpcError) {
	c.beginInput()
	defer c.endInput()
	return c.input(c.life, method, params)
}

// opTimer 是一个可暂停的超时。
type opTimer struct {
	cancel    context.CancelCauseFunc
	remaining time.Duration
	startedAt time.Time
	timer     *time.Timer
}

func (t *opTimer) start() {
	t.startedAt = time.Now()
	t.timer = time.AfterFunc(t.remaining, func() { t.cancel(context.DeadlineExceeded) })
}

func (t *opTimer) pause() {
	if t.timer != nil && t.timer.Stop() {
		t.remaining -= time.Since(t.startedAt)
	}
	t.timer = nil
}

// timers 管理一个客户端上进行中请求的超时。
type timers struct {
	mu     sync.Mutex
	active map[*opTimer]struct{}
	inputs int // 正在等用户输入的数量，>0 时全部暂停
}

func (c *Client) withTimeout(parent context.Context) (context.Context, func()) {
	ctx, cancel := context.WithCancelCause(parent)
	t := &opTimer{cancel: cancel, remaining: c.spec.timeout()}
	c.timers.mu.Lock()
	if c.timers.active == nil {
		c.timers.active = map[*opTimer]struct{}{}
	}
	c.timers.active[t] = struct{}{}
	if c.timers.inputs == 0 {
		t.start()
	}
	c.timers.mu.Unlock()
	return ctx, func() {
		c.timers.mu.Lock()
		delete(c.timers.active, t)
		t.pause()
		c.timers.mu.Unlock()
		cancel(nil)
	}
}

func (c *Client) beginInput() {
	c.timers.mu.Lock()
	defer c.timers.mu.Unlock()
	c.timers.inputs++
	if c.timers.inputs == 1 {
		for t := range c.timers.active {
			t.pause()
		}
	}
}

func (c *Client) endInput() {
	c.timers.mu.Lock()
	defer c.timers.mu.Unlock()
	c.timers.inputs--
	if c.timers.inputs > 0 {
		return
	}
	for t := range c.timers.active {
		if t.remaining < time.Millisecond {
			t.remaining = time.Millisecond
		}
		t.start()
	}
}
