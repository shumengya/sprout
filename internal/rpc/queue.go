package rpc

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/shumengya/sprout/internal/agent"
	"github.com/shumengya/sprout/internal/media"
	"github.com/shumengya/sprout/internal/workflow"
)

// 排队：一轮进行中提交的输入先放进队列，内核在一批工具执行完后经 Input.Queued 取走；
// 模型给出最终答案时还没取走的，在这一轮结束后由读循环逐条作为新的一轮开始。规则与 TUI 一致。

// inputParams 是 turn/start 与 turn/queue 共用的参数。
type inputParams struct {
	InvokeSkill bool   `json:"invokeSkill"`
	Text        string `json:"text"`
	Images      []struct {
		Path string `json:"path"`
		Data string `json:"data"` // base64，不含 data: 前缀；浏览器这类拿不到本地路径的客户端用它
		Name string `json:"name"`
	} `json:"images"`
}

// parseInput 把参数整理成内核的输入。图片读不了时整个请求失败，不会只发出一部分。
func (s *Server) parseInput(params json.RawMessage) (agent.Input, *Error) {
	var p inputParams
	if err := decodeParams(params, &p); err != nil {
		return agent.Input{}, err
	}
	if strings.TrimSpace(p.Text) == "" && len(p.Images) == 0 {
		return agent.Input{}, errorf(CodeInvalidParams, "text 与 images 不能都为空")
	}
	in := agent.Input{Text: p.Text}
	if p.InvokeSkill {
		text, name, err := workflow.SkillInvocation(p.Text, s.b.TriggerSkill)
		if err != nil {
			return agent.Input{}, errorf(CodeInvalidParams, "%v", err)
		}
		if name != "" {
			in.Text = text
		}
	}
	for i, im := range p.Images {
		path, data := strings.TrimSpace(im.Path), strings.TrimSpace(im.Data)
		switch {
		case path != "" && data != "":
			return agent.Input{}, errorf(CodeInvalidParams, "images[%d] 的 path 与 data 只能给一个", i)
		case path != "":
			img, _, err := media.LoadImage(path)
			if err != nil {
				return agent.Input{}, errorf(CodeInvalidParams, "%v", err)
			}
			in.Images = append(in.Images, img)
		case data != "":
			raw, err := base64.StdEncoding.DecodeString(data)
			if err != nil {
				return agent.Input{}, errorf(CodeInvalidParams, "images[%d].data 不是合法的 base64（不要带 data: 前缀）: %v", i, err)
			}
			name := strings.TrimSpace(im.Name)
			if name == "" {
				name = fmt.Sprintf("图片 %d", i+1)
			}
			img, err := media.Prepare(raw, name)
			if err != nil {
				return agent.Input{}, errorf(CodeInvalidParams, "%v", err)
			}
			in.Images = append(in.Images, img)
		default:
			return agent.Input{}, errorf(CodeInvalidParams, "images[%d] 需要 path 或 data", i)
		}
	}
	return in, nil
}

// queueTurn 实现 turn/queue：忙碌时排进队列，空闲时等同 turn/start。
// 客户端以为还在忙、其实这一轮刚结束的情况很常见，直接开始比返回错误让它重发更省事。
func (s *Server) queueTurn(params json.RawMessage) (any, func(), *Error) {
	s.mu.Lock()
	discussing := s.planRunning
	s.mu.Unlock()
	if discussing {
		return nil, nil, errorf(CodeBusy, "请等本轮计划讨论结束后再发送")
	}
	in, perr := s.parseInput(params)
	if perr != nil {
		return nil, nil, perr
	}
	if !s.busy() {
		return s.launchChecked(in, nil)
	}
	s.qmu.Lock()
	s.queue = append(s.queue, in)
	n := len(s.queue)
	s.qmu.Unlock()
	s.notifyQueue()
	return map[string]int{"queued": n}, nil, nil
}

// unqueue 实现 turn/unqueue：清空还没交给模型的排队输入。
func (s *Server) unqueue() (any, func(), *Error) {
	s.qmu.Lock()
	n := len(s.queue)
	s.queue = nil
	s.qmu.Unlock()
	if n > 0 {
		s.notifyQueue()
	}
	return map[string]int{"removed": n}, nil, nil
}

// takeQueue 是 Input.Queued：在 agent 的主 goroutine 里调用，一次取走全部。
func (s *Server) takeQueue() []agent.Input {
	s.qmu.Lock()
	out := s.queue
	s.queue = nil
	s.qmu.Unlock()
	if len(out) > 0 {
		s.notifyQueue()
	}
	return out
}

func (s *Server) popQueue() (agent.Input, bool) {
	s.qmu.Lock()
	defer s.qmu.Unlock()
	if len(s.queue) == 0 {
		return agent.Input{}, false
	}
	in := s.queue[0]
	s.queue = s.queue[1:]
	return in, true
}

func (s *Server) queueLen() int {
	s.qmu.Lock()
	defer s.qmu.Unlock()
	return len(s.queue)
}

// kickQueue 请读循环检查队列。容量为 1，已经有一个待处理的信号时不再放。
func (s *Server) kickQueue() {
	select {
	case s.kick <- struct{}{}:
	default:
	}
}

// startQueued 在读循环里开始队首那条。客户端抢先 turn/start 了新的一轮时什么也不做：
// 剩下的会被那一轮在工具执行完后取走，或者等它结束后再来一次。
func (s *Server) startQueued() {
	if s.busy() {
		return
	}
	in, ok := s.popQueue()
	if !ok {
		return
	}
	s.notifyQueue()
	if _, run, err := s.launchChecked(in, nil); err != nil {
		// 只有不可用会走到这里（比如热加载后丢了 API Key）。剩下的排队内容同样发不出去，一起丢掉并告诉客户端。
		s.unqueue()
		s.notify("notice", map[string]string{"message": "排队的提问没能发出：" + err.Message})
	} else {
		run()
	}
}

type wireQueued struct {
	Text   string      `json:"text"`
	Images []wireImage `json:"images"`
}

// notifyQueue 推送队列的当前内容。图片只给元数据，不带 base64。
func (s *Server) notifyQueue() {
	s.qmu.Lock()
	items := make([]wireQueued, 0, len(s.queue))
	for _, in := range s.queue {
		q := wireQueued{Text: in.Text, Images: []wireImage{}}
		for _, img := range in.Images {
			q.Images = append(q.Images, wireImage{Name: img.Name, MediaType: img.MediaType, Bytes: base64.StdEncoding.DecodedLen(len(img.Data))})
		}
		items = append(items, q)
	}
	s.qmu.Unlock()
	s.notify("queue", map[string]any{"items": items})
}
