package agent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/shumengya/sprout/internal/agent/event"
)

// Subagents 属于交互会话而非某一代 Agent。只有当前主代理可以取走队列、写历史和转发事件。
type Subagents struct {
	mu     sync.Mutex
	jobs   map[string]*childTask
	bg     *background
	active func() *Agent
}

func NewSubagents(active func() *Agent) *Subagents {
	return &Subagents{active: active, jobs: make(map[string]*childTask), bg: &background{ctx: context.Background(), wake: make(chan struct{}, 1)}}
}

type SubagentInfo struct {
	ID          string `json:"id"`
	Description string `json:"description"`
	Background  bool   `json:"background"`
}

type childTask struct {
	SubagentInfo
	owner  *Subagents
	ready  func()
	cancel context.CancelFunc
	queue  []Input
	closed bool
}

type childKey struct{}

// SubagentSession 只在主代理调用 agent 工具时可用。子代理自己的工具表没有 agent。
func SubagentSession(ctx context.Context) *Subagents {
	if j, ok := ctx.Value(childKey{}).(*childTask); ok {
		return j.owner
	}
	return nil
}

// SubagentInput 在装配完模型、工具与记录器后登记任务。此后 worker 不再读取主 app 的可变字段。
func SubagentInput(ctx context.Context, prompt, description string) (Input, error) {
	in := Input{Text: prompt}
	j, ok := ctx.Value(childKey{}).(*childTask)
	if !ok {
		return in, nil
	}
	s := j.owner
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.jobs[j.ID]; exists {
		return Input{}, fmt.Errorf("子代理编号 %s 正在使用", j.ID)
	}
	j.Description = description
	s.jobs[j.ID] = j
	in.child = j
	if j.ready != nil {
		j.ready()
	}
	return in, nil
}

func (j *childTask) finish() {
	j.cancel()
	s := j.owner
	s.mu.Lock()
	if s.jobs[j.ID] == j {
		delete(s.jobs, j.ID)
	}
	s.mu.Unlock()
}

// 取最后一批消息与停止接收必须原子完成，避免在最终回答与返回之间确认了消息却没交给模型。
func (j *childTask) take(final bool) []Input {
	j.owner.mu.Lock()
	defer j.owner.mu.Unlock()
	q := j.queue
	j.queue = nil
	if final && len(q) == 0 {
		j.closed = true
	}
	return q
}

func (s *Subagents) List() []SubagentInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]SubagentInfo, 0, len(s.jobs))
	for _, j := range s.jobs {
		if !j.closed {
			out = append(out, j.SubagentInfo)
		}
	}
	slices.SortFunc(out, func(a, b SubagentInfo) int { return strings.Compare(a.ID, b.ID) })
	return out
}

func (s *Subagents) Send(id, text string) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return errors.New("补充消息不能为空")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	j := s.jobs[id]
	if j == nil || j.closed {
		return fmt.Errorf("子代理 %q 不在运行中", id)
	}
	j.queue = append(j.queue, Input{Text: text})
	return nil
}

func (s *Subagents) Cancel(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	j := s.jobs[id]
	if j == nil || j.closed || !j.Background {
		return fmt.Errorf("没有运行中的后台子代理 %q", id)
	}
	j.closed = true
	j.cancel()
	return nil
}

func (s *Subagents) Wake() <-chan struct{} { return s.bg.wake }

// Flush 只在界面空闲时调用。结果作为下一次模型请求的上下文，不在空闲时主动发起付费请求。
func (s *Subagents) Flush(sink event.Sink) {
	a := s.active()
	a.mu.Lock()
	defer a.mu.Unlock()
	a.deliver(s.bg, event.Multi(sink, a.cfg.Recorder))
}

// Stop 在切换会话、分支或退出前调用，等子记录器关闭，再把最后的用量和结果写到原会话。
func (s *Subagents) Stop() bool {
	if !s.bg.pending() {
		return false
	}
	s.mu.Lock()
	for _, j := range s.jobs {
		j.closed = true
		j.cancel()
	}
	s.mu.Unlock()
	s.bg.wg.Wait()
	s.Flush(nil)
	return true
}
