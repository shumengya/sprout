package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"time"

	"github.com/shumengya/sprout/internal/agent/config"
	"github.com/shumengya/sprout/internal/cli"
	"github.com/shumengya/sprout/internal/rpc"
	"github.com/shumengya/sprout/internal/webui"
)

// runWeb 实现 sprout web：在 io.Pipe 上跑一个和 sprout serve 相同的 rpc.Server，webui 负责浏览器那一侧。
func runWeb(ap *app, a args, openURL func(string) error, stdout, stderr io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return serveWeb(ctx, ap, a, openURL, stdout, stderr)
}

// serveWeb 是 runWeb 去掉信号处理的部分，ctx 取消即退出（测试直接调它）。
func serveWeb(ctx context.Context, ap *app, a args, openURL func(string) error, stdout, stderr io.Writer) int {
	cfgPath := config.WebUIPath(ap.dataDir)
	if _, err := config.EnsureWebUITemplate(cfgPath); err != nil {
		fmt.Fprintln(stderr, "错误:", err)
		return cli.ExitError
	}
	cfg, err := config.LoadWebUI(cfgPath)
	if err != nil {
		fmt.Fprintln(stderr, "错误:", err)
		return cli.ExitError
	}
	addr := cfg.ListenAddr()
	if a.webAddr != "" {
		if err := config.CheckListenAddr(a.webAddr); err != nil {
			fmt.Fprintln(stderr, "错误: --addr", err)
			return cli.ExitError
		}
		addr = a.webAddr
	}
	open := cfg.Open()
	if a.webOpen != nil {
		open = *a.webOpen
	}

	if a.resume != "" {
		_, notice, err := ap.resume(a.resume)
		if err != nil {
			fmt.Fprintln(stderr, "错误: 恢复会话失败:", err)
			return cli.ExitError
		}
		ap.notices = append(ap.notices, notice)
	}

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		fmt.Fprintf(stderr, "错误: 无法监听 %s：%v\n端口可能已被占用（是不是已经开着一个 sprout web？），可以用 --addr 或 %s 里的 addr 换一个端口。\n", addr, err, cfgPath)
		return cli.ExitError
	}

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	srv := rpc.NewServer(&rpcBackend{a: ap}, outW, ap.log)
	srv.Subagents = ap.tasks
	srv.Cron = cronClient(ap.dataDir, ap.cwd)
	if ap.input != nil {
		ap.input.setForward(rpcForward(srv))
	}
	rpcDone := make(chan struct{})
	go func() {
		defer close(rpcDone)
		// 输入流关闭（下面的 inW.Close）时 Serve 取消进行中的一轮，最多等 5 秒让会话记录写完。
		_ = srv.Serve(context.Background(), inR, 5*time.Second)
		outW.Close()
	}()
	defer func() {
		inW.Close()
		<-rpcDone
	}()

	ws, err := webui.New(ln, inW, outR, webui.Options{
		AllowOrigins: cfg.AllowOrigins, SessionsDir: config.SessionsDir(ap.dataDir), Log: ap.log,
	})
	if err != nil {
		ln.Close()
		fmt.Fprintln(stderr, "错误:", err)
		return cli.ExitError
	}
	url := ws.AuthURL()
	fmt.Fprintf(stdout, "Sprout WebUI 已启动，监听 %s\n登录链接（含本次启动的令牌，请勿分享）：\n  %s\n", ln.Addr(), url)
	for _, link := range ws.LANAuthURLs() {
		fmt.Fprintln(stdout, "  局域网：", link)
	}
	fmt.Fprintln(stdout, "按 Ctrl+C 退出。")
	if !ws.Loopback() {
		fmt.Fprintf(stderr, "警告: 正在监听 %s，不只是本机。拿到上面令牌的人可以在这台机器上执行任意命令，而且连接没有加密。\n"+
			"仅限可信网络；只在本机使用请指定 --addr 127.0.0.1:3939。\n", ln.Addr())
	}
	if open {
		if err := openURL(url); err != nil {
			fmt.Fprintln(stderr, "提示: 没能自动打开浏览器，请手动打开上面的地址:", err)
		}
	}
	ap.log.Info("webui started", "addr", ln.Addr().String(), "open", open)

	if err := ws.Serve(ctx); err != nil {
		fmt.Fprintln(stderr, "错误:", err)
		return cli.ExitError
	}
	if ctx.Err() != nil {
		return cli.ExitCancelled
	}
	return cli.ExitOK
}
