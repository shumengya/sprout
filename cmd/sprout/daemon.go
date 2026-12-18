package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/shumengya/sprout/internal/agent"
	"github.com/shumengya/sprout/internal/agent/event"
	"github.com/shumengya/sprout/internal/agent/platform"
	"github.com/shumengya/sprout/internal/cron"
	"github.com/shumengya/sprout/internal/rpc"
)

type serviceEndpoint struct {
	Port  int    `json:"port"`
	Token string `json:"token"`
}

var errNotRunning = errors.New("常驻服务未运行，请在 TUI 输入 /serve start，或在同一数据目录执行 sprout serve start")

// Web 重启会等待旧会话、MCP 和退出钩子收尾，客户端留出响应传输的时间。
const managementTimeout = 45 * time.Second

func manageServe(action, dir string, out, errout io.Writer, log *slog.Logger) int {
	var err error
	if action == "daemon" {
		err = serveDaemon(dir, out, log)
	} else {
		err = controlServe(action, dir, out)
	}
	if err != nil {
		fmt.Fprintln(errout, "错误:", err)
		return 1
	}
	return 0
}

func controlServe(action, dir string, out io.Writer) error {
	var res daemonStatus
	method := "serve/" + action
	if action == "start" {
		method = "serve/status"
	}
	err := callDaemon(dir, method, nil, &res)
	switch {
	case errors.Is(err, errNotRunning) && action == "start":
		return startDaemon(dir, out)
	case errors.Is(err, errNotRunning):
		fmt.Fprintln(out, "常驻服务未运行")
	case err != nil:
		return err
	case action == "stop":
		fmt.Fprintln(out, "常驻服务已停止")
	default:
		fmt.Fprintf(out, "常驻服务运行中（PID %d） · 数据目录 %s\n", res.PID, dir)
		for _, name := range slices.Sorted(maps.Keys(res.Services)) {
			fmt.Fprintf(out, "  %s：%s\n", name, res.Services[name])
		}
	}
	return nil
}

// 自启由当前用户的 TUI 管理，不依赖服务在线，也不暴露给 RPC 客户端。
func serveCommand(arg, dir string) (string, error) {
	var out strings.Builder
	switch arg {
	case "start", "stop":
		err := controlServe(arg, dir, &out)
		return strings.TrimSpace(out.String()), err
	case "", "status":
		if err := controlServe("status", dir, &out); err != nil {
			fmt.Fprintln(&out, "常驻服务状态查询失败：", err)
		}
		auto, err := platform.ServeAutostart(dir, "status")
		if err != nil {
			auto = "登录自启查询失败：" + err.Error()
		}
		return out.String() + auto + "\n/serve start · /serve stop · /autostart [on|off]", nil
	case "autostart on", "autostart off", "autostart toggle":
		return platform.ServeAutostart(dir, strings.TrimPrefix(arg, "autostart "))
	default:
		return "", errors.New("用法：/serve [status|start|stop|autostart on|autostart off]")
	}
}

// 启动握手走独立管道，只有拿到目录锁、读完配置并开始监听后才报告成功。
func startDaemon(dir string, out io.Writer) error {
	exe, err := platform.ResolveExecutable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, "serve", "daemon", "--data-dir", dir)
	platform.ConfigureDaemon(cmd)
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	defer r.Close()
	cmd.Stdout, cmd.Stderr = w, w
	err = cmd.Start()
	w.Close()
	if err != nil {
		return err
	}
	defer cmd.Process.Release()
	ready := make(chan string, 1)
	go func() { line, _ := bufio.NewReader(r).ReadString('\n'); ready <- strings.TrimSpace(line) }()
	select {
	case line := <-ready:
		if !strings.HasPrefix(line, "常驻服务已启动") {
			cmd.Wait()
			return fmt.Errorf("启动常驻服务失败：%s", line)
		}
		fmt.Fprintln(out, line)
		return nil
	case <-time.After(10 * time.Second):
		cmd.Process.Kill()
		cmd.Wait()
		return fmt.Errorf("启动常驻服务超时")
	}
}

func serveDaemon(dir string, out io.Writer, log *slog.Logger) error {
	lock, err := os.OpenFile(filepath.Join(dir, "serve.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := platform.LockService(lock); err != nil {
		return fmt.Errorf("无法独占数据目录，服务可能已在运行：%w", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer ln.Close()
	host := &serviceHost{ctx: ctx, cancel: stop, dir: dir, log: log, services: make(map[string]*hostedService)}
	defer host.shutdown()
	if err := host.startCron(); err != nil {
		return err
	}
	ep := serviceEndpoint{Port: ln.Addr().(*net.TCPAddr).Port, Token: rand.Text()}
	path := filepath.Join(dir, "serve.json")
	b, err := json.Marshal(ep)
	if err != nil {
		return err
	}
	if err = os.WriteFile(path, b, 0600); err != nil {
		return err
	}
	defer os.Remove(path)
	go func() { <-ctx.Done(); ln.Close() }()
	var clients sync.WaitGroup
	fmt.Fprintf(out, "常驻服务已启动（PID %d） · 数据目录 %s\n", os.Getpid(), dir)
	for {
		conn, err := ln.Accept()
		if err != nil {
			stop()
			clients.Wait()
			if errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		clients.Go(func() {
			defer conn.Close()
			conn.SetDeadline(time.Now().Add(10 * time.Second))
			r := bufio.NewReader(conn)
			token, err := r.ReadSlice('\n')
			if err != nil || string(token) != ep.Token+"\n" {
				return
			}
			conn.SetDeadline(time.Now().Add(managementTimeout))
			srv := rpc.NewServer(nil, conn, log)
			srv.Cron = host.cron
			srv.Manage = host.manage
			// 管理客户端写完请求就半关闭，沿用 stdio 的逐行 JSON-RPC 和 EOF 收尾。
			_ = srv.Serve(ctx, r, 0)
		})
	}
}

func cronClient(dir, cwd string) cron.Call {
	return func(method string, req cron.Request) (cron.Result, error) {
		req.Cwd = cwd
		var result cron.Result
		err := callDaemon(dir, method, req, &result)
		return result, err
	}
}

func callDaemon(dir, method string, params, result any) error {
	data, err := os.ReadFile(filepath.Join(dir, "serve.json"))
	if errors.Is(err, os.ErrNotExist) {
		return errNotRunning
	}
	if err != nil {
		return err
	}
	var ep serviceEndpoint
	if err := json.Unmarshal(data, &ep); err != nil {
		return err
	}
	conn, err := net.DialTimeout("tcp4", fmt.Sprintf("127.0.0.1:%d", ep.Port), 2*time.Second)
	if err != nil {
		return errNotRunning
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(managementTimeout + 2*time.Second))
	if _, err = fmt.Fprintln(conn, ep.Token); err != nil {
		return err
	}
	if err = json.NewEncoder(conn).Encode(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params}); err != nil {
		return err
	}
	if err = conn.(*net.TCPConn).CloseWrite(); err != nil {
		return err
	}
	reply := struct {
		Result any        `json:"result"`
		Error  *rpc.Error `json:"error"`
	}{Result: result}
	if err = json.NewDecoder(conn).Decode(&reply); err != nil {
		return fmt.Errorf("常驻服务未响应：%w", err)
	}
	if reply.Error != nil {
		return errors.New(reply.Error.Message)
	}
	return nil
}

// 每次触发独立装配，不复用交互会话的历史或正在运行的 agent。
func runCronJob(ctx context.Context, dir string, j cron.Job, log *slog.Logger) (string, error) {
	if info, err := os.Stat(j.Cwd); err != nil || !info.IsDir() {
		return "", fmt.Errorf("任务工作目录不可用：%s", j.Cwd)
	}
	a, err := buildApp(dir, env{getenv: os.Getenv, cwd: j.Cwd, home: homeDir(), version: version, now: time.Now, detect: platform.DetectShells}, log)
	if err != nil {
		return "", err
	}
	defer a.close()
	if a.mcpReady != nil {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-a.mcpReady:
		}
		a.applyMCP()
	}
	if a.ag == nil {
		return "", errors.New(a.disabled)
	}
	var reason string
	err = a.ag.Run(ctx, agent.Input{Text: j.Prompt}, event.SinkFunc(func(e event.Event) {
		if end, ok := e.(event.TurnFinished); ok {
			reason = end.Reason
		}
	}))
	if err == nil && reason != event.ReasonStop {
		err = fmt.Errorf("任务中断：%s", reason)
	}
	if err == nil {
		err = a.rec.Err()
	}
	return a.rec.Path(), err
}
