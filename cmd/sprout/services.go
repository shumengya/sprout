package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"sync/atomic"

	"github.com/shumengya/sprout/internal/cron"
	"github.com/shumengya/sprout/internal/rpc"
)

type daemonStatus struct {
	PID      int               `json:"pid"`
	Services map[string]string `json:"services"`
}

// 管理操作串行，业务请求不占管理锁。所有模块共享进程和鉴权，分别取消、等候退出。
type serviceHost struct {
	ctx      context.Context
	cancel   context.CancelFunc
	dir      string
	log      *slog.Logger
	mu       sync.Mutex
	services map[string]*hostedService
	cron     cron.Call
	web      webRequest
	webDir   atomic.Pointer[string] // RPC 切换项目时不能等持有管理锁的 stop。
}

type hostedService struct {
	detail string
	cancel context.CancelFunc
	done   chan struct{}
}

// open 完成监听或配置装配后再登记；退出信号在资源全部释放后发出，重启时可立即复用端口。
func (h *serviceHost) start(name string, open func(context.Context) (string, func() error, error)) error {
	if s := h.services[name]; s != nil {
		return fmt.Errorf("后台服务 %s 已在运行（%s），请先停止或重启该服务", name, s.detail)
	}
	ctx, cancel := context.WithCancel(h.ctx)
	detail, run, err := open(ctx)
	if err != nil {
		cancel()
		return err
	}
	s := &hostedService{detail: detail, cancel: cancel, done: make(chan struct{})}
	h.services[name] = s
	go func() {
		defer close(s.done)
		defer cancel()
		if err := run(); err != nil {
			h.log.Error("后台服务退出", "service", name, "error", err)
		}
	}()
	return nil
}

func (h *serviceHost) stop(name string) {
	if s := h.services[name]; s != nil {
		s.cancel()
		<-s.done
		delete(h.services, name)
	}
}

func (h *serviceHost) shutdown() {
	h.cancel()
	h.mu.Lock()
	defer h.mu.Unlock()
	for name := range h.services {
		h.stop(name)
	}
}

func (h *serviceHost) startCron() error {
	return h.start("cron", func(ctx context.Context) (string, func() error, error) {
		s, err := cron.Open(ctx, h.dir, func(ctx context.Context, j cron.Job) (string, error) {
			return runCronJob(ctx, h.dir, j, h.log)
		}, h.log)
		if err != nil {
			return "", nil, err
		}
		h.cron = s.Call
		return "定时任务调度中", func() error { s.Serve(); return nil }, nil
	})
}

func (h *serviceHost) manage(method string, params json.RawMessage) (any, *rpc.Error) {
	if method == "serve/stop" {
		h.shutdown()
		return struct{}{}, nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.ctx.Err() != nil {
		return nil, &rpc.Error{Code: rpc.CodeUnavailable, Message: "常驻服务正在停止"}
	}
	for name, s := range h.services {
		select {
		case <-s.done:
			delete(h.services, name)
		default:
		}
	}
	switch method {
	case "serve/status":
		status := daemonStatus{PID: os.Getpid(), Services: make(map[string]string)}
		for name, s := range h.services {
			status.Services[name] = s.detail
			if name == "web" {
				status.Services[name] += " · " + *h.webDir.Load()
			}
		}
		return status, nil
	case "web/start", "web/restart", "web/stop":
		info, err := h.manageWeb(method, params)
		if err != nil {
			return nil, &rpc.Error{Code: rpc.CodeUnavailable, Message: err.Error()}
		}
		return info, nil
	default:
		return nil, &rpc.Error{Code: rpc.CodeMethodNotFound, Message: "未知管理方法 " + method}
	}
}
