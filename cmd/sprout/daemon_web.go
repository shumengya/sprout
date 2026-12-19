package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/shumengya/sprout/internal/agent/config"
	"github.com/shumengya/sprout/internal/agent/platform"
)

type webRequest struct {
	Cwd    string `json:"cwd"`
	Addr   string `json:"addr,omitempty"`
	Open   *bool  `json:"open,omitempty"`
	Resume string `json:"resume,omitempty"`
	Effort string `json:"effort,omitempty"`
}

func controlWeb(a args, dir string, out, errout io.Writer, openURL func(string) error) error {
	if a.webAction == "status" {
		var status daemonStatus
		err := callDaemon(dir, "serve/status", nil, &status)
		if err != nil && !errors.Is(err, errNotRunning) {
			return err
		}
		if detail, ok := status.Services["web"]; ok {
			fmt.Fprintf(out, "后台 WebUI 运行中（PID %d） · %s\n", status.PID, detail)
		} else {
			fmt.Fprintln(out, "后台 WebUI 未运行")
		}
		return nil
	}
	var req webRequest
	if a.webAction == "start" {
		cwd, err := os.Getwd()
		if err != nil {
			return err
		}
		if a.webAddr != "" {
			if err := config.CheckListenAddr(a.webAddr); err != nil {
				return fmt.Errorf("--addr %w", err)
			}
		}
		req = webRequest{Cwd: cwd, Addr: a.webAddr, Open: a.webOpen, Resume: a.resume, Effort: a.effort}
	}
	var info webLaunch
	err := callDaemon(dir, "web/"+a.webAction, req, &info)
	if errors.Is(err, errNotRunning) && a.webAction == "start" {
		if err := startDaemon(dir, out); err != nil {
			return err
		}
		err = callDaemon(dir, "web/start", req, &info)
	}
	if errors.Is(err, errNotRunning) && a.webAction == "stop" {
		fmt.Fprintln(out, "后台 WebUI 未运行")
		return nil
	}
	if err != nil {
		return err
	}
	if a.webAction == "stop" {
		fmt.Fprintln(out, "后台 WebUI 已停止，常驻服务仍在运行")
		return nil
	}
	info.announce(openURL, out, errout)
	fmt.Fprintln(out, "由 sprout serve 在后台托管，使用 sprout web stop 停止。")
	return nil
}

func (h *serviceHost) manageWeb(method string, params json.RawMessage) (webLaunch, error) {
	var req webRequest
	switch method {
	case "web/stop":
		h.stop("web")
		return webLaunch{}, nil
	case "web/restart":
		if h.services["web"] == nil {
			return webLaunch{}, errors.New("后台 WebUI 未运行，请先执行 sprout web start")
		}
		req = h.web
		if cwd := *h.webDir.Load(); cwd != req.Cwd {
			req.Cwd, req.Resume = cwd, ""
		}
	case "web/start":
		if err := json.Unmarshal(params, &req); err != nil {
			return webLaunch{}, err
		}
	}
	if st, err := os.Stat(req.Cwd); err != nil || !filepath.IsAbs(req.Cwd) || !st.IsDir() {
		return webLaunch{}, fmt.Errorf("WebUI 工作目录不可用：%s", req.Cwd)
	}
	if method == "web/restart" {
		h.stop("web")
	}
	var info webLaunch
	err := h.start("web", func(ctx context.Context) (string, func() error, error) {
		// 不能切换进程工作目录：同一进程还在为其他项目调度任务。
		ap, err := buildApp(h.dir, env{getenv: os.Getenv, cwd: req.Cwd, home: homeDir(), version: version,
			now: time.Now, detect: platform.DetectShells, effort: req.Effort, interactive: true, remote: true,
			workspaceChanged: func(cwd string) { h.webDir.Store(&cwd) }}, h.log)
		if err != nil {
			return "", nil, err
		}
		launch, run, err := prepareWeb(ap, args{webAddr: req.Addr, webOpen: req.Open, resume: req.Resume})
		if err != nil {
			ap.close()
			return "", nil, err
		}
		h.web, info = req, launch
		h.webDir.Store(&req.Cwd)
		return launch.Addr, func() error {
			defer ap.close()
			return run(ctx)
		}, nil
	})
	return info, err
}
