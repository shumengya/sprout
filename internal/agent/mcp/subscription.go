package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/shumengya/sprout/internal/agent/tool"
)

type resourceWatch struct {
	subscribe, listChanged bool
	op                     sync.Mutex // 订阅和退订串行，等待确认时读循环仍要能更新状态。
	mu                     sync.Mutex
	streams                map[string]*subscription // 空 URI 表示资源列表
	updates                []string
	stopGET                context.CancelFunc
}

type subscription struct {
	id   uint64
	ack  chan error
	stop context.CancelFunc
}

func (c *Client) setResources(raw json.RawMessage) {
	c.resources = hasCapability(raw, "resources")
	var caps struct {
		Resources struct {
			Subscribe   bool
			ListChanged bool
		}
	}
	_ = json.Unmarshal(raw, &caps)
	c.watch.subscribe, c.watch.listChanged = caps.Resources.Subscribe, caps.Resources.ListChanged
}

func (w *resourceWatch) record(s string) {
	if slices.Contains(w.updates, s) {
		return
	}
	if len(w.updates) == 100 {
		w.updates = w.updates[1:]
	}
	w.updates = append(w.updates, s)
}

func (c *Client) startResourceEvents(tr transport) {
	w := &c.watch
	if !w.subscribe && !w.listChanged {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.stopGET != nil {
		w.stopGET()
		w.record("会话已重建，请重新订阅资源")
	}
	w.streams = make(map[string]*subscription)
	if c.stateless {
		if w.listChanged {
			go func() {
				if err := c.listen(c.life, ""); err != nil {
					w.mu.Lock()
					w.record("资源列表订阅失败")
					w.mu.Unlock()
				}
			}()
		}
		return
	}
	t, ok := tr.(*httpTransport)
	if !ok {
		return
	}
	ctx, cancel := context.WithCancel(c.life)
	w.stopGET = cancel
	go func() {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, t.spec.URL, nil)
		if err != nil {
			return
		}
		req.Header.Set("Accept", "text/event-stream")
		resp, err := t.do(req, "", "")
		if err == nil {
			defer resp.Body.Close()
			if strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
				_, _ = readSSEResponse(resp.Body, 0, "GET", sseHandlers{notify: t.hook()})
			}
		}
		w.mu.Lock()
		defer w.mu.Unlock()
		if ctx.Err() == nil {
			w.record("独立通知流不可用，仅接收请求中的通知")
		}
	}()
}

func (c *Client) resourceNotification(method string, params json.RawMessage) {
	var p struct {
		URI  string
		Meta struct {
			ID json.RawMessage `json:"io.modelcontextprotocol/subscriptionId"`
		} `json:"_meta"`
		Notifications struct {
			ResourcesListChanged  bool
			ResourceSubscriptions []string
		}
		RequestID json.RawMessage `json:"requestId"`
	}
	if json.Unmarshal(params, &p) != nil {
		return
	}
	w := &c.watch
	w.mu.Lock()
	defer w.mu.Unlock()
	if c.stateless {
		if method == "notifications/cancelled" {
			p.Meta.ID = p.RequestID
		}
		id, ok := parseID(p.Meta.ID)
		if !ok {
			return
		}
		for uri, s := range w.streams {
			if s.id != id {
				continue
			}
			switch method {
			case "notifications/subscriptions/acknowledged":
				var err error
				if uri == "" && !p.Notifications.ResourcesListChanged || uri != "" && !slices.Contains(p.Notifications.ResourceSubscriptions, uri) {
					err = fmt.Errorf("服务端未同意该订阅")
				}
				select {
				case s.ack <- err:
				default:
				}
			case "notifications/cancelled":
				s.stop()
			case "notifications/resources/list_changed":
				if uri == "" {
					w.record("资源列表已变更")
				}
			case "notifications/resources/updated":
				if uri != "" && p.URI != "" {
					w.record("资源已更新：" + p.URI)
				}
			}
			return
		}
		return
	}
	if method == "notifications/resources/list_changed" && c.resources {
		w.record("资源列表已变更")
	}
	if method == "notifications/resources/updated" && p.URI != "" && w.subscribe {
		w.record("资源已更新：" + p.URI)
	}
}

// 新协议以请求存活期表示订阅；调用工具只等第一条确认，不等流结束。
func (c *Client) listen(ctx context.Context, uri string) error {
	w := &c.watch
	life, stop := context.WithCancel(c.life)
	s := &subscription{id: c.tr.reserveID(), ack: make(chan error, 1), stop: stop}
	w.mu.Lock()
	w.streams[uri] = s
	w.mu.Unlock()
	filter := map[string]any{"resourcesListChanged": true}
	if uri != "" {
		filter = map[string]any{"resourceSubscriptions": []string{uri}}
	}
	params := c.wrap(map[string]any{"notifications": filter})
	go func() {
		defer stop()
		_, err := c.tr.requestID(life, s.id, "subscriptions/listen", "", params)
		if err == nil {
			err = fmt.Errorf("订阅流已结束")
		}
		w.mu.Lock()
		if w.streams[uri] == s {
			delete(w.streams, uri)
			w.record("订阅已结束：" + uri)
		}
		w.mu.Unlock()
		select {
		case s.ack <- err:
		default:
		}
	}()
	var err error
	select {
	case err = <-s.ack:
	case <-ctx.Done():
		err = ctx.Err()
	case <-time.After(c.spec.timeout()):
		err = fmt.Errorf("等待订阅确认超时")
	}
	if err != nil {
		w.mu.Lock()
		delete(w.streams, uri)
		w.mu.Unlock()
		stop()
	}
	return err
}

type watchResources struct{ client *Client }

func (r *watchResources) Name() string { return QualifiedName(r.client.Name(), "watch_resources") }
func (r *watchResources) Aliases() []string {
	return []string{LegacyName(r.client.Name(), "watch_resources")}
}
func (r *watchResources) Description() string {
	if !r.client.watch.subscribe {
		return "用 changes 查询并取走资源列表的变更通知。"
	}
	return "按 URI 订阅（subscribe）或退订（unsubscribe）资源。changes 列出订阅并取走最近 100 条变更通知，内容需用 read_resource 重新读取。订阅仅限当前连接。"
}
func (r *watchResources) Parameters() json.RawMessage {
	if !r.client.watch.subscribe {
		return json.RawMessage(`{"type":"object","properties":{"action":{"type":"string","enum":["changes"]}},"required":["action"]}`)
	}
	return json.RawMessage(`{"type":"object","properties":{"action":{"type":"string","enum":["subscribe","unsubscribe","changes"]},"uri":{"type":"string"}},"required":["action"]}`)
}
func (r *watchResources) Run(ctx context.Context, raw json.RawMessage) (tool.Result, error) {
	c := r.client
	w := &c.watch
	out := tool.Result{Command: "mcp " + c.Name() + "/watch_resources"}
	var args struct{ Action, URI string }
	if err := json.Unmarshal(raw, &args); err != nil {
		return out, err
	}
	w.op.Lock()
	defer w.op.Unlock()
	w.mu.Lock()
	if args.Action == "changes" {
		var active []string
		for uri := range w.streams {
			if uri != "" {
				active = append(active, uri)
			}
		}
		sort.Strings(active)
		out.Stdout = fmt.Sprintf("已订阅 %d 项：%s\n变更 %d 条：\n%s", len(active), strings.Join(active, "、"), len(w.updates), strings.Join(w.updates, "\n"))
		w.updates = nil
		w.mu.Unlock()
		return out, nil
	}
	s, exists := w.streams[args.URI]
	w.mu.Unlock()
	if !w.subscribe || strings.TrimSpace(args.URI) == "" || (args.Action != "subscribe" && args.Action != "unsubscribe") {
		return out, fmt.Errorf("需要支持的 action 和资源 URI")
	}
	add := args.Action == "subscribe"
	if exists != add {
		if c.stateless && add {
			if err := c.listen(ctx, args.URI); err != nil {
				return out, err
			}
		} else {
			if !c.stateless {
				if _, err := c.send(ctx, "resources/"+args.Action, "", map[string]any{"uri": args.URI}); err != nil {
					return out, err
				}
			} else {
				s.stop()
			}
			w.mu.Lock()
			if add {
				w.streams[args.URI] = &subscription{}
			} else {
				delete(w.streams, args.URI)
			}
			w.mu.Unlock()
		}
	}
	if add {
		out.Stdout = "已订阅：" + args.URI
	} else {
		out.Stdout = "已退订：" + args.URI
	}
	return out, nil
}
