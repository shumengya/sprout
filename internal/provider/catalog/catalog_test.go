package catalog

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/shumengya/sprout/internal/agent/config"
)

func TestDiscoverModels(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(config.ModelsDevCachePath(dir), []byte(`{"p":{"models":{"a":{"limit":{"context":8000,"output":1000},"tool_call":true,"modalities":{"input":["text","image"]}}}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	dev := config.LoadModelsDev(dir)
	for _, proto := range config.Protocols {
		t.Run(proto, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/models" || r.Method != "GET" {
					t.Errorf("请求不正确 %s %s", r.Method, r.URL.Path)
				}
				switch proto {
				case config.ProtocolGoogle:
					if r.Header.Get("x-goog-api-key") != "test" {
						t.Error("Google 头错误")
					}
					if r.URL.Query().Get("pageToken") == "p+2" {
						fmt.Fprint(w, `{"models":[{"name":"models/b"}]}`)
						return
					}
					fmt.Fprint(w, `{"models":[{"name":"models/a","inputTokenLimit":9000,"outputTokenLimit":2000},{"name":"models/skip","supportedGenerationMethods":["embedContent"]}],"nextPageToken":"p+2"}`)
				case config.ProtocolAnthropic:
					if r.Header.Get("x-api-key") != "test" || r.Header.Get("anthropic-version") == "" {
						t.Error("Anthropic 头错误")
					}
					if r.URL.Query().Get("after_id") == "a" {
						fmt.Fprint(w, `{"data":[{"id":"b"}]}`)
						return
					}
					fmt.Fprint(w, `{"data":[{"id":"a","max_input_tokens":9000,"max_tokens":2000}],"has_more":true,"last_id":"a"}`)
				default:
					if r.Header.Get("Authorization") != "Bearer test" {
						t.Error("授权头错误")
					}
					fmt.Fprint(w, `{"data":[{"id":"a","context_length":9000,"top_provider":{"max_completion_tokens":2000}},{"id":"b"}]}`)
				}
			}))
			defer srv.Close()
			got, err := Discover(t.Context(), srv.URL+"/v1/", proto, "test", dev)
			if err != nil {
				t.Fatal(err)
			}
			m := got["a"]
			if len(got) != 2 || m.ContextWindow != 9000 || m.MaxOutput != 2000 || m.Vision == nil || !*m.Vision || m.Tools == nil || !*m.Tools || got["b"] != (config.ModelParams{}) {
				t.Fatalf("解析错误：%+v", got)
			}
		})
	}
}

func TestDiscoverNoRedirectOrErrorBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect/models" {
			http.Redirect(w, r, "/secret", 302)
			return
		}
		if r.URL.Path != "/models" {
			t.Errorf("不应转发密钥")
		}
		http.Error(w, "secret", 401)
	}))
	defer srv.Close()
	for _, path := range []string{"/redirect", ""} {
		_, err := Discover(context.Background(), srv.URL+path, config.ProtocolGoogle, "secret", config.ModelsDev{})
		if err == nil || strings.Contains(err.Error(), "secret") {
			t.Fatalf("意外结果: %v", err)
		}
	}
}
