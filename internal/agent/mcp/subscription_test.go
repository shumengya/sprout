package mcp

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestResourceSubscriptions(t *testing.T) {
	for _, modern := range []bool{false, true} {
		t.Run(fmt.Sprint(modern), func(t *testing.T) {
			changed := make(chan struct{})
			stopped := make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == "DELETE" {
					return
				}
				if r.Method == "GET" {
					if modern || r.Header.Get("Mcp-Session-Id") != "sid" || r.Header.Get("X-Test") != "yes" {
						t.Error("GET 会话或请求头错误")
					}
					w.Header().Set("Content-Type", "text/event-stream")
					select {
					case <-changed:
					case <-r.Context().Done():
						return
					}
					fmt.Fprint(w, "data: {\"method\":\"notifications/resources/list_changed\",\"params\":{}}\n\ndata: {\"method\":\"notifications/resources/updated\",\"params\":{\"uri\":\"file:///a\"}}\n\n")
					w.(http.Flusher).Flush()
					<-r.Context().Done()
					return
				}
				var q rpcResponse
				if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
					t.Error(err)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				switch q.Method {
				case "server/discover", "initialize":
					if modern != (q.Method == "server/discover") {
						t.Error(q.Method)
					}
					if !modern {
						w.Header().Set("Mcp-Session-Id", "sid")
					}
					writeResult(t, w, q.ID, map[string]any{"protocolVersion": ProtocolLegacy, "supportedVersions": []string{ProtocolStateless}, "capabilities": map[string]any{"resources": map[string]bool{"subscribe": true, "listChanged": !modern}}})
				case "notifications/initialized":
					w.WriteHeader(202)
				case "tools/list":
					writeResult(t, w, q.ID, map[string]any{"tools": []any{}})
				case "resources/subscribe":
					close(changed)
					writeResult(t, w, q.ID, map[string]any{})
				case "resources/unsubscribe":
					close(stopped)
					writeResult(t, w, q.ID, map[string]any{})
				case "subscriptions/listen":
					if !strings.Contains(string(q.Params), `"resourceSubscriptions":["file:///a"]`) {
						t.Error(string(q.Params))
					}
					w.Header().Set("Content-Type", "text/event-stream")
					fmt.Fprintf(w, "data: {\"method\":\"notifications/subscriptions/acknowledged\",\"params\":{\"_meta\":{\"io.modelcontextprotocol/subscriptionId\":%s},\"notifications\":{\"resourceSubscriptions\":[\"file:///a\"]}}}\n\n", q.ID)
					fmt.Fprintf(w, "data: {\"method\":\"notifications/resources/updated\",\"params\":{\"_meta\":{\"io.modelcontextprotocol/subscriptionId\":%s},\"uri\":\"file:///a\"}}\n\n", q.ID)
					w.(http.Flusher).Flush()
					<-r.Context().Done()
					close(stopped)
				default:
					t.Error(q.Method)
				}
			}))
			defer srv.Close()
			v := ProtocolLegacy
			if modern {
				v = ProtocolStateless
			}
			c, err := Dial(t.Context(), Spec{Name: "fs", URL: srv.URL, KnownVersion: v, Headers: map[string]string{"X-Test": "yes"}, Timeout: 2 * time.Second}, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			tools := ResourceTools(c)
			if len(tools) != 3 {
				t.Fatal(len(tools))
			}
			run := func(action string) string {
				t.Helper()
				out, err := tools[2].Run(t.Context(), json.RawMessage(`{"action":"`+action+`","uri":"file:///a"}`))
				if err != nil {
					t.Fatal(err)
				}
				return out.Stdout
			}
			run("subscribe")
			run("subscribe")
			var got string
			for end := time.Now().Add(2 * time.Second); time.Now().Before(end); {
				got += run("changes")
				if strings.Contains(got, "资源已更新：file:///a") {
					break
				}
				time.Sleep(time.Millisecond * 10)
			}
			if !strings.Contains(got, "资源已更新：file:///a") || (!modern && !strings.Contains(got, "列表已变更")) {
				t.Fatalf("未收到通知: %.200s", got)
			}
			run("unsubscribe")
			select {
			case <-stopped:
			case <-time.After(time.Second):
				t.Error("未退订")
			}
			if result := run("changes"); !strings.Contains(result, "已订阅 0 项") {
				t.Fatal(result)
			}
		})
	}
}
