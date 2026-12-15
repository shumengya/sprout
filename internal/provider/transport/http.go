package transport

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/shumengya/sprout/internal/agent"
)

// defaultClient 由所有 provider 共享。每次请求新建 Transport 会让连接池和 TLS 会话缓存都失效，
// 一轮几十次请求各自重做 TCP + TLS 握手，链路稍有丢包就容易撞上握手超时。
var defaultClient = func() *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.ResponseHeaderTimeout = 10 * time.Minute
	return &http.Client{Transport: tr}
}()

// DefaultHTTPClient 返回共享的默认客户端。不设整体超时（流式响应可能持续很久，取消靠 ctx），
// 只限制等待响应头的时间，避免服务端无响应时永远挂着。
func DefaultHTTPClient() *http.Client {
	return defaultClient
}

// Client 是发送一次 JSON POST 请求并归一化错误的小封装。
// 鉴权头由各协议自己在 RequestOptions 里提供（Bearer / x-api-key / x-goog-api-key 各不相同）。
type Client struct {
	BaseURL string // 已去掉结尾的 /
	HTTP    *http.Client
	Logger  *slog.Logger
}

func (c *Client) logger() *slog.Logger {
	if c.Logger != nil {
		return c.Logger
	}
	return slog.New(slog.DiscardHandler)
}

func (c *Client) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return DefaultHTTPClient()
}

// RequestOptions 是一次请求的可变部分。Path 里的 query 由调用方自己拼好。
type RequestOptions struct {
	Path    string
	Headers http.Header
	// ParseError 把非 2xx 的响应体转成 ProviderError。为 nil 时用 ParseAPIError（OpenAI 风格）。
	ParseError func(status int, body []byte) *agent.ProviderError
	// Extra 是合并进请求体顶层的额外字段（来自 models.jsonc 的思考档位声明），同名字段覆盖原值。
	Extra map[string]json.RawMessage
}

// Post 发送 JSON 请求。成功返回未读取的响应（调用方负责关闭 Body）；
// 非 2xx 返回 *agent.ProviderError；ctx 被取消返回 ctx.Err()。
func (c *Client) Post(ctx context.Context, opts RequestOptions, body any) (*http.Response, error) {
	payload, err := encodeBody(body, opts.Extra)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+opts.Path, bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("构造请求失败: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("User-Agent", "sprout")
	for k, v := range opts.Headers {
		req.Header[k] = v
	}

	log := c.logger()
	start := time.Now()
	client := c.httpClient()
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		log.Warn("provider request failed", "path", opts.Path, "error", err.Error())
		pe := &agent.ProviderError{Retryable: true, Err: err}
		// Go 的 HTTP/1 和 HTTP/2 没有导出响应头超时类型，不能把拨号或 TLS 超时也算进来。
		if tr, ok := client.Transport.(*http.Transport); ok && strings.HasSuffix(err.Error(), "timeout awaiting response headers") {
			pe.HeaderTimeout = tr.ResponseHeaderTimeout
		}
		return nil, pe
	}
	if resp.StatusCode/100 != 2 {
		defer resp.Body.Close()
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		parse := opts.ParseError
		if parse == nil {
			parse = ParseAPIError
		}
		pe := parse(resp.StatusCode, raw)
		pe.RetryAfter = ParseRetryAfter(resp.Header.Get("Retry-After"), time.Now())
		log.Warn("provider http error", "path", opts.Path, "status", resp.StatusCode, "code", pe.Code, "message", pe.Message)
		return nil, pe
	}
	log.Debug("provider response", "path", opts.Path, "status", resp.StatusCode, "ttfb", time.Since(start))
	return resp, nil
}

// ReadErr 把读取流时的错误转成 Stream 应返回的错误：取消返回 ctx.Err()，其余视为连接中断。
func ReadErr(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return Interrupted(err, "读取响应流时连接中断")
}

// ClipText 按字符截断，保证不切坏 UTF-8。
func ClipText(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// TrimSpaceBytes 便于把响应体转成可显示文本。保留在此避免各包重复写。
func TrimSpaceBytes(b []byte) string { return strings.TrimSpace(string(b)) }

// encodeBody 编码请求体，并把 extra 合并到顶层。请求体必须是 JSON 对象；
// 合并只发生在有 extra 时，没有时与直接 json.Marshal 逐字节一致。
func encodeBody(body any, extra map[string]json.RawMessage) ([]byte, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("编码请求失败: %w", err)
	}
	if len(extra) == 0 {
		return payload, nil
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(payload, &obj); err != nil {
		return nil, fmt.Errorf("请求体不是 JSON 对象，无法合并额外字段: %w", err)
	}
	for k, v := range extra {
		if !json.Valid(v) {
			return nil, fmt.Errorf("额外字段 %s 不是合法的 JSON", k)
		}
		obj[k] = v
	}
	// map 编码按键排序，请求体稳定，便于测试和服务端缓存。
	out, err := json.Marshal(obj)
	if err != nil {
		return nil, fmt.Errorf("编码请求失败: %w", err)
	}
	return out, nil
}
