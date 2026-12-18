package rpc

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/shumengya/sprout/internal/agent"
	"github.com/shumengya/sprout/internal/agent/event"
	"github.com/shumengya/sprout/internal/cron"
	"github.com/shumengya/sprout/internal/workflow"
)

type WorkflowInfo struct {
	Kind  string     `json:"kind"`
	Label string     `json:"label"`
	Task  string     `json:"task,omitempty"`
	Path  string     `json:"path,omitempty"`
	Next  *time.Time `json:"next,omitempty"`
}

func (s *Server) trackUsage(e event.Event, price event.Price) {
	if u, p, ok := workflow.UsageOf(e, price); ok {
		s.mu.Lock()
		s.cost.Add(p, u)
		s.mu.Unlock()
	}
}

// RestoreState 仅在装配或切换会话成功后调用。刷新快照不应重新启动已退出的计划。
func (s *Server) RestoreState(events []event.Event) {
	s.auto, s.plan = nil, nil
	s.cost = workflow.Cost{}
	info := s.b.Info()
	for _, e := range events {
		s.trackUsage(e, info.Price)
	}
	if id := workflow.LastPlanID(events); id != "" {
		s.plan = workflow.RestorePlan(info.DataDir, id)
	}
}

func (s *Server) workflowInfo() *WorkflowInfo {
	if p := s.plan; p != nil {
		return &WorkflowInfo{Kind: "plan", Label: "计划模式 · 只读调研", Path: p.Path}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.auto
	if a == nil {
		return nil
	}
	info := &WorkflowInfo{Kind: strings.TrimPrefix(a.Name, "/"), Label: a.Label(time.Now()), Task: a.Task}
	if !a.Running && a.Interval > 0 {
		next := a.Next
		info.Next = &next
	}
	return info
}

func (s *Server) workflowCommand(method string, params json.RawMessage) (any, func(), *Error) {
	var p struct {
		Kind string `json:"kind"`
		Text string `json:"text"`
		ID   string `json:"id"`
	}
	if err := decodeParams(params, &p); err != nil {
		return nil, nil, err
	}
	switch method {
	case "workflow/status":
		return map[string]any{"workflow": s.workflowInfo()}, nil, nil
	case "workflow/stop":
		s.mu.Lock()
		defer s.mu.Unlock()
		switch {
		case p.Kind == "plan" && s.plan != nil:
			s.plan = nil
			if s.planRunning {
				s.cancel()
			}
		case s.auto != nil && s.auto.Name == "/"+p.Kind:
			if s.auto.Running {
				s.cancel()
			}
			s.auto = nil
		default:
			return nil, nil, errorf(CodeInvalidParams, "当前没有对应的任务")
		}
		return struct{}{}, nil, nil
	}
	if s.busy() || s.queueLen() != 0 {
		return nil, nil, errBusy()
	}
	if method == "plan/read" || method == "plan/execute" {
		plan := s.plan
		if plan == nil {
			return nil, nil, errorf(CodeInvalidParams, "请先用 /plan 任务进入计划模式")
		}
		text, err := workflow.ReadPlan(plan.Path)
		if err != nil {
			return nil, nil, errorf(CodeSession, "无法读取计划，请先讨论生成文档：%v", err)
		}
		if method == "plan/read" {
			return map[string]string{"id": plan.ID, "text": text, "path": plan.Path}, nil, nil
		}
		in, ok := workflow.Execution(p.Text, text)
		if !ok || plan.ID != p.ID {
			return nil, nil, errorf(CodeInvalidParams, "计划已变化，尚未执行，请重新查看并确认")
		}
		s.plan = nil
		res, run, perr := s.launchChecked(in, nil)
		if perr != nil {
			s.plan = plan
		}
		return res, run, perr
	}
	if err := s.unavailable(); err != nil {
		return nil, nil, err
	}
	if s.auto != nil || s.plan != nil && p.Kind != "plan" {
		return nil, nil, errorf(CodeInvalidParams, "请先停止当前任务或退出计划模式")
	}
	text := strings.TrimSpace(p.Text)
	if p.Kind == "plan" {
		if s.plan == nil {
			s.plan = workflow.NewPlan(s.b.Info().DataDir, time.Now())
		}
		if s.plan == nil {
			return nil, nil, errorf(CodeSession, "无法定位计划文档")
		}
		if text == "" {
			return struct{}{}, nil, nil
		}
		return s.launchChecked(agent.Input{Text: text}, nil)
	}
	a, err := workflow.NewAuto("/"+p.Kind, text)
	if err != nil {
		return nil, nil, errorf(CodeInvalidParams, "%v", err)
	}
	s.auto = a
	return s.launchAuto()
}

func (s *Server) launchAuto() (any, func(), *Error) {
	a := s.auto
	_, in := a.Begin(time.Now())
	result, run, err := s.launchChecked(in, a)
	if err != nil {
		s.auto = nil
	}
	return result, run, err
}

// 只在上一轮完整发出结束事件后调度。等待时不占用会话，到点优先处理用户输入。
func (s *Server) scheduleAuto() <-chan time.Time {
	if s.busy() || s.auto == nil || s.queueLen() != 0 {
		return nil
	}
	if d := time.Until(s.auto.Next); d > 0 {
		return time.After(d)
	}
	if _, run, err := s.launchAuto(); err != nil {
		s.notify("notice", map[string]string{"message": err.Message})
	} else {
		run()
	}
	return nil
}

func parseCron(params json.RawMessage) (any, func(), *Error) {
	var p struct {
		Text string `json:"text"`
	}
	if err := decodeParams(params, &p); err != nil {
		return nil, nil, err
	}
	method, req, err := cron.ParseCommand(p.Text)
	if err != nil {
		return nil, nil, errorf(CodeInvalidParams, "%v", err)
	}
	return map[string]any{"method": method, "params": req}, nil, nil
}
