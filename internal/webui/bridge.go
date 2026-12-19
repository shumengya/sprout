package webui

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"sync"
)

// bridge 在浏览器与 JSON-RPC 服务端之间转发消息。服务端那一侧只是一对按行读写的流
// （同一进程里的 rpc.Server，或者将来的 sprout serve 子进程），所以本包不依赖内核和 internal/rpc。
//
// 浏览器的请求改写 id 后写给服务端，响应按 id 交回发起它的 HTTP 请求；
// 通知与服务端请求广播给所有 SSE 连接，同时维护一份快照，新标签页连上时一次性补齐（见 docs/m4-webui.md §4.3）。
type bridge struct {
	w   io.Writer
	wmu sync.Mutex // 一条消息一行，不同 goroutine 的写入必须整行互斥
	log *slog.Logger

	mu      sync.Mutex
	nextID  int
	waiters map[string]*waiter
	subs    map[*subscriber]struct{}
	seq     int64
	ring    []sseMsg // 最近 ringSize 条广播，断线重连时补发
	closed  bool

	// 快照
	info        json.RawMessage
	history     json.RawMessage   // session/current 的 events
	live        []json.RawMessage // 上次刷新历史之后推送的 event 通知的 params
	queue       json.RawMessage   // 最近一次 queue 通知的 params
	requests    []pendingRequest  // 还没被回答的服务端请求，按到达顺序
	sessionPath string            // 当前会话文件，/api/files 以它所在的目录为根
}

// ringSize 是断线重连时最多能补发的消息条数；缺得更多就重发快照。
const ringSize = 2000

// subscriberBuffer 是每个 SSE 连接的待发队列。写满说明这个标签页跟不上，断开它，让浏览器重连后补发或拿快照。
const subscriberBuffer = 512

type waiter struct {
	ch      chan []byte // 浏览器的请求：收到的响应（id 已改回原值）
	origID  json.RawMessage
	method  string
	minimal bool
	// handle 非 nil 表示 bridge 自己发的请求，在读循环里直接处理结果，保证和前后的通知顺序一致。
	handle func(result, rpcErr json.RawMessage)
}

type pendingRequest struct {
	id   string
	line json.RawMessage
}

type subscriber struct {
	ch chan sseMsg
}

// sseMsg 是一条 SSE 消息。snapshot 为 true 时 data 不存进环形缓冲（太大），重连补发跨过它时改发新快照。
type sseMsg struct {
	seq      int64
	event    string
	data     json.RawMessage
	history  json.RawMessage
	snapshot bool
}

// probe 是一行 JSON-RPC 消息里 bridge 关心的字段。
type probe struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  json.RawMessage `json:"error"`
}

// capabilities 是 bridge 代表浏览器声明的能力：表单和确认框都由页面来答。
var capabilities = json.RawMessage(`{"elicitation":true,"elicitationUrl":true,"sampling":true}`)

func newBridge(w io.Writer, log *slog.Logger) *bridge {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &bridge{w: w, log: log, waiters: map[string]*waiter{}, subs: map[*subscriber]struct{}{},
		history: json.RawMessage("[]"), queue: json.RawMessage(`{"items":[]}`), info: json.RawMessage("{}")}
}

// run 逐行读服务端的输出，直到流结束。
func (b *bridge) run(r io.Reader) {
	br := bufio.NewReader(r)
	for {
		line, err := br.ReadBytes('\n')
		if line = bytes.TrimSpace(line); len(line) > 0 {
			b.handleLine(line)
		}
		if err != nil {
			if err != io.EOF {
				b.log.Warn("读取 rpc 输出失败", "error", err.Error())
			}
			b.shutdown()
			return
		}
	}
}

// shutdown 在服务端的流结束后收尾：等着的 HTTP 请求拿到错误，SSE 连接全部断开。
func (b *bridge) shutdown() {
	b.mu.Lock()
	b.closed = true
	waiters := b.waiters
	b.waiters = map[string]*waiter{}
	for sub := range b.subs {
		close(sub.ch)
	}
	b.subs = map[*subscriber]struct{}{}
	b.mu.Unlock()
	for _, wt := range waiters {
		if wt.ch != nil {
			wt.ch <- errorResponse(wt.origID, -32603, "服务已停止")
		}
	}
}

func (b *bridge) handleLine(line []byte) {
	var p probe
	if err := json.Unmarshal(line, &p); err != nil {
		b.log.Warn("rpc 输出不是合法 JSON", "error", err.Error())
		return
	}
	switch {
	case p.Method == "":
		b.handleResponse(line, p)
	case len(p.ID) > 0:
		// 服务端请求（mcp/elicit、mcp/sample）：记下来，没回答前新连上的标签页也能看到。
		var id string
		_ = json.Unmarshal(p.ID, &id)
		b.mu.Lock()
		b.requests = append(b.requests, pendingRequest{id: id, line: append(json.RawMessage(nil), line...)})
		b.broadcastLocked("rpc", line)
		b.mu.Unlock()
	case p.Method == "event":
		var e struct {
			Automatic bool   `json:"automatic"`
			Kind      string `json:"kind"`
		}
		_ = json.Unmarshal(p.Params, &e)
		b.mu.Lock()
		if e.Kind == "message.completed" {
			b.live = dropDeltas(b.live)
		}
		b.live = append(b.live, append(json.RawMessage(nil), p.Params...))
		b.broadcastLocked("rpc", line)
		b.mu.Unlock()
		if e.Kind == "turn.finished" {
			go b.refresh(false)
		} else if e.Automatic || e.Kind == "background.finished" {
			go b.refreshInfo()
		}
	case p.Method == "request/cancelled":
		// 后台子代理的输入请求能跨轮，只按请求编号关闭，不能在主轮结束时一并清空。
		var cancelled struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(p.Params, &cancelled) == nil {
			b.resolve(cancelled.ID)
		}
	case p.Method == "chore":
		b.mu.Lock()
		b.broadcastLocked("rpc", line)
		b.mu.Unlock()
		go b.refreshInfo()
	case p.Method == "queue":
		b.mu.Lock()
		b.queue = append(json.RawMessage(nil), p.Params...)
		b.broadcastLocked("rpc", line)
		b.mu.Unlock()
	default:
		b.mu.Lock()
		b.broadcastLocked("rpc", line)
		b.mu.Unlock()
	}
}

func (b *bridge) handleResponse(line []byte, p probe) {
	var id string
	if json.Unmarshal(p.ID, &id) != nil {
		return
	}
	b.mu.Lock()
	wt := b.waiters[id]
	delete(b.waiters, id)
	b.mu.Unlock()
	if wt == nil {
		return
	}
	if wt.handle != nil {
		wt.handle(p.Result, p.Error)
		return
	}
	if !isError(p.Error) {
		switch wt.method {
		case "session/resume", "session/navigate":
			// 响应已含完整历史，按读循环的顺序直接发布，不再重放一次会话文件。
			notice := b.setHistory(p.Result, true)
			go b.refreshInfo()
			if wt.minimal {
				// 页面从 SSE 接收历史，HTTP 不再重复编码和传输整份会话。
				wt.ch <- mustJSON(map[string]any{"jsonrpc": "2.0", "id": wt.origID, "result": map[string]string{"notice": notice}})
				return
			}
		case "session/new":
			// 新会话在首次提问前没有文件，立即发布空历史，避免下一轮已开始时取不到快照。
			var result struct {
				Info json.RawMessage `json:"info"`
			}
			_ = json.Unmarshal(p.Result, &result)
			b.mu.Lock()
			if len(result.Info) > 0 {
				b.info = result.Info
			}
			b.history, b.live, b.sessionPath = json.RawMessage(`[]`), nil, ""
			b.broadcastSnapshotLocked()
			b.mu.Unlock()
			go b.refreshInfo()
		case "session/compact":
			go b.refresh(true)
		case "workflow/start", "workflow/stop", "plan/execute", "model/switch", "model/save", "model/delete", "effort/set", "settings/set", "settings/reload", "context/set", "initialize":
			go b.refreshInfo()
		}
	}
	// 浏览器可能已经断开（比如压缩途中关了页面），通道有 1 个缓冲，响应直接丢掉也不会阻塞。
	wt.ch <- withID(line, wt.origID)
}

// dropDeltas 去掉暂存里的流式增量。只在 message.completed 到达时调用：那次调用的完整内容就在它里面，
// 更早的调用的增量在各自完成时已经去掉了。中断的调用没有 message.completed，增量留着，界面才能显示半截内容。
func dropDeltas(live []json.RawMessage) []json.RawMessage {
	out := live[:0]
	for _, ev := range live {
		var e struct {
			Kind string `json:"kind"`
		}
		_ = json.Unmarshal(ev, &e)
		if e.Kind == "message.delta" || e.Kind == "reasoning.delta" {
			continue
		}
		out = append(out, ev)
	}
	return out
}

// refresh 重新取 info 和当前会话的历史。reset 为 true 时随后给所有标签页发新快照。
//
// 结果在读循环里处理：session/current 的响应在输出流里的位置，正好把“已经在会话文件里的”和“之后的新事件”分开。
// 服务端忙（排队的输入已经自动开始了新的一轮）时保留旧历史与暂存，等下一次空闲再刷新。
func (b *bridge) refresh(reset bool) {
	b.refreshInfo()
	b.callInternal("session/current", nil, func(result, rpcErr json.RawMessage) {
		if !isError(rpcErr) {
			b.setHistory(result, reset)
		}
	})
}

func (b *bridge) refreshInfo() {
	b.callInternal("initialize", json.RawMessage(`{"capabilities":`+string(capabilities)+`}`), func(result, rpcErr json.RawMessage) {
		if isError(rpcErr) {
			return
		}
		b.mu.Lock()
		b.info = append(json.RawMessage(nil), result...)
		b.broadcastLocked("info", b.info)
		b.mu.Unlock()
	})
}

func (b *bridge) setHistory(result json.RawMessage, reset bool) string {
	var r struct {
		Path   string          `json:"path"`
		Events json.RawMessage `json:"events"`
		Notice string          `json:"notice"`
	}
	if json.Unmarshal(result, &r) != nil {
		return ""
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.history, b.live, b.sessionPath = r.Events, nil, r.Path
	if reset {
		b.broadcastSnapshotLocked()
	}
	return r.Notice
}

// callInternal 以 bridge 自己的名义发一个请求，结果交给 handle。
func (b *bridge) callInternal(method string, params json.RawMessage, handle func(result, rpcErr json.RawMessage)) {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	id := b.newIDLocked()
	b.waiters[id] = &waiter{method: method, handle: handle}
	b.mu.Unlock()
	msg := map[string]any{"jsonrpc": "2.0", "id": id, "method": method}
	if len(params) > 0 {
		msg["params"] = params
	}
	b.send(mustJSON(msg))
}

func (b *bridge) newIDLocked() string {
	b.nextID++
	return "web-" + strconv.Itoa(b.nextID)
}

func (b *bridge) send(line []byte) {
	b.wmu.Lock()
	defer b.wmu.Unlock()
	if _, err := b.w.Write(append(line, '\n')); err != nil {
		b.log.Warn("写入 rpc 请求失败", "error", err.Error())
	}
}

// forward 处理浏览器 POST 来的一条消息。是请求时等到响应再返回（status 200）；
// 是通知或对服务端请求的回答时转发后立即返回 202，没有响应体。
func (b *bridge) forward(ctx context.Context, body []byte, minimal, onHost bool) ([]byte, int) {
	body = bytes.TrimSpace(body)
	if len(body) > 0 && body[0] == '[' {
		return errorResponse(nil, -32600, "不支持批量请求，请逐条发送"), 200
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(body, &m); err != nil {
		return errorResponse(nil, -32700, "不是合法的 JSON: "+err.Error()), 200
	}
	// 后端按结构体解码时不区分大小写，桥接层和后端必须看到同一个方法名。
	for key := range m {
		if key != "method" && strings.EqualFold(key, "method") {
			return errorResponse(nil, -32600, "请使用小写 method 字段"), 200
		}
	}
	var method string
	_ = json.Unmarshal(m["method"], &method)
	origID, hasID := m["id"]
	hasID = hasID && len(origID) > 0

	switch {
	case method == "":
		// 对服务端请求的回答：原样转发，先到的生效；其他标签页关掉同一个表单。
		var id string
		_ = json.Unmarshal(origID, &id)
		b.send(body)
		b.resolve(id)
		return nil, 202
	case method == "workspace/pick" && !onHost:
		// 远端用户不能在服务端桌面弹出窗口，仍可用 workspace/list 浏览目录。
		if !hasID {
			return nil, 202
		}
		return mustJSON(map[string]any{"jsonrpc": "2.0", "id": origID, "result": map[string]bool{"supported": false}}), 200
	case method == "shutdown":
		if hasID {
			return errorResponse(origID, -32601, "WebUI 里不能调用 shutdown：服务随 sprout web 进程退出"), 200
		}
		return nil, 202
	case !hasID:
		b.send(body)
		return nil, 202
	}

	if method == "initialize" {
		m["params"] = withCapabilities(m["params"])
	}
	ch := make(chan []byte, 1)
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return errorResponse(origID, -32603, "服务已停止"), 200
	}
	id := b.newIDLocked()
	b.waiters[id] = &waiter{ch: ch, origID: origID, method: method, minimal: minimal}
	b.mu.Unlock()
	m["id"] = mustJSON(id)
	b.send(mustJSON(m))
	select {
	case resp := <-ch:
		return resp, 200
	case <-ctx.Done():
		// 等待者留着：响应到了还要据此刷新快照（比如压缩途中关了页面），通道有缓冲，不会阻塞读循环。
		return nil, 0
	}
}

// resolve 把一个服务端请求标记为已回答，广播给所有标签页。
func (b *bridge) resolve(id string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for i, r := range b.requests {
		if r.id == id {
			b.requests = append(b.requests[:i], b.requests[i+1:]...)
			b.broadcastLocked("resolved", mustJSON(map[string]string{"id": id}))
			return
		}
	}
}

func (b *bridge) currentSessionPath() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.sessionPath
}

// subscribe 登记一个 SSE 连接，返回连上后先要发的消息：能从环形缓冲补齐就补发，否则发一份快照。
func (b *bridge) subscribe(lastID int64, hasLast bool) (*subscriber, []sseMsg) {
	b.mu.Lock()
	defer b.mu.Unlock()
	sub := &subscriber{ch: make(chan sseMsg, subscriberBuffer)}
	if b.closed {
		close(sub.ch)
		return sub, nil
	}
	b.subs[sub] = struct{}{}
	if hasLast {
		if missed, ok := b.missedLocked(lastID); ok {
			return sub, missed
		}
	}
	return sub, []sseMsg{b.snapshotLocked()}
}

// missedLocked 取出 lastID 之后的消息。缺的已经不在缓冲里、或者中间发过快照时返回 false，改发新快照。
func (b *bridge) missedLocked(lastID int64) ([]sseMsg, bool) {
	if lastID > b.seq || lastID < 0 {
		return nil, false
	}
	if lastID == b.seq {
		return nil, true
	}
	if len(b.ring) == 0 || b.ring[0].seq > lastID+1 {
		return nil, false
	}
	var out []sseMsg
	for _, m := range b.ring {
		if m.seq <= lastID {
			continue
		}
		if m.snapshot {
			return nil, false
		}
		out = append(out, m)
	}
	return out, true
}

func (b *bridge) unsubscribe(sub *subscriber) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.subs[sub]; ok {
		delete(b.subs, sub)
		close(sub.ch)
	}
}

// closeSubscribers 断开所有 SSE 连接。HTTP 服务关闭前调用，否则 Shutdown 要一直等这些长连接。
func (b *bridge) closeSubscribers() {
	b.mu.Lock()
	defer b.mu.Unlock()
	for sub := range b.subs {
		close(sub.ch)
	}
	b.subs = map[*subscriber]struct{}{}
}

func (b *bridge) snapshotLocked() sseMsg {
	reqs := make([]json.RawMessage, len(b.requests))
	for i, r := range b.requests {
		reqs[i] = r.line
	}
	live := b.live
	if live == nil {
		live = []json.RawMessage{}
	}
	data := mustJSON(map[string]any{
		"seq": b.seq, "sessionPath": b.sessionPath, "info": b.info, "live": live, "queue": b.queue, "requests": reqs,
	})
	// 历史来自单行 RPC 响应，发布后只读；与快照元数据分开发送，避免持锁重新编码。
	return sseMsg{seq: b.seq, event: "snapshot", data: data, history: b.history, snapshot: true}
}

func (b *bridge) broadcastSnapshotLocked() {
	b.seq++
	m := b.snapshotLocked()
	b.ring = appendRing(b.ring, sseMsg{seq: m.seq, event: m.event, snapshot: true})
	b.fanoutLocked(m)
}

func (b *bridge) broadcastLocked(event string, data []byte) {
	b.seq++
	m := sseMsg{seq: b.seq, event: event, data: append(json.RawMessage(nil), data...)}
	b.ring = appendRing(b.ring, m)
	b.fanoutLocked(m)
}

func (b *bridge) fanoutLocked(m sseMsg) {
	for sub := range b.subs {
		select {
		case sub.ch <- m:
		default:
			b.log.Warn("SSE 连接跟不上，已断开等它重连")
			delete(b.subs, sub)
			close(sub.ch)
		}
	}
}

func appendRing(ring []sseMsg, m sseMsg) []sseMsg {
	ring = append(ring, m)
	if len(ring) > ringSize {
		ring = append(ring[:0:0], ring[len(ring)-ringSize:]...)
	}
	return ring
}

// withID 把响应里的 id 换回浏览器原来的值。
func withID(line []byte, id json.RawMessage) []byte {
	var m map[string]json.RawMessage
	if json.Unmarshal(line, &m) != nil {
		return line
	}
	m["id"] = id
	return mustJSON(m)
}

// withCapabilities 把 initialize 的 capabilities 换成 bridge 的声明：能力属于整个页面服务，
// 不能让某个标签页把它关掉，导致其他标签页收不到表单。
func withCapabilities(params json.RawMessage) json.RawMessage {
	var m map[string]json.RawMessage
	if json.Unmarshal(params, &m) != nil || m == nil {
		m = map[string]json.RawMessage{}
	}
	m["capabilities"] = capabilities
	return mustJSON(m)
}

func isError(e json.RawMessage) bool {
	s := strings.TrimSpace(string(e))
	return s != "" && s != "null"
}

func errorResponse(id json.RawMessage, code int, msg string) []byte {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	return mustJSON(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": code, "message": msg}})
}

// mustJSON 编码本包自己构造的值，不会失败；不转义 < > &，和 rpc 包的输出一致。
func mustJSON(v any) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		panic(err)
	}
	return bytes.TrimRight(buf.Bytes(), "\n")
}
