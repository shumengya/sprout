package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/shumengya/sprout/internal/agent"
	"github.com/shumengya/sprout/internal/agent/config"
	"github.com/shumengya/sprout/internal/agent/memory"
	"github.com/shumengya/sprout/internal/agent/session"
)

func TestMemoryReloadBetweenTurns(t *testing.T) {
	srv := newEchoServer(t)
	data := t.TempDir()
	writeServerConfig(t, data, srv.URL)
	env := testEnv(nil, shellSet(true, true))
	env.cwd = t.TempDir()
	a, err := buildApp(data, env, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	if len(a.memories) != 2 || a.memories[0].Dir() != filepath.Join(data, "memory") || a.memories[1].Dir() != filepath.Join(env.cwd, ".sprout", "memory") {
		t.Fatal(a.memories)
	}
	runTurn := func(text string) string {
		t.Helper()
		if err := a.ag.Run(t.Context(), agent.Input{Text: text}, nil); err != nil {
			t.Fatal(err)
		}
		srv.mu.Lock()
		defer srv.mu.Unlock()
		return srv.bodies[len(srv.bodies)-1]
	}
	if req := runTurn("一"); !strings.Contains(req, "主动记录或更新") || !strings.Contains(req, "应主动更新记忆") {
		t.Fatal(req)
	}
	if _, err := os.Stat(a.memories[1].Dir()); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	project := a.memories[1]
	if err := project.Save(memory.Index, "", "项目决策：只用纯 Go"); err != nil {
		t.Fatal(err)
	}
	if req := runTurn("二"); !strings.Contains(req, "项目决策：只用纯 Go") || !strings.Contains(req, "回答1") {
		t.Fatal(req)
	}
	r := contextStore{a}.Usage()
	if r.Parts[4].Name != "长期记忆" || r.Parts[4].Tokens == 0 {
		t.Fatal(r.Parts)
	}
	if err := project.SetEnabled(false); err != nil {
		t.Fatal(err)
	}
	if req := runTurn("三"); strings.Contains(req, "项目决策：只用纯 Go") || !strings.Contains(req, "回答2") {
		t.Fatal(req)
	}
}

func TestOrganizeMemoryIncremental(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(b), "项目规范") || !strings.Contains(string(b), `"model":"small"`) {
			t.Errorf("意外请求 %s", b)
		}
		reply := `{"remove":[],"add":[{"source":"abc123","text":"保持纯 Go"}]}`
		if calls.Add(1) == 1 {
			reply = "非法响应"
		}
		data, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": reply}}}})
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: "+string(data)+"\n\ndata: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer srv.Close()
	data := t.TempDir()
	writeServerConfig(t, data, srv.URL)
	e := testEnv(nil, shellSet(true, true))
	e.cwd = t.TempDir()
	a, err := buildApp(data, e, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	a.cfg.Providers["deepseek"].Models["small"] = config.Model{MaxOutput: 1000}
	project := a.memories[1]
	if err := os.MkdirAll(project.Base, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project.Base, "memory.jsonc"), []byte(`{"model":"deepseek/small"}`), 0600); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(config.SessionsDir(data), session.Slug(e.cwd))
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "20261218-123456_abc123.jsonl")
	body := `{"type":"session","id":"abc123"}
{"type":"user","content":"项目规范"}
{"type":"turn","reason":"stop"}`
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := a.organizeMemory(t.Context(), project); err == nil {
		t.Fatal("无效回复应报错")
	}
	r, err := a.organizeMemory(t.Context(), project)
	if err != nil || r.Sessions != 1 || r.Model != "deepseek/small" {
		t.Fatal(r, err)
	}
	text, err := project.Read(memory.Index)
	if err != nil || !strings.Contains(text, "保持纯 Go") || !strings.Contains(text, "abc123") {
		t.Fatal(text, err)
	}
	if r, err := a.organizeMemory(t.Context(), project); err != nil || r.Sessions != 0 || calls.Load() != 2 {
		t.Fatal(r, err, calls.Load())
	}
	if _, err := os.Stat(a.memories[0].Dir()); !os.IsNotExist(err) {
		t.Fatal("不能往全局目录写项目记忆", err)
	}
}
