package session

import (
	"slices"
	"strings"

	"github.com/shumengya/sprout/internal/agent/event"
)

// MemoryPrompts 只取当前分支已经完成的新提问，不重放图片、工具输出、思维链或其他分支。
// 轮号按原文件计数，压缩和重命名不影响增量位置。
func MemoryPrompts(path string, after int) ([]string, int, error) {
	p, err := parseFile(path)
	if err != nil {
		return nil, after, err
	}
	var turns []int
	for i := p.cur; i > 0; i = p.segs[i].parent {
		if p.segs[i].turn == 0 {
			continue
		}
		if p.segs[i].turn <= after {
			break
		}
		turns = append(turns, i)
	}
	// 从旧到新推进，超过本批上限的轮次留给下次，不能跳过中间的纠正。
	var prompts []string
	last := after
	for _, i := range slices.Backward(turns) {
		seg := p.segs[i]
		var text []string
		for _, r := range seg.recs {
			switch r.Type {
			case "user", "user_queued":
				text = append(text, r.Content)
			case "turn":
				last = max(last, seg.turn)
				if r.Reason == event.ReasonStop {
					if q := oneLine(strings.Join(text, "\n"), 800); q != "" {
						prompts = append(prompts, q)
					}
				}
			}
		}
		if len(prompts) >= 5 {
			break
		}
	}
	return prompts, last, nil
}
