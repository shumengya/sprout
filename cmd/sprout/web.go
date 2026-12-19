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
	"github.com/shumengya/sprout/internal/agent/event"
	"github.com/shumengya/sprout/internal/agent/platform"
	"github.com/shumengya/sprout/internal/cli"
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
	info, run, err := prepareWeb(ap, a)
	if err != nil {
		fmt.Fprintln(stderr, "错误:", err)
		return cli.ExitError
	}
	info.announce(openURL, stdout, stderr)
	fmt.Fprintln(stdout, "按 Ctrl+C 退出。")
	if err := run(ctx); err != nil {
		fmt.Fprintln(stderr, "错误:", err)
		return cli.ExitError
	}
	if ctx.Err() != nil {
		return cli.ExitCancelled
	}
	return cli.ExitOK
}

// 登录链接只返回给启动命令，不写入服务发现文件、日志或状态摘要。
type webLaunch struct {
	Addr     string   `json:"addr"`
	URL      string   `json:"url"`
	LAN      []string `json:"lan,omitempty"`
	Loopback bool     `json:"loopback"`
	Open     bool     `json:"open"`
}

func (info webLaunch) announce(openURL func(string) error, stdout, stderr io.Writer) {
	fmt.Fprintf(stdout, "Sprout WebUI 已启动，监听 %s\n登录链接（含本次启动的令牌，请勿分享）：\n  %s\n", info.Addr, info.URL)
	for _, link := range info.LAN {
		fmt.Fprintln(stdout, "  局域网：", link)
	}
	if !info.Loopback {
		fmt.Fprintf(stderr, "警告: 正在监听 %s，不只是本机。拿到上面令牌的人可以在这台机器上执行任意命令，而且连接没有加密。\n仅限可信网络；只在本机使用请指定 --addr 127.0.0.1:3939。\n", info.Addr)
	}
	if info.Open {
		if err := openURL(info.URL); err != nil {
			fmt.Fprintln(stderr, "提示: 没能自动打开浏览器，请手动打开上面的地址:", err)
		}
	}
}

// 前后台共用装配和关闭流程。监听成功才返回，调用方负责运行到退出后再关闭 app。
func prepareWeb(ap *app, a args) (webLaunch, func(context.Context) error, error) {
	cfgPath := config.WebUIPath(ap.dataDir)
	if _, err := config.EnsureWebUITemplate(cfgPath); err != nil {
		return webLaunch{}, nil, err
	}
	cfg, err := config.LoadWebUI(cfgPath)
	if err != nil {
		return webLaunch{}, nil, err
	}
	addr := cfg.ListenAddr()
	if a.webAddr != "" {
		if err := config.CheckListenAddr(a.webAddr); err != nil {
			return webLaunch{}, nil, fmt.Errorf("--addr %w", err)
		}
		addr = a.webAddr
	}
	open := cfg.Open()
	if a.webOpen != nil {
		open = *a.webOpen
	}

	var history []event.Event
	if a.resume != "" {
		st, notice, err := ap.resume(a.resume)
		if err != nil {
			return webLaunch{}, nil, fmt.Errorf("恢复会话失败: %w", err)
		}
		history = st.Events
		ap.notices = append(ap.notices, notice)
	}

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return webLaunch{}, nil, fmt.Errorf("无法监听 %s：%w\n端口可能已被占用（是不是已经开着一个 sprout web？），可以用 --addr 或 %s 里的 addr 换一个端口。", addr, err, cfgPath)
	}

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	srv, closeCurrent := newConversationServer(ap, outW, history)
	srv.PickFolder = platform.PickFolder
	rpcDone := make(chan struct{})
	ws, err := webui.New(ln, inW, outR, webui.Options{
		AllowOrigins: cfg.AllowOrigins, SessionsDir: config.SessionsDir(ap.dataDir), Log: ap.log,
	})
	if err != nil {
		ln.Close()
		return webLaunch{}, nil, err
	}
	ap.log.Info("webui started", "addr", ln.Addr().String(), "open", open)
	info := webLaunch{Addr: ln.Addr().String(), URL: ws.AuthURL(), LAN: ws.LANAuthURLs(), Loopback: ws.Loopback(), Open: open}
	return info, func(ctx context.Context) error {
		defer closeCurrent()
		go func() {
			defer close(rpcDone)
			_ = srv.Serve(context.Background(), inR, 5*time.Second)
			outW.Close()
		}()
		err := ws.Serve(ctx)
		// 关闭输入流，取消进行中的一轮并等待会话记录写完。
		inW.Close()
		<-rpcDone
		return err
	}, nil
}
