package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestHTTPSessionRecovery(t *testing.T) {
	for _, tc := range []struct {
		mode                  string
		clients, inits, calls int32
		wantErr               bool
	}{
		{"并发404", 4, 2, 8, false}, {"RPC失效", 1, 2, 2, false},
		{"再次失效", 1, 2, 2, true}, {"无会话404", 1, 1, 1, true},
		{"其他RPC错误", 1, 1, 1, true}, {"工具网页404", 1, 1, 1, false},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			var inits, calls, ready atomic.Int32
			all := make(chan struct{})
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodDelete {
					return
				}
				var req rpcResponse
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Error(err)
					return
				}
				sid := r.Header.Get("Mcp-Session-Id")
				w.Header().Set("Content-Type", "application/json")
				switch req.Method {
				case "initialize":
					if sid != "" {
						t.Error("重新握手不应携带旧会话")
					}
					id := inits.Add(1)
					if tc.mode != "无会话404" {
						w.Header().Set("Mcp-Session-Id", fmt.Sprint(id))
					}
					writeResult(t, w, req.ID, map[string]any{"protocolVersion": ProtocolLegacy})
				case "notifications/initialized":
					ready.Add(1)
					w.WriteHeader(http.StatusAccepted)
				case "tools/list":
					writeResult(t, w, req.ID, map[string]any{"tools": []ToolInfo{}})
				case "tools/call":
					n := calls.Add(1)
					if sid == "2" && tc.mode != "再次失效" {
						if ready.Load() != 2 || r.Header.Get("MCP-Protocol-Version") != ProtocolLegacy {
							t.Error("新会话未完成初始化")
						}
						writeResult(t, w, req.ID, CallResult{Content: []Content{{Type: "text", Text: "ok"}}})
						return
					}
					switch tc.mode {
					case "RPC失效":
						writeError(t, w, req.ID, -32001, "Session not found; send a new initialize request")
					case "其他RPC错误":
						writeError(t, w, req.ID, -32001, "backend failed")
					case "工具网页404":
						writeResult(t, w, req.ID, CallResult{IsError: true, Content: []Content{{Type: "text", Text: "HTTP 404"}}})
					default:
						if n == tc.clients {
							close(all)
						}
						select {
						case <-all:
						case <-ctx.Done():
							return
						}
						w.WriteHeader(http.StatusNotFound)
					}
				}
			}))
			defer srv.Close()
			c, err := Dial(ctx, Spec{URL: srv.URL, KnownVersion: ProtocolLegacy}, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			var wg sync.WaitGroup
			for range tc.clients {
				wg.Go(func() {
					res, err := c.Call(ctx, "echo", nil)
					if (err != nil) != tc.wantErr || res.IsError != (tc.mode == "工具网页404") || (err == nil && len(res.Content) != 1) {
						t.Errorf("结果 %+v, %v", res, err)
					}
				})
			}
			wg.Wait()
			if inits.Load() != tc.inits || calls.Load() != tc.calls {
				t.Errorf("握手 %d 次，调用 %d 次", inits.Load(), calls.Load())
			}
		})
	}
}
