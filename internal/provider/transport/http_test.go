package transport

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shumengya/sprout/internal/agent"
)

func TestResponseHeaderTimeout(t *testing.T) {
	if got := DefaultHTTPClient().Transport.(*http.Transport).ResponseHeaderTimeout; got != 600*time.Second {
		t.Fatalf("等待响应头的上限 = %s", got)
	}
	for _, h2 := range []bool{false, true} {
		srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			io.Copy(io.Discard, r.Body)
			<-r.Context().Done()
		}))
		srv.EnableHTTP2 = h2
		srv.StartTLS()
		defer srv.Close()
		client := srv.Client()
		client.Transport.(*http.Transport).ResponseHeaderTimeout = 50 * time.Millisecond
		c := Client{BaseURL: srv.URL, HTTP: client}
		_, err := c.Post(t.Context(), RequestOptions{}, nil)
		var pe *agent.ProviderError
		if !errors.As(err, &pe) || !pe.Retryable || pe.Error() != "等待模型服务响应超时（0.05 秒）" {
			t.Errorf("HTTP/2=%v，错误 = %v", h2, err)
		}
	}
}

// 未注入 HTTP 客户端时，不同的 Client（不同 provider、热加载后的新 agent）也要复用同一个连接池，
// 否则每次请求都重做 TCP + TLS 握手。
func TestDefaultClientReusesConnections(t *testing.T) {
	var conns atomic.Int32
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "ok")
	}))
	srv.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			conns.Add(1)
		}
	}
	srv.Start()
	defer srv.Close()

	for i := range 3 {
		c := &Client{BaseURL: srv.URL}
		resp, err := c.Post(context.Background(), RequestOptions{Path: "/"}, map[string]int{"i": i})
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}
	if n := conns.Load(); n != 1 {
		t.Errorf("3 次请求建立了 %d 条连接，想要 1 条", n)
	}
}

func TestEncodeBodyMergesExtra(t *testing.T) {
	body := map[string]any{"model": "m", "thinking": map[string]string{"type": "enabled"}}

	// 没有额外字段时与直接编码逐字节一致。
	plain, err := encodeBody(body, nil)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := json.Marshal(body)
	if string(plain) != string(want) {
		t.Errorf("无额外字段 = %s，想要 %s", plain, want)
	}

	// 同名字段被覆盖，新字段追加，原有字段保留。
	got, err := encodeBody(body, map[string]json.RawMessage{
		"thinking": json.RawMessage(`{"type":"disabled"}`),
		"extra":    json.RawMessage(`1`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != `{"extra":1,"model":"m","thinking":{"type":"disabled"}}` {
		t.Errorf("合并结果 = %s", got)
	}

	if _, err := encodeBody(body, map[string]json.RawMessage{"x": json.RawMessage(`{`)}); err == nil || !strings.Contains(err.Error(), "x") {
		t.Errorf("非法 JSON 应报错并指出字段名，得到 %v", err)
	}
}
