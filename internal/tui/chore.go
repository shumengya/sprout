package tui

import (
	"context"
	"fmt"
	"sync/atomic"
)

// chore 是 /title、/tidy 这类在后台让模型处理一批会话的任务。期间按忙碌处理（不能发送、切换、恢复），
// Esc / Ctrl+C 取消。done / total 由后台 goroutine 更新、渲染时读取，所以用原子量。
type chore struct {
	name        string // 活动行里的说法，如“起标题”
	done, total atomic.Int32
}

// label 是活动行与状态栏里的说法；不止一个时带上进度。
func (c *chore) label() string {
	if total := c.total.Load(); total > 1 {
		return fmt.Sprintf("%s %d/%d", c.name, min(c.done.Load()+1, total), total)
	}
	return c.name
}

// startChore 在 Update 里进入忙碌状态，返回给后台用的 ctx 和结束时要关闭的通道（Shutdown 会等它）。
func (m *Model) startChore(name string) (*chore, context.Context, chan struct{}) {
	c := &chore{name: name}
	m.chore = c
	m.started = m.now()
	m.status = ""
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	finished := make(chan struct{})
	m.finished = finished
	return c, ctx, finished
}

// endChore 退出忙碌状态并释放 context。
func (m *Model) endChore() {
	m.chore, m.status = nil, ""
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
}
