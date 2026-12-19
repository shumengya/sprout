package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/shumengya/sprout/internal/agent/config"
	"github.com/shumengya/sprout/internal/cli"
)

func TestParseWebArgs(t *testing.T) {
	a, err := parseArgs([]string{"web", "--addr", "127.0.0.1:4000", "--open=false", "-c"})
	if err != nil {
		t.Fatal(err)
	}
	if !a.web || a.webAddr != "127.0.0.1:4000" || a.webOpen == nil || *a.webOpen || a.resume != "latest" {
		t.Errorf("解析结果不对: %+v", a)
	}
	// 没写 --open 时留给 webui.jsonc 决定。
	a, err = parseArgs([]string{"web"})
	if err != nil || a.webOpen != nil {
		t.Errorf("没写 --open 时 webOpen 应为 nil: %+v, %v", a, err)
	}
	if _, err := parseArgs([]string{"web", "多余"}); err == nil {
		t.Error("多余参数应报错")
	}
}

func TestParseBackgroundWeb(t *testing.T) {
	a, err := parseArgs([]string{"--data-dir", "D:/x", "web", "start", "--addr", "127.0.0.1:4000", "--open=false", "-c", "--effort", "high"})
	if err != nil || a.webAction != "start" || a.dataDir != "D:/x" || a.webAddr != "127.0.0.1:4000" || a.webOpen == nil || *a.webOpen || a.resume != "latest" || a.effort != "high" {
		t.Fatalf("web start: %+v %v", a, err)
	}
	for _, action := range []string{"stop", "status", "restart"} {
		a, err := parseArgs([]string{"web", "--data-dir", "D:/x", action})
		if err != nil || a.webAction != action || a.dataDir != "D:/x" {
			t.Fatalf("web %s: %+v %v", action, a, err)
		}
	}
	for _, argv := range [][]string{{"web", "stop", "-c"}, {"web", "status", "--open=false"}, {"web", "start", "stop"}, {"web", "daemon"}} {
		if _, err := parseArgs(argv); err == nil {
			t.Errorf("不应接受 %v", argv)
		}
	}
}

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	return addr
}

// TestWebEndToEnd 走真实装配：浏览器那一侧用 HTTP 客户端模拟，完成一轮对话，再按 Ctrl+C 的方式退出。
func TestWebEndToEnd(t *testing.T) {
	srv := newEchoServer(t)
	dir := t.TempDir()
	writeServerConfig(t, dir, srv.URL)
	ap, err := buildApp(dir, testEnv(nil, shellSet(false, false)), nil)
	if err != nil || ap.ag == nil {
		t.Fatalf("buildApp: %v disabled=%q", err, ap.disabled)
	}
	defer ap.close()

	addr := freeAddr(t)
	opened := make(chan string, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var stdout, stderr bytes.Buffer
	code := make(chan int, 1)
	go func() {
		code <- serveWeb(ctx, ap, args{web: true, webAddr: addr}, func(u string) error { opened <- u; return nil }, &stdout, &stderr)
	}()

	var authURL string
	select {
	case authURL = <-opened:
	case <-time.After(10 * time.Second):
		t.Fatalf("没有打开浏览器（默认应打开）: %s %s", stdout.String(), stderr.String())
	}
	if _, err := os.Stat(config.WebUIPath(dir)); err != nil {
		t.Errorf("首次运行应生成 webui.jsonc: %v", err)
	}

	noRedirect := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := noRedirect.Get(authURL)
	if err != nil || resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("/auth: %v %v", resp, err)
	}
	cookie := resp.Cookies()[0]
	base := "http://" + addr

	req, _ := http.NewRequest("GET", base+"/api/events", nil)
	req.AddCookie(cookie)
	sse, err := http.DefaultClient.Do(req)
	if err != nil || sse.StatusCode != 200 {
		t.Fatalf("SSE: %v %v", sse, err)
	}
	defer sse.Body.Close()
	events := make(chan string, 100)
	go func() {
		sc := bufio.NewScanner(sse.Body)
		sc.Buffer(nil, 16<<20)
		for sc.Scan() {
			if line := sc.Text(); strings.HasPrefix(line, "data: ") {
				events <- line[6:]
			}
		}
	}()

	post := func(body string) map[string]any {
		req, _ := http.NewRequest("POST", base+"/api/rpc", strings.NewReader(body))
		req.AddCookie(cookie)
		req.Header.Set("Origin", base)
		req.Header.Set("X-Sprout", "1")
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var m map[string]any
		json.NewDecoder(resp.Body).Decode(&m)
		return m
	}
	if r := post(`{"jsonrpc":"2.0","id":1,"method":"turn/start","params":{"text":"我叫小明"}}`); r["result"] == nil {
		t.Fatalf("turn/start: %v", r)
	}
	var answer strings.Builder
	deadline := time.After(10 * time.Second)
	for done := false; !done; {
		select {
		case data := <-events:
			var m map[string]any
			json.Unmarshal([]byte(data), &m)
			p, _ := m["params"].(map[string]any)
			switch p["kind"] {
			case "message.delta":
				answer.WriteString(p["text"].(string))
			case "turn.finished":
				done = true
			}
		case <-deadline:
			t.Fatal("等待这一轮结束超时")
		}
	}
	if !strings.Contains(answer.String(), "回答") {
		t.Errorf("回答 = %q", answer.String())
	}

	// 项目切换失败不影响当前会话，成功后的首份快照就要带上新目录。
	create := func(cwd string) map[string]any {
		path, _ := json.Marshal(cwd)
		return post(`{"jsonrpc":"2.0","id":2,"method":"session/new","params":{"cwd":` + string(path) + `}}`)
	}
	project := t.TempDir()
	for _, invalid := range []string{"relative", filepath.Join(project, "missing"), config.ModelsPath(dir)} {
		if r := create(invalid); r["error"] == nil {
			t.Fatalf("不应接受 %q: %v", invalid, r)
		}
	}
	if r := post(`{"jsonrpc":"2.0","id":3,"method":"session/current"}`); !strings.Contains(fmt.Sprint(r), "我叫小明") {
		t.Fatal("切换失败后历史丢失")
	}
	if err := os.WriteFile(filepath.Join(project, "AGENTS.md"), []byte("仅新项目可见的指令"), 0600); err != nil {
		t.Fatal(err)
	}
	if r := create(project); r["error"] != nil {
		t.Fatal(r)
	}
	for {
		select {
		case data := <-events:
			var snap struct {
				Info struct {
					Cwd string `json:"cwd"`
				} `json:"info"`
				History []any `json:"history"`
			}
			if json.Unmarshal([]byte(data), &snap) != nil || snap.History == nil {
				continue
			}
			if snap.Info.Cwd != project || len(snap.History) != 0 {
				t.Fatalf("工作区快照错误: %s", data)
			}
		case <-deadline:
			t.Fatal("没有收到工作区快照")
		}
		break
	}
	if r := post(`{"jsonrpc":"2.0","id":4,"method":"turn/start","params":{"text":"项目检查"}}`); r["error"] != nil {
		t.Fatal(r)
	}
	for {
		select {
		case data := <-events:
			if !strings.Contains(data, "turn.finished") {
				continue
			}
		case <-deadline:
			t.Fatal("新项目对话超时")
		}
		break
	}
	srv.mu.Lock()
	last := srv.bodies[len(srv.bodies)-1]
	srv.mu.Unlock()
	if !strings.Contains(last, "仅新项目可见的指令") || strings.Contains(last, "我叫小明") {
		t.Fatal("没有隔离项目指令和对话历史")
	}
	if r := post(`{"jsonrpc":"2.0","id":5,"method":"session/list"}`); r["result"] == nil {
		t.Fatal(r)
	} else {
		items := r["result"].(map[string]any)["sessions"].([]any)
		if len(items) != 1 || items[0].(map[string]any)["cwd"] != project {
			t.Fatal(items)
		}
	}
	cancel()
	select {
	case c := <-code:
		if c != cli.ExitCancelled {
			t.Errorf("退出码 = %d，stderr: %s", c, stderr.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("取消后 sprout web 没有退出")
	}
	if !strings.Contains(stdout.String(), "/auth?token=") {
		t.Errorf("终端里应打印带令牌的地址: %s", stdout.String())
	}
}

// 端口被占用时报错退出，提示怎么换端口，不自动换。
func TestWebReportsBusyPort(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	dir := t.TempDir()
	writeServerConfig(t, dir, "http://127.0.0.1:1")
	ap, err := buildApp(dir, testEnv(nil, shellSet(false, false)), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ap.close()
	var stdout, stderr bytes.Buffer
	c := serveWeb(context.Background(), ap, args{web: true, webAddr: ln.Addr().String()}, func(string) error { return nil }, &stdout, &stderr)
	if c != cli.ExitError || !strings.Contains(stderr.String(), "端口可能已被占用") {
		t.Errorf("退出码 %d，stderr: %s", c, stderr.String())
	}
}
