package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/shumengya/sprout/internal/agent"
	"github.com/shumengya/sprout/internal/agent/config"
	"github.com/shumengya/sprout/internal/agent/event"
	"github.com/shumengya/sprout/internal/agent/session"
)

// titleServer 是 openai-chat 替身：起标题的请求（系统提示词里有“起标题”）回 title，其余回一句普通回答。
// models 记下起标题请求里的 model 字段。
type titleServer struct {
	*httptest.Server
	mu     sync.Mutex
	models []string
}

func newTitleServer(t *testing.T, title string) *titleServer {
	t.Helper()
	ts := &titleServer{}
	ts.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var req struct {
			Model    string `json:"model"`
			Messages []struct {
				Content any `json:"content"`
			} `json:"messages"`
		}
		_ = json.Unmarshal(b, &req)
		reply := "好的，已经处理了登录超时的问题"
		if strings.Contains(string(b), "起标题") {
			ts.mu.Lock()
			ts.models = append(ts.models, req.Model)
			ts.mu.Unlock()
			reply = title
		}
		chunk, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": reply}}}})
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: "+string(chunk)+"\n\ndata: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	t.Cleanup(ts.Close)
	return ts
}

// 当前会话聊过一轮后 /title：模型给出的标题写成会话名，/resume 列表里能看到。
func TestTitlerNamesCurrentSession(t *testing.T) {
	srv := newTitleServer(t, "「修复登录超时」")
	dir := t.TempDir()
	writeServerConfig(t, dir, srv.URL)
	a, err := buildApp(dir, testEnv(nil, shellSet(true, true)), nil)
	if err != nil || a.ag == nil {
		t.Fatalf("装配失败: %v / %s", err, a.disabled)
	}
	defer a.close()
	tl := titler{a}

	if _, err := tl.Targets(false); !errors.Is(err, agent.ErrNothingToTitle) {
		t.Fatalf("还没聊过时应返回 ErrNothingToTitle，得到 %v", err)
	}
	if err := a.ag.Run(t.Context(), agent.Input{Text: "登录老是超时"}, event.SinkFunc(func(event.Event) {})); err != nil {
		t.Fatal(err)
	}
	targets, err := tl.Targets(false)
	if err != nil || len(targets) != 1 || !targets[0].Current {
		t.Fatalf("目标 = %+v / %v", targets, err)
	}
	name, err := tl.Title(context.Background(), targets[0].Path)
	if err != nil || name != "修复登录超时" {
		t.Fatalf("标题 = %q / %v", name, err)
	}
	list, err := session.List(config.SessionsDir(dir), a.cwd)
	if err != nil || len(list) != 1 || list[0].Name != "修复登录超时" {
		t.Fatalf("会话列表 = %+v / %v", list, err)
	}
	if len(srv.models) != 1 || srv.models[0] != "deepseek-flash" {
		t.Errorf("没配 titleModel 时应用当前模型，得到 %v", srv.models)
	}

	// 起过名字的会话不在 /title all 的目标里。
	if all, err := tl.Targets(true); err != nil || len(all) != 0 {
		t.Errorf("all 目标 = %+v / %v", all, err)
	}
}

// 配了 titleModel 就用它，哪怕和当前对话的模型不同。
func TestTitlerUsesTitleModel(t *testing.T) {
	srv := newTitleServer(t, "整理会话")
	dir := t.TempDir()
	writeServerConfig(t, dir, srv.URL)
	cfg, _ := os.ReadFile(config.ModelsPath(dir))
	// 在 deepseek 下加一个小模型给起标题用
	patched := strings.Replace(string(cfg), `"deepseek-flash": {`, `"deepseek-tiny": {}, "deepseek-flash": {`, 1)
	patched = strings.Replace(patched, `// "titleModel": "deepseek/deepseek-flash",`, `"titleModel": "deepseek/deepseek-tiny",`, 1)
	if !strings.Contains(patched, `"titleModel": "deepseek/deepseek-tiny"`) || !strings.Contains(patched, `"deepseek-tiny": {}`) {
		t.Fatal("模板里没有可替换的 titleModel 示例或 deepseek-flash 模型")
	}
	if err := os.WriteFile(config.ModelsPath(dir), []byte(patched), 0o600); err != nil {
		t.Fatal(err)
	}
	a, err := buildApp(dir, testEnv(nil, shellSet(true, true)), nil)
	if err != nil || a.ag == nil {
		t.Fatalf("装配失败: %v / %s", err, a.disabled)
	}
	defer a.close()
	if err := a.ag.Run(t.Context(), agent.Input{Text: "你好"}, event.SinkFunc(func(event.Event) {})); err != nil {
		t.Fatal(err)
	}
	targets, err := titler{a}.Targets(true)
	if err != nil || len(targets) != 1 {
		t.Fatalf("all 目标 = %+v / %v", targets, err)
	}
	if _, err := (titler{a}).Title(context.Background(), targets[0].Path); err != nil {
		t.Fatal(err)
	}
	if len(srv.models) != 1 || srv.models[0] != "deepseek-tiny" {
		t.Errorf("应使用 titleModel，得到 %v", srv.models)
	}
}
