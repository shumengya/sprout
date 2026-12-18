package workflow

import (
	"fmt"

	"github.com/shumengya/sprout/internal/agent"
	"github.com/shumengya/sprout/internal/agent/event"
)

// Cost 是本会话的累计花费。每次用量到达时按当时模型的单价累加，
// 中途切换模型后，之前的部分仍按旧模型的价格算，不会被新价格重算。
type Cost struct {
	USD     float64
	Priced  bool // 至少有一次用量带价格
	Partial bool // 至少有一次用量没有价格，USD 只是下限
}

// UsageOf 优先使用子代理派出时记录的单价；旧记录没有单价时才沿用主模型。
func UsageOf(e event.Event, price event.Price) (event.Usage, event.Price, bool) {
	if child, ok := e.(event.Subagent); ok {
		e = child.Event
		if child.Price != nil {
			price = *child.Price
		}
	}
	u, ok := e.(event.Usage)
	return u, price, ok
}

// Add 按单价累加一次用量的花费；单价是美元 / 百万 token。
func (c *Cost) Add(p event.Price, u event.Usage) {
	input := max(0, u.InputTokens-u.CacheReadTokens-u.CacheWriteTokens)
	if !p.Known {
		c.Partial = true
		return
	}
	c.Priced = true
	c.USD += (float64(input)*p.Input + float64(u.OutputTokens)*p.Output +
		float64(u.CacheReadTokens)*p.CacheRead + float64(u.CacheWriteTokens)*p.CacheWrite) / 1e6
}

// String 是“花费”一项的值：没有任何价格时是占位符；有一部分用量没价格时前面加 ≥，表示只是下限。
func (c Cost) String() string {
	if !c.Priced {
		return "—"
	}
	s := fmtUSD(c.USD)
	if c.Partial {
		s = "≥" + s
	}
	return s
}

// fmtUSD：不到 1 美元保留四位小数，否则两位。单轮花费常常只有零点几美分，两位小数会一直显示 $0.00。
func fmtUSD(v float64) string {
	if v < 1 {
		return fmt.Sprintf("$%.4f", v)
	}
	return fmt.Sprintf("$%.2f", v)
}

type MemoryReport struct {
	Sessions int
	Model    string
	Price    event.Price
	Usage    agent.Usage
}

func (r MemoryReport) Summary(err error) string {
	line := "没有待整理的历史会话"
	if err != nil {
		line = "整理失败：" + err.Error()
	} else if r.Sessions > 0 {
		line = fmt.Sprintf("已整理 %d 个会话", r.Sessions)
	}
	if r.Model != "" {
		var costs Cost
		u := r.Usage
		costs.Add(r.Price, event.Usage{InputTokens: u.InputTokens, OutputTokens: u.OutputTokens, CacheReadTokens: u.CacheReadTokens, CacheWriteTokens: u.CacheWriteTokens})
		line += fmt.Sprintf(" · %s · 输入 %d / 输出 %d · 费用 %s", r.Model, u.InputTokens, u.OutputTokens, costs.String())
	}
	return line
}
