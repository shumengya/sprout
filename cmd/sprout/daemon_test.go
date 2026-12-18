package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/shumengya/sprout/internal/cron"
	"github.com/shumengya/sprout/internal/rpc"
)

func TestServeActions(t *testing.T) {
	for _, argv := range [][]string{{"serve", "start", "--data-dir", "demo"}, {"serve", "--data-dir", "demo", "status"}, {"--data-dir", "demo", "serve", "stop"}} {
		a, err := parseArgs(argv)
		if err != nil || a.dataDir != "demo" || a.serveAction == "" {
			t.Fatalf("%v: %+v %v", argv, a, err)
		}
	}
	for _, argv := range [][]string{{"serve", "start", "other"}, {"serve", "stop", "-c"}, {"serve", "status", "--effort", "high"}} {
		if _, err := parseArgs(argv); err == nil {
			t.Errorf("不应接受 %v", argv)
		}
	}
}

func TestServeCommandOffline(t *testing.T) {
	dir := t.TempDir()
	for _, arg := range []string{"", "status", "stop"} {
		got, err := serveCommand(arg, dir)
		if err != nil || !strings.Contains(got, "常驻服务未运行") || (arg != "stop" && !strings.Contains(got, "登录自启")) {
			t.Fatalf("/serve %s: %s %v", arg, got, err)
		}
	}
	for _, arg := range []string{"daemon", "autostart", "autostart o", "start extra"} {
		if _, err := serveCommand(arg, dir); err == nil {
			t.Fatalf("不应接受 /serve %s", arg)
		}
	}
}

func TestServeDaemonCron(t *testing.T) {
	dir, cwd := t.TempDir(), t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	server := newEchoServer(t)
	writeServerConfig(t, dir, server.URL)
	client := cronClient(dir, cwd)
	if _, err := client("cron/list", cron.Request{}); err != errNotRunning {
		t.Fatal(err)
	}
	ready, w := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- serveDaemon(dir, w, slog.Default()); w.Close() }()
	if _, err := bufio.NewReader(ready).ReadString('\n'); err != nil {
		t.Fatal(<-done)
	}
	ready.Close()
	defer func() {
		if got, err := serveCommand("stop", dir); err != nil || got != "常驻服务已停止" {
			t.Error(got, err)
		}
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(4 * time.Second):
			t.Fatal("停止常驻服务超时")
		}
	}()
	if err := serveDaemon(dir, io.Discard, slog.Default()); err == nil {
		t.Fatal("同目录重复启动")
	}
	var status daemonStatus
	if err := callDaemon(dir, "serve/status", nil, &status); err != nil || status.PID != os.Getpid() || status.Services["cron"] == "" || status.Services["web"] != "" {
		t.Fatal(status, err)
	}
	if got, err := serveCommand("", dir); err != nil || !strings.Contains(got, "常驻服务运行中") {
		t.Fatal(got, err)
	}
	if _, err := client("turn/start", cron.Request{}); err == nil {
		t.Fatal("管理端口不应接受对话指令")
	}
	// 从原有 stdio 入口创建任务，管理连接不能继承调用方随意指定的工作目录。
	ap, err := buildApp(dir, env{cwd: cwd, home: dir, now: time.Now, getenv: os.Getenv, detect: shellSet(false, false)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ap.close()
	var out bytes.Buffer
	req := `{"jsonrpc":"2.0","id":1,"method":"cron/create","params":{"schedule":"daily 08:00","prompt":"新闻","cwd":"wrong"}}` + "\n"
	if code := runServe(ap, "", strings.NewReader(req), &out, io.Discard); code != 0 {
		t.Fatal(code)
	}
	var response struct {
		Result cron.Result
		Error  *rpc.Error
	}
	if err = json.Unmarshal(out.Bytes(), &response); err != nil || response.Error != nil || len(response.Result.Jobs) != 1 || response.Result.Jobs[0].Cwd != cwd {
		t.Fatalf("stdio: %s %v", out.String(), err)
	}
	job := cron.Request{ID: response.Result.ID}
	var previous string
	for n := 1; n <= 2; n++ {
		if _, err := client("cron/run", job); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(10 * time.Second)
		for {
			result, err := client("cron/logs", job)
			if err != nil {
				t.Fatal(err)
			}
			if len(result.Logs) == n {
				last := result.Logs[n-1]
				if last.Error != "" || last.Session == "" || last.Session == previous {
					t.Fatalf("执行记录：%+v", last)
				}
				data, err := os.ReadFile(last.Session)
				if err != nil || !bytes.Contains(data, []byte("新闻")) || !bytes.Contains(data, []byte("回答")) {
					t.Fatalf("会话未保存：%s %v", data, err)
				}
				previous = last.Session
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("任务未完成")
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	if ap.rec.Path() != "" {
		t.Fatal("定时任务不应写入前台会话")
	}
}
