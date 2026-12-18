// Package workflow 是终端与 RPC 共用的交互任务规则。
package workflow

import (
	"fmt"
	"strings"
	"time"

	"github.com/shumengya/sprout/internal/agent"
	"github.com/shumengya/sprout/internal/agent/event"
)

const GoalLimit = 10

type Auto struct {
	Name, Task string
	Interval   time.Duration
	Next       time.Time
	Round      int
	Running    bool // 等待期间用户可以另起普通对话，不能把那一轮的结果算给本任务
	lastLine   string
}

func NewAuto(name, arg string) (*Auto, error) {
	if name != "/goal" && name != "/loop" || strings.TrimSpace(arg) == "" {
		return nil, fmt.Errorf("请指定 /goal 目标或 /loop 间隔 任务")
	}
	a := &Auto{Name: name, Task: arg}
	if name == "/loop" {
		d, task, _ := strings.Cut(arg, " ")
		interval, err := time.ParseDuration(d)
		a.Task = strings.TrimSpace(task)
		if err != nil || interval < time.Second || a.Task == "" {
			return nil, fmt.Errorf("用法：/loop 间隔 任务（间隔至少 1s，例如 /loop 5m 查看构建进度）")
		}
		a.Interval = interval
	}
	return a, nil
}

func (a *Auto) Label(now time.Time) string {
	if a.Name == "/goal" {
		return fmt.Sprintf("/goal 第 %d/%d 轮", a.Round, GoalLimit)
	}
	s := fmt.Sprintf("/loop %s · 第 %d 次", a.Interval, a.Round)
	if a.Running {
		return s
	}
	if !now.Before(a.Next) {
		return s + "已结束，等待空闲"
	}
	return s + "已结束，" + fmt.Sprintf("%d 秒", max(int((a.Next.Sub(now)+time.Second-1)/time.Second), 1)) + "后再次执行"
}

func (a *Auto) Begin(now time.Time) (string, agent.Input) {
	a.Round++
	a.Running, a.lastLine = true, ""
	text := a.Label(now) + "：" + a.Task
	label := text
	if a.Name == "/goal" {
		text += `

本轮请结合已有进展，直接推进上述目标，不要重复已完成的操作。对照目标实际验证结果，说明证据和未完成项。
仅在已核验达成时，最后单独一行写 [GOAL_DONE]；需要用户决定、缺少必要条件或无法继续时，说明阻塞原因，最后单独一行写 [GOAL_BLOCKED]。否则说明下一步，Sprout 会自动继续。`
	} else {
		text += `

只执行本次任务并报告结果，不要自行等待或设置定时器。若用户指定的停止条件已满足，或遇到无法继续的阻碍，请说明原因并在最后单独一行写 [LOOP_STOP]；否则由 Sprout 定时发起下一次。`
	}
	return label, agent.Input{Text: text}
}

// 只认最后一次模型回答的独立末行，不从流式片段或工具结果推断完成。
func (a *Auto) Observe(content string) {
	text := strings.TrimSpace(content)
	a.lastLine = strings.TrimSpace(text[strings.LastIndexByte(text, '\n')+1:])
}

func (a *Auto) Finish(reason string, now time.Time) string {
	a.Running = false
	var note string
	switch {
	case reason != event.ReasonStop:
		note = "本轮未正常完成，已停止。"
	case a.Name == "/loop" && a.lastLine == "[LOOP_STOP]":
		note = "模型报告停止条件满足或任务受阻，已停止。"
	case a.Name == "/goal" && a.lastLine == "[GOAL_DONE]":
		note = "模型报告目标已达成。"
	case a.Name == "/goal" && a.lastLine == "[GOAL_BLOCKED]":
		note = "目标受阻，已停止。"
	case a.Name == "/goal" && a.Round >= GoalLimit:
		note = fmt.Sprintf("已达 %d 轮上限，尚未确认目标完成。", GoalLimit)
	default:
		a.Next = now.Add(a.Interval)
		return ""
	}
	return a.Name + " " + note
}
