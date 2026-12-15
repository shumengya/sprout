// Package cron 定义常驻服务、TUI 和 JSON-RPC 共用的定时任务。
package cron

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // Windows 和 Termux 不一定有系统时区数据库。

	robcron "github.com/robfig/cron/v3"
)

type Request struct {
	ID       int    `json:"id,omitempty"`
	Schedule string `json:"schedule,omitempty"`
	Prompt   string `json:"prompt,omitempty"`
	Timezone string `json:"timezone,omitempty"`
	Cwd      string `json:"cwd,omitempty"`
}

type Job struct {
	Request
	Enabled bool `json:"enable"`
}

type Status struct {
	Job
	Next    *time.Time `json:"next,omitempty"`
	Running bool       `json:"running"`
}

type Run struct {
	Started  time.Time `json:"started"`
	Finished time.Time `json:"finished"`
	Session  string    `json:"session,omitempty"`
	Error    string    `json:"error,omitempty"`
}

type Result struct {
	ID   int      `json:"id,omitempty"`
	Jobs []Status `json:"jobs"`
	Logs []Run    `json:"logs,omitempty"`
	PID  int      `json:"pid,omitempty"`
}

type Call func(method string, req Request) (Result, error)

// ParseCommand 只拆调度部分，任务正文里的空格、引号与换行原样保留。
func ParseCommand(arg string) (string, Request, error) {
	var req Request
	word, rest, _ := strings.Cut(strings.TrimSpace(arg), " ")
	rest = strings.TrimSpace(rest)
	switch word {
	case "", "list":
		if rest != "" {
			return "", req, fmt.Errorf("用法：/cron list")
		}
		return "cron/list", req, nil
	case "pause", "resume", "delete", "run", "logs":
		id, err := strconv.Atoi(rest)
		if err != nil || id < 1 {
			return "", req, fmt.Errorf("用法：/cron %s 任务编号", word)
		}
		return "cron/" + word, Request{ID: id}, nil
	}
	arg = strings.TrimSpace(arg)
	if strings.HasPrefix(arg, `"`) {
		spec, prompt, ok := strings.Cut(arg[1:], `"`)
		if !ok {
			return "", req, fmt.Errorf("Cron 表达式缺少右引号")
		}
		req.Schedule, req.Prompt = spec, strings.TrimSpace(prompt)
	} else {
		n := 2
		switch word {
		case "daily":
		case "weekly", "monthly", "once":
			n = 3
		default:
			return "", req, fmt.Errorf("用法：/cron daily 08:00 任务；也支持 weekly、monthly、once 或双引号括起的五段 Cron 表达式")
		}
		var words []string
		for range n {
			var part string
			part, arg, _ = strings.Cut(arg, " ")
			words = append(words, part)
			arg = strings.TrimSpace(arg)
		}
		req.Schedule, req.Prompt = strings.Join(words, " "), arg
	}
	if req.Prompt == "" {
		return "", req, fmt.Errorf("请在执行时间后填写任务，例如 /cron daily 08:00 搜索 AI 新闻")
	}
	return "cron/create", req, nil
}

// Next 返回严格晚于 after 的下一次执行时间。一次性任务已过期时返回零值。
func (r Request) Next(after time.Time) (time.Time, error) {
	loc := time.Local
	if r.Timezone != "" {
		var err error
		loc, err = time.LoadLocation(r.Timezone)
		if err != nil {
			return time.Time{}, fmt.Errorf("时区无效：%w", err)
		}
	}
	f := strings.Fields(r.Schedule)
	invalid := fmt.Errorf("无效的执行时间 %q，请使用 daily HH:MM、weekly mon HH:MM、monthly 1 HH:MM、once YYYY-MM-DD HH:MM 或五段 Cron 表达式", r.Schedule)
	if len(f) < 2 {
		return time.Time{}, invalid
	}
	spec := r.Schedule
	switch f[0] {
	case "once":
		at, err := time.ParseInLocation("2006-01-02 15:04", strings.Join(f[1:], " "), loc)
		if err != nil || at.Format("2006-01-02 15:04") != strings.Join(f[1:], " ") {
			return time.Time{}, invalid
		}
		if !at.After(after) {
			return time.Time{}, nil
		}
		return at, nil
	case "daily", "weekly", "monthly":
		day, week := "*", "*"
		switch f[0] {
		case "daily":
			if len(f) != 2 {
				return time.Time{}, invalid
			}
		case "weekly":
			if len(f) != 3 || !strings.Contains(" mon tue wed thu fri sat sun ", " "+strings.ToLower(f[1])+" ") {
				return time.Time{}, invalid
			}
			week = f[1]
		case "monthly":
			n, err := strconv.Atoi(f[1])
			if len(f) != 3 || err != nil || n < 1 || n > 31 {
				return time.Time{}, invalid
			}
			day = strconv.Itoa(n)
		}
		clock, err := time.Parse("15:04", f[len(f)-1])
		if err != nil {
			return time.Time{}, invalid
		}
		spec = fmt.Sprintf("%d %d %s * %s", clock.Minute(), clock.Hour(), day, week)
	default:
		if len(f) != 5 || strings.ContainsAny(spec, "=@") {
			return time.Time{}, invalid
		}
	}
	sched, err := robcron.ParseStandard(spec)
	if err != nil {
		return time.Time{}, fmt.Errorf("Cron 表达式无效：%w", err)
	}
	next := sched.Next(after.In(loc))
	if next.IsZero() {
		return time.Time{}, fmt.Errorf("%s 没有可执行的日期", spec)
	}
	return next, nil
}
