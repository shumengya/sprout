package cron

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tailscale/hujson"
)

// 每个数据目录只由常驻 serve 写入。运行中的任务只持有自己的副本，不占用调度锁。
type Service struct {
	mu      sync.Mutex
	ctx     context.Context
	path    string
	source  []byte
	jobs    []Status
	nextID  int
	run     func(context.Context, Job) (string, error)
	log     *slog.Logger
	workers sync.WaitGroup
}

const initial = "{\n  \"nextId\": 1,\n  \"jobs\": []\n}\n"

func Open(ctx context.Context, dir string, run func(context.Context, Job) (string, error), log *slog.Logger) (*Service, error) {
	s := &Service{ctx: ctx, path: filepath.Join(dir, "cron.jsonc"), run: run, log: log}
	raw, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		raw = []byte(initial)
	} else if err != nil {
		return nil, err
	} else {
		s.source = raw
	}
	if err := s.load(bytes.Clone(raw), time.Now()); err != nil {
		return nil, fmt.Errorf("cron.jsonc: %w", err)
	}
	return s, nil
}

func (s *Service) load(raw []byte, now time.Time) error {
	data, err := hujson.Standardize(bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf")))
	if err != nil {
		return err
	}
	var f struct {
		NextID int   `json:"nextId"`
		Jobs   []Job `json:"jobs"`
	}
	if err := json.Unmarshal(data, &f); err != nil {
		return err
	}
	if f.Jobs == nil {
		return fmt.Errorf("需要 jobs 数组")
	}
	s.nextID = max(1, f.NextID)
	for _, j := range f.Jobs {
		if j.ID <= 0 || s.index(j.ID) >= 0 {
			return fmt.Errorf("任务编号无效或重复：%d", j.ID)
		}
		if strings.TrimSpace(j.Prompt) == "" || !filepath.IsAbs(j.Cwd) {
			return fmt.Errorf("任务 %d 缺少任务正文或绝对工作目录", j.ID)
		}
		next, err := j.Next(now)
		if err != nil {
			return fmt.Errorf("任务 %d：%w", j.ID, err)
		}
		st := Status{Job: j}
		if j.Enabled && !next.IsZero() {
			st.Next = &next
		} else {
			st.Enabled = false
		}
		s.jobs = append(s.jobs, st)
		s.nextID = max(s.nextID, j.ID+1)
	}
	return nil
}

func (s *Service) index(id int) int {
	for i, j := range s.jobs {
		if j.ID == id {
			return i
		}
	}
	return -1
}

// 修改 JSONC 树以保留用户注释；同目录写完再改名，避免服务中途退出留下半份任务表。
func (s *Service) save(i int, job *Job) error {
	raw, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) && s.source == nil {
		raw = []byte(initial)
	} else if err != nil {
		return err
	} else if !bytes.Equal(raw, s.source) {
		// JSON Patch 按下标定位，外部增删或重排过就不能再用旧下标写回。
		return fmt.Errorf("cron.jsonc 已被外部修改，请重启常驻服务后再操作")
	}
	body := bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
	v, err := hujson.Parse(body)
	if err != nil {
		return err
	}
	var patch string
	if i < 0 {
		b, err := json.Marshal(job)
		if err != nil {
			return err
		}
		patch = fmt.Sprintf(`[{"op":"add","path":"/jobs/-","value":%s},{"op":"add","path":"/nextId","value":%d}]`, b, job.ID+1)
	} else {
		path := "/jobs/" + strconv.Itoa(i)
		if job == nil {
			patch = fmt.Sprintf(`[{"op":"remove","path":"%s"}]`, path)
		} else {
			patch = fmt.Sprintf(`[{"op":"add","path":"%s/enable","value":%t}]`, path, job.Enabled)
		}
	}
	if err = v.Patch([]byte(patch)); err != nil {
		return err
	}
	v.Format()
	tmp, err := os.CreateTemp(filepath.Dir(s.path), ".cron-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	updated := append(raw[:len(raw)-len(body)], v.Pack()...)
	_, err = tmp.Write(updated)
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err := os.Rename(tmp.Name(), s.path); err != nil {
		return err
	}
	s.source = updated
	return nil
}

func (s *Service) Call(method string, req Request) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out Result
	if err := s.ctx.Err(); err != nil {
		return out, err
	}
	now := time.Now()
	i := s.index(req.ID)
	if method != "cron/create" && method != "cron/list" && i < 0 {
		return out, fmt.Errorf("没有任务 #%d", req.ID)
	}
	out.ID = req.ID
	switch method {
	case "cron/list":
	case "cron/create":
		if strings.TrimSpace(req.Prompt) == "" || !filepath.IsAbs(req.Cwd) {
			return out, fmt.Errorf("需要任务正文和绝对工作目录")
		}
		next, err := req.Next(now)
		if err != nil {
			return out, err
		}
		if next.IsZero() {
			return out, fmt.Errorf("一次性任务必须在未来执行")
		}
		req.ID = s.nextID
		j := Job{Request: req, Enabled: true}
		if err := s.save(-1, &j); err != nil {
			return out, err
		}
		s.jobs = append(s.jobs, Status{Job: j, Next: &next})
		s.nextID++
		out.ID = j.ID
	case "cron/pause", "cron/resume":
		if err := s.enable(i, method == "cron/resume", now); err != nil {
			return out, err
		}
	case "cron/delete":
		if s.jobs[i].Running {
			return out, fmt.Errorf("任务正在运行，请结束后再删除")
		}
		if err := s.save(i, nil); err != nil {
			return out, err
		}
		s.jobs = append(s.jobs[:i], s.jobs[i+1:]...)
	case "cron/run":
		if s.jobs[i].Running {
			return out, fmt.Errorf("任务已在运行")
		}
		s.launch(i, now)
	case "cron/logs":
		logs, err := s.logs(req.ID)
		if err != nil {
			return out, err
		}
		out.Logs = logs
	default:
		return out, fmt.Errorf("未知方法 %s", method)
	}
	out.Jobs = append([]Status{}, s.jobs...)
	return out, nil
}

func (s *Service) enable(i int, on bool, now time.Time) error {
	st := s.jobs[i]
	st.Enabled = on
	st.Next = nil
	if on {
		next, err := st.Job.Next(now)
		if err != nil {
			return err
		}
		if next.IsZero() {
			return fmt.Errorf("一次性任务时间已过")
		}
		st.Next = &next
	}
	if err := s.save(i, &st.Job); err != nil {
		return err
	}
	s.jobs[i] = st
	return nil
}

func (s *Service) Serve() {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-s.ctx.Done():
			// 等已通过 ctx 检查的手动执行完成登记，之后不会再向 workers 添加任务。
			s.mu.Lock()
			s.mu.Unlock()
			s.workers.Wait()
			return
		case <-tick.C:
			s.tick(time.Now())
		}
	}
}

func (s *Service) tick(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx.Err() != nil {
		return
	}
	for i := range s.jobs {
		st := &s.jobs[i]
		if st.Next == nil || st.Next.After(now) {
			continue
		}
		// 从当前时刻重算，休眠唤醒只执行一次；同一任务仍在运行则跳过这个时点。
		next, err := st.Job.Next(now)
		if err == nil && next.IsZero() {
			err = s.enable(i, false, now)
		} else if err == nil {
			st.Next = &next
		}
		if err != nil {
			st.Next = nil
			st.Enabled = false
			s.log.Error("调度失败", "job", st.ID, "error", err)
			continue
		}
		if !st.Running {
			s.launch(i, now)
		}
	}
}

func (s *Service) launch(i int, now time.Time) {
	j := s.jobs[i].Job
	s.jobs[i].Running = true
	s.workers.Go(func() {
		session, err := s.run(s.ctx, j)
		r := Run{Started: now, Finished: time.Now(), Session: session}
		if err != nil {
			r.Error = err.Error()
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		s.jobs[s.index(j.ID)].Running = false
		f, err := os.OpenFile(s.logPath(j.ID), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
		if err == nil {
			err = json.NewEncoder(f).Encode(r)
			f.Close()
		}
		if err != nil {
			s.log.Error("定时任务日志写入失败", "job", j.ID, "error", err)
		}
	})
}

func (s *Service) logPath(id int) string {
	return filepath.Join(filepath.Dir(s.path), fmt.Sprintf("cron-%d.jsonl", id))
}

func (s *Service) logs(id int) ([]Run, error) {
	f, err := os.Open(s.logPath(id))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var runs []Run
	dec := json.NewDecoder(f)
	for {
		var r Run
		if err := dec.Decode(&r); err == io.EOF {
			return runs, nil
		} else if err != nil {
			return nil, err
		}
		runs = append(runs, r)
		if len(runs) > 20 {
			runs = runs[1:]
		}
	}
}
