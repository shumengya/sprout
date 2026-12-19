package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/shumengya/sprout/internal/cron"
	"github.com/shumengya/sprout/internal/rpc"
)

func TestDaemonWebLifecycle(t *testing.T) {
	dir, cwd := t.TempDir(), t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	writeServerConfig(t, dir, "http://127.0.0.1:1")
	if code, out, _ := run("web", "status", "--data-dir", dir); code != 0 || !strings.Contains(out, "未运行") {
		t.Fatalf("未启动时的状态: %d %s", code, out)
	}
	ready, w := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- serveDaemon(dir, w, slog.Default()); w.Close() }()
	if _, err := bufio.NewReader(ready).ReadString('\n'); err != nil {
		t.Fatal(<-done)
	}
	ready.Close()
	stopped := false
	defer func() {
		if !stopped {
			if err := controlServe("stop", dir, io.Discard); err != nil {
				t.Error(err)
			}
		}
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(5 * time.Second):
			t.Error("常驻服务未正常退出")
		}
	}()
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	no := false
	req := webRequest{Cwd: cwd, Addr: busy.Addr().String(), Open: &no}
	var info webLaunch
	if err := callDaemon(dir, "web/start", req, &info); err == nil || !strings.Contains(err.Error(), "端口可能已被占用") {
		t.Fatalf("端口冲突未报告: %v", err)
	}
	if _, err := cronClient(dir, cwd)("cron/list", cron.Request{}); err != nil {
		t.Fatalf("Web 启动失败不应影响 Cron: %v", err)
	}
	req.Addr = freeAddr(t)
	if err := callDaemon(dir, "web/start", req, &info); err != nil || info.Open || !info.Loopback || info.Addr != req.Addr {
		t.Fatalf("启动 Web 失败: %v", err)
	}
	if err := callDaemon(dir, "web/start", req, nil); err == nil {
		t.Fatal("不能重复启动或顶掉现有 Web 会话")
	}
	for _, cmd := range []string{"serve", "web"} {
		code, out, _ := run(cmd, "status", "--data-dir", dir)
		if code != 0 || !strings.Contains(out, req.Addr) || !strings.Contains(out, cwd) || strings.Contains(out, "token=") {
			t.Fatalf("%s 状态缺少地址或目录，或泄露了令牌", cmd)
		}
	}
	client := &http.Client{Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Get(info.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || len(resp.Cookies()) == 0 {
		t.Fatal("后台 Web 登录失败")
	}
	cookie := resp.Cookies()[0]
	data, err := os.ReadFile(filepath.Join(dir, "serve.json"))
	if err != nil || bytes.Contains(data, []byte(cookie.Value)) {
		t.Fatal("服务发现文件不得包含 Web 令牌")
	}
	base := "http://" + req.Addr
	project := t.TempDir()
	for _, method := range []string{"initialize", "serve/stop", "web/stop", "session/new"} {
		body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": map[string]string{"cwd": project}})
		r, _ := http.NewRequest("POST", base+"/api/rpc", bytes.NewReader(body))
		r.AddCookie(cookie)
		r.Header.Set("Origin", base)
		r.Header.Set("X-Sprout", "1")
		r.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		var reply struct {
			Result rpc.Info
			Error  *rpc.Error
		}
		err = json.NewDecoder(resp.Body).Decode(&reply)
		resp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if method == "initialize" {
			if reply.Result.Cwd != cwd {
				t.Fatalf("工作目录: %s", reply.Result.Cwd)
			}
		} else if method == "session/new" {
			if reply.Error != nil {
				t.Fatal(reply.Error)
			}
		} else if reply.Error == nil || reply.Error.Code != rpc.CodeMethodNotFound {
			t.Fatalf("网页不应有管理权限: %s", method)
		}
	}
	if code, out, _ := run("serve", "status", "--data-dir", dir); code != 0 || !strings.Contains(out, project) {
		t.Fatalf("常驻服务没切换工作目录：%s", out)
	}
	var fresh webLaunch
	if err := callDaemon(dir, "web/restart", nil, &fresh); err != nil || fresh.URL == info.URL || fresh.Addr != info.Addr || fresh.Open {
		t.Fatalf("重启应沿用启动选项并轮换令牌: %v", err)
	}
	if code, out, _ := run("web", "status", "--data-dir", dir); code != 0 || !strings.Contains(out, project) {
		t.Fatalf("重启没沿用新工作目录：%s", out)
	}
	resp, err = client.Get(info.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode == http.StatusSeeOther {
		t.Fatal("旧令牌仍能登录")
	}
	if code, _, errout := run("web", "stop", "--data-dir", dir); code != 0 {
		t.Fatal(errout)
	}
	if _, err := cronClient(dir, cwd)("cron/list", cron.Request{}); err != nil {
		t.Fatal(err)
	}
	if err := callDaemon(dir, "web/start", req, &info); err != nil {
		t.Fatal(err)
	}
	if err := controlServe("stop", dir, io.Discard); err != nil {
		t.Fatal(err)
	}
	stopped = true
	ln, err := net.Listen("tcp", req.Addr)
	if err != nil {
		t.Fatalf("停止常驻服务后没有释放 Web 端口: %v", err)
	}
	ln.Close()
}
