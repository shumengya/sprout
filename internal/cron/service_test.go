package cron

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCalendar(t *testing.T) {
	after := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct{ input, want string }{
		{"daily 08:00 新闻", "2026-12-16 08:00"},
		{"weekly mon 09:00 周报", "2026-12-21 09:00"},
		{"monthly 1 10:20 月报", "2027-01-01 10:20"},
		{"once 2026-12-20 14:30 一次", "2026-12-20 14:30"},
		{`"0 8 * * 1-5" 工作日`, "2026-12-16 08:00"},
		{`"*/5 * * * *" 查询`, "2026-12-15 08:05"},
	} {
		method, q, err := ParseCommand(tc.input)
		if err != nil || method != "cron/create" {
			t.Fatalf("%q: %v", tc.input, err)
		}
		q.Timezone = "Asia/Shanghai"
		next, err := q.Next(after)
		if err != nil || next.Format("2006-01-02 15:04") != tc.want {
			t.Errorf("%s: %v %v", tc.input, next, err)
		}
	}
	for _, spec := range []string{"daily 25:00", "weekly xxx 08:00", "monthly 0 08:00", "once 2026-02-31 10:00", "0 8 * *", "0 0 31 2 *", "*/0 * * * *"} {
		if _, err := (Request{Schedule: spec}).Next(after); err == nil {
			t.Errorf("不应接受 %q", spec)
		}
	}
	for _, arg := range []string{"daily 08:00", `"0 * * * *`, "delete 0", "logs abc", "unknown"} {
		if _, _, err := ParseCommand(arg); err == nil {
			t.Errorf("不应接受 %q", arg)
		}
	}
	_, q, err := ParseCommand("daily 08:00 搜索 AI  新闻\n并汇总")
	if err != nil || q.Prompt != "搜索 AI  新闻\n并汇总" {
		t.Fatal(q, err)
	}
}

func TestPersistenceAndPause(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cron.jsonc")
	if err := os.WriteFile(path, []byte("\xef\xbb\xbf{\n// 我的任务\n\"jobs\":[],\n}"), 0600); err != nil {
		t.Fatal(err)
	}
	open := func() *Service {
		s, err := Open(t.Context(), dir, nil, slog.Default())
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := open()
	call := func(method string, id int) Result {
		r, err := s.Call("cron/"+method, Request{ID: id, Cwd: dir, Prompt: "天气", Schedule: "daily 08:00"})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if call("create", 0).ID != 1 || call("create", 0).ID != 2 {
		t.Fatal("编号")
	}
	call("pause", 1)
	call("delete", 2)
	s = open()
	if r := call("list", 0); len(r.Jobs) != 1 || r.Jobs[0].Next != nil || r.Jobs[0].Enabled {
		t.Fatalf("重启后暂停状态丢失：%+v", r)
	}
	if call("resume", 1).Jobs[0].Next == nil || call("create", 0).ID != 3 {
		t.Fatal("恢复或编号复用错误")
	}
	raw, _ := os.ReadFile(path)
	if !strings.Contains(string(raw), "// 我的任务") || !strings.HasPrefix(string(raw), "\ufeff") {
		t.Fatalf("注释或 BOM 丢失：%s", raw)
	}
	if err := os.WriteFile(path, append(raw, []byte("\n// 已在外部编辑")...), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Call("cron/delete", Request{ID: 1}); err == nil || len(s.jobs) != 2 {
		t.Fatal("外部编辑后不能按旧下标删除任务")
	}
}

func TestDueOnceNoOverlapAndLogs(t *testing.T) {
	dir := t.TempDir()
	started := make(chan int, 3)
	finish := make(chan struct{})
	run := func(_ context.Context, j Job) (string, error) {
		started <- j.ID
		<-finish
		return "example.jsonl", errors.New("测试错误")
	}
	s, err := Open(t.Context(), dir, run, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().Truncate(time.Minute).Add(2 * time.Minute)
	for _, spec := range []string{"once " + at.Format("2006-01-02 15:04"), "* * * * *"} {
		if _, err = s.Call("cron/create", Request{Cwd: dir, Prompt: "检查", Schedule: spec}); err != nil {
			t.Fatal(err)
		}
	}
	s.tick(at.Add(-time.Minute))
	s.tick(at)
	s.tick(at.Add(time.Minute))
	if _, err = s.Call("cron/run", Request{ID: 2}); err == nil {
		t.Fatal("重复运行")
	}
	if _, err = s.Call("cron/delete", Request{ID: 1}); err == nil {
		t.Fatal("删除正在运行的任务")
	}
	close(finish)
	s.workers.Wait()
	if len(started) != 2 {
		t.Fatalf("执行了 %d 次", len(started))
	}
	r, err := s.Call("cron/logs", Request{ID: 2})
	if err != nil || len(r.Logs) != 1 || r.Logs[0].Error != "测试错误" || r.Logs[0].Session != "example.jsonl" {
		t.Fatalf("日志：%+v %v", r, err)
	}
	s, err = Open(t.Context(), dir, run, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	if s.jobs[0].Enabled || s.jobs[0].Next != nil {
		t.Fatal("一次性任务重启后不能复跑")
	}
}

func TestStopCancelsAndDrainsWorkers(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	dir := t.TempDir()
	s, err := Open(ctx, dir, func(ctx context.Context, _ Job) (string, error) { <-ctx.Done(); return "", ctx.Err() }, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Call("cron/create", Request{Cwd: dir, Prompt: "检查", Schedule: "daily 08:00"}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Call("cron/run", Request{ID: 1}); err != nil {
		t.Fatal(err)
	}
	cancel()
	s.Serve()
	if s.jobs[0].Running {
		t.Fatal("未收尾")
	}
}
