package webui

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"
)

// fakeRPC 是 JSON-RPC 服务端的替身：按方法给出固定结果，并能主动推送通知和服务端请求。只用于测试。
type fakeRPC struct {
	t      *testing.T
	out    *io.PipeWriter // 写给 bridge（服务端的输出）
	in     *io.PipeReader // 读 bridge 写来的请求
	wmu    sync.Mutex
	mu     sync.Mutex
	got    []map[string]any // 收到的全部消息
	path   string           // 恢复、导航与查询当前会话时返回的路径和历史
	events []any
}

func (f *fakeRPC) write(v any) {
	f.wmu.Lock()
	defer f.wmu.Unlock()
	b, _ := json.Marshal(v)
	f.out.Write(append(b, '\n'))
}

func (f *fakeRPC) notify(method string, params any) {
	f.write(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
}

func (f *fakeRPC) received() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]any(nil), f.got...)
}

func (f *fakeRPC) serve() {
	sc := bufio.NewScanner(f.in)
	sc.Buffer(nil, 64<<20)
	for sc.Scan() {
		var m map[string]any
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			f.t.Errorf("bridge 写来的不是 JSON: %q", sc.Text())
			continue
		}
		f.mu.Lock()
		f.got = append(f.got, m)
		path, events := f.path, f.events
		f.mu.Unlock()
		method, _ := m["method"].(string)
		if method == "" || m["id"] == nil {
			continue
		}
		var result any = map[string]any{}
		switch method {
		case "initialize":
			result = map[string]any{"model": "p/m", "available": true}
		case "session/current", "session/resume", "session/navigate":
			if events == nil {
				events = []any{}
			}
			result = map[string]any{"id": "s1", "path": path, "turns": 0, "events": events, "notice": "切换提示"}
		case "echo":
			result = m["params"]
		}
		f.write(map[string]any{"jsonrpc": "2.0", "id": m["id"], "result": result})
	}
}

type testEnv struct {
	t      *testing.T
	srv    *Server
	rpc    *fakeRPC
	base   string // http://127.0.0.1:port
	cookie *http.Cookie
	cancel context.CancelFunc
}

func newTestEnv(t *testing.T, opts Options) *testEnv {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	toR, toW := io.Pipe()
	fromR, fromW := io.Pipe()
	f := &fakeRPC{t: t, out: fromW, in: toR}
	go f.serve()
	if opts.Token == "" {
		opts.Token = "tok"
	}
	srv, err := New(ln, toW, fromR, opts)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { srv.Serve(ctx); close(done) }()
	t.Cleanup(func() {
		cancel()
		<-done
		toW.Close()
		fromW.Close()
	})
	e := &testEnv{t: t, srv: srv, rpc: f, base: "http://" + ln.Addr().String(), cancel: cancel,
		cookie: &http.Cookie{Name: cookieName, Value: opts.Token}}
	e.waitReady()
	return e
}

// waitReady 等 bridge 拿到初始状态（启动时的 initialize 与 session/current 都已应答）。
func (e *testEnv) waitReady() {
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		n := 0
		for _, m := range e.rpc.received() {
			if m["method"] == "session/current" {
				n++
			}
		}
		if n > 0 {
			time.Sleep(20 * time.Millisecond) // 响应在读循环里处理，给它一点时间
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	e.t.Fatal("bridge 没有发出初始请求")
}

func (e *testEnv) do(req *http.Request) *http.Response {
	e.t.Helper()
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := c.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	return resp
}

func (e *testEnv) get(path string, auth bool) *http.Response {
	req, _ := http.NewRequest("GET", e.base+path, nil)
	if auth {
		req.AddCookie(e.cookie)
	}
	return e.do(req)
}

// post 发一条 JSON-RPC 消息，带上合法的 Cookie、Origin 与 X-Sprout；mut 可以改掉其中某项。
func (e *testEnv) post(body string, mut func(*http.Request)) *http.Response {
	req, _ := http.NewRequest("POST", e.base+"/api/rpc", strings.NewReader(body))
	req.AddCookie(e.cookie)
	req.Header.Set("Origin", e.base)
	req.Header.Set("X-Sprout", "1")
	req.Header.Set("Content-Type", "application/json")
	if mut != nil {
		mut(req)
	}
	return e.do(req)
}

func readBody(t *testing.T, resp *http.Response) string {
	t.Helper()
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return string(b)
}

type sseEvent struct {
	id, event, data string
}

// sseStream 读一条 SSE 连接。
type sseStream struct {
	t    *testing.T
	resp *http.Response
	ch   chan sseEvent
}

func (e *testEnv) events(lastID string) *sseStream {
	e.t.Helper()
	req, _ := http.NewRequest("GET", e.base+"/api/events", nil)
	req.AddCookie(e.cookie)
	if lastID != "" {
		req.Header.Set("Last-Event-ID", lastID)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	if resp.StatusCode != 200 {
		e.t.Fatalf("SSE 状态 %d: %s", resp.StatusCode, readBody(e.t, resp))
	}
	s := &sseStream{t: e.t, resp: resp, ch: make(chan sseEvent, 100)}
	go func() {
		defer close(s.ch)
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(nil, 64<<20)
		var cur sseEvent
		for sc.Scan() {
			line := sc.Text()
			switch {
			case line == "":
				s.ch <- cur
				cur = sseEvent{}
			case strings.HasPrefix(line, "id: "):
				cur.id = line[4:]
			case strings.HasPrefix(line, "event: "):
				cur.event = line[7:]
			case strings.HasPrefix(line, "data: "):
				cur.data = line[6:]
			}
		}
	}()
	e.t.Cleanup(func() { resp.Body.Close() })
	return s
}

func (s *sseStream) next() sseEvent {
	s.t.Helper()
	select {
	case ev, ok := <-s.ch:
		if !ok {
			s.t.Fatal("SSE 连接断开")
		}
		return ev
	case <-time.After(5 * time.Second):
		s.t.Fatal("等待 SSE 消息超时")
		return sseEvent{}
	}
}

// nextOf 跳过心跳与 info，返回下一条指定类型的消息。
func (s *sseStream) nextOf(event string) sseEvent {
	s.t.Helper()
	for {
		ev := s.next()
		if ev.event == event {
			return ev
		}
	}
}

func decode(t *testing.T, s string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatalf("不是 JSON: %q", s)
	}
	return m
}

func TestAuthFlow(t *testing.T) {
	e := newTestEnv(t, Options{})
	if r := e.get("/api/events", false); r.StatusCode != http.StatusUnauthorized {
		t.Errorf("没有 Cookie 应 401，得到 %d", r.StatusCode)
	}
	if r := e.get("/auth?token=wrong", false); r.StatusCode != http.StatusForbidden {
		t.Errorf("令牌不对应 403，得到 %d", r.StatusCode)
	}
	r := e.get("/auth?token=tok", false)
	if r.StatusCode != http.StatusSeeOther || r.Header.Get("Location") != "/" {
		t.Fatalf("令牌正确应 303 到 /，得到 %d %s", r.StatusCode, r.Header.Get("Location"))
	}
	var c *http.Cookie
	for _, ck := range r.Cookies() {
		if ck.Name == cookieName {
			c = ck
		}
	}
	if c == nil || c.Value != "tok" || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode {
		t.Fatalf("Cookie 不对: %+v", c)
	}
	if !strings.Contains(e.srv.AuthURL(), "/auth?token=tok") || !e.srv.Loopback() {
		t.Errorf("AuthURL = %s", e.srv.AuthURL())
	}
	// 错误的 Cookie 同样不行。
	req, _ := http.NewRequest("GET", e.base+"/api/events", nil)
	req.AddCookie(&http.Cookie{Name: cookieName, Value: "tok2"})
	if r := e.do(req); r.StatusCode != http.StatusUnauthorized {
		t.Errorf("Cookie 值不对应 401，得到 %d", r.StatusCode)
	}
}

func TestLANAuth(t *testing.T) {
	ln, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	s, err := New(ln, io.Discard, strings.NewReader(""), Options{Token: "tok", AllowOrigins: []string{"http://dev.test:5173"}})
	if err != nil {
		t.Fatal(err)
	}
	if s.Loopback() || !strings.HasPrefix(s.AuthURL(), "http://127.0.0.1:") {
		t.Fatal("通配监听时浏览器应打开本机地址")
	}
	for _, link := range s.LANAuthURLs() {
		u, err := url.Parse(link)
		if err != nil || !net.ParseIP(u.Hostname()).IsPrivate() || !s.hosts[u.Host] || u.Query().Get("token") != "tok" {
			t.Fatal("局域网登录链接必须指向白名单内的私网 IP 并携带令牌")
		}
	}
	// 不依赖测试机实际拥有私网网卡，也不在通配端口上提供服务。
	const host = "192.168.1.10:3939"
	s.hosts[host] = true
	for _, tc := range []struct {
		peer, path string
		want       int
	}{
		{"192.168.1.20:1234", "/api/events", http.StatusUnauthorized},
		{"192.168.1.20:1234", "/auth?token=wrong", http.StatusForbidden},
		{"192.168.1.20:1234", "/auth?token=tok", http.StatusSeeOther},
		{"127.0.0.1:1234", "/auth?token=tok", http.StatusSeeOther},
		{"[fd00::2]:1234", "/auth?token=tok", http.StatusSeeOther},
		{"203.0.113.10:1234", "/auth?token=tok", http.StatusForbidden},
		{"[2001:db8::1]:1234", "/auth?token=tok", http.StatusForbidden},
	} {
		r := httptest.NewRequest("GET", "http://"+host+tc.path, nil)
		r.RemoteAddr = tc.peer
		r.Header.Set("X-Forwarded-For", "127.0.0.1")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != tc.want || (w.Header().Get("Set-Cookie") != "") != (tc.want == http.StatusSeeOther) {
			t.Errorf("%s %s：应返回 %d 且仅登录成功时设置 Cookie，得到 %d", tc.peer, r.URL.Path, tc.want, w.Code)
		}
	}
}

// DNS 重绑定：Host 不是本服务的地址时一律拒绝，连静态页也不给。
func TestHostCheck(t *testing.T) {
	e := newTestEnv(t, Options{AllowOrigins: []string{"http://localhost:5173"}})
	for host, want := range map[string]int{
		"evil.test":      http.StatusMisdirectedRequest,
		"evil.test:80":   http.StatusMisdirectedRequest,
		"localhost:5173": http.StatusOK, // allowOrigins 的主机也放行（经 Vite 代理过来的请求）
	} {
		req, _ := http.NewRequest("GET", e.base+"/", nil)
		req.Host = host
		if r := e.do(req); r.StatusCode != want {
			t.Errorf("Host %s 应得到 %d，实际 %d", host, want, r.StatusCode)
		}
	}
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(e.base, "http://"))
	req, _ := http.NewRequest("GET", e.base+"/", nil)
	req.Host = "localhost:" + port
	if r := e.do(req); r.StatusCode != http.StatusOK {
		t.Errorf("localhost 写法应放行，得到 %d", r.StatusCode)
	}
}

// 跨站调用防护：Origin、X-Sprout、Content-Type 少一样都拒绝。
func TestRPCRequiresSameOrigin(t *testing.T) {
	e := newTestEnv(t, Options{AllowOrigins: []string{"http://localhost:5173"}})
	body := `{"jsonrpc":"2.0","id":1,"method":"echo","params":{"a":1}}`
	cases := map[string]func(*http.Request){
		"缺 Origin":   func(r *http.Request) { r.Header.Del("Origin") },
		"别的 Origin":  func(r *http.Request) { r.Header.Set("Origin", "http://evil.test") },
		"缺 X-Sprout": func(r *http.Request) { r.Header.Del("X-Sprout") },
		"不是 JSON":    func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") },
		"没有 Cookie":  func(r *http.Request) { r.Header.Del("Cookie") },
	}
	for name, mut := range cases {
		if r := e.post(body, mut); r.StatusCode < 400 {
			t.Errorf("%s 应被拒绝，得到 %d", name, r.StatusCode)
		}
	}
	if r := e.post(body, func(r *http.Request) { r.Header.Set("Origin", "http://localhost:5173") }); r.StatusCode != 200 {
		t.Errorf("allowOrigins 里的来源应放行，得到 %d", r.StatusCode)
	}
	if r := e.post(body, nil); r.StatusCode != 200 {
		t.Errorf("同源请求应放行，得到 %d", r.StatusCode)
	}
	big := `{"jsonrpc":"2.0","id":1,"method":"echo","params":"` + strings.Repeat("a", maxRPCBody) + `"}`
	if r := e.post(big, nil); r.StatusCode != http.StatusRequestEntityTooLarge {
		t.Errorf("超大请求体应 413，得到 %d", r.StatusCode)
	}
}

// 多个标签页各自从 1 编号：bridge 改写 id 后各自拿回自己的响应。
func TestRPCConcurrentRequestsKeepTheirIDs(t *testing.T) {
	e := newTestEnv(t, Options{})
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			body := `{"jsonrpc":"2.0","id":1,"method":"echo","params":{"n":` + string(rune('0'+i%10)) + `}}`
			m := decode(t, readBody(t, e.post(body, nil)))
			if m["id"] != float64(1) {
				t.Errorf("id 应改回 1: %v", m)
			}
			if r, _ := m["result"].(map[string]any); r["n"] != float64(i%10) {
				t.Errorf("拿到了别人的响应: %v", m)
			}
		}()
	}
	wg.Wait()
	for _, m := range e.rpc.received() {
		if id, _ := m["id"].(string); m["method"] == "echo" && !strings.HasPrefix(id, "web-") {
			t.Errorf("写给服务端的 id 应改写成 web-N: %v", m)
		}
	}
}

// shutdown 不能由页面触发；initialize 的能力声明被改写成 bridge 的。
func TestRPCRewritesInitializeAndBlocksShutdown(t *testing.T) {
	e := newTestEnv(t, Options{})
	if m := decode(t, readBody(t, e.post(`{"jsonrpc":"2.0","id":7,"method":"shutdown"}`, nil))); m["error"] == nil {
		t.Errorf("shutdown 应被拒绝: %v", m)
	}
	readBody(t, e.post(`{"jsonrpc":"2.0","id":8,"method":"initialize","params":{"capabilities":{"elicitation":false}}}`, nil))
	var caps map[string]any
	for _, m := range e.rpc.received() {
		if m["method"] == "initialize" {
			p, _ := m["params"].(map[string]any)
			caps, _ = p["capabilities"].(map[string]any)
		}
	}
	if caps["elicitation"] != true || caps["sampling"] != true {
		t.Errorf("能力应改写成都支持: %v", caps)
	}
	for _, m := range e.rpc.received() {
		if m["method"] == "shutdown" {
			t.Error("shutdown 不该转给服务端")
		}
	}
}

// 连上 SSE 先收到快照；之后服务端的通知原样转发；一轮里的增量在完成后从快照里去掉。
func TestEventsSnapshotThenLive(t *testing.T) {
	e := newTestEnv(t, Options{})
	e.rpc.mu.Lock()
	e.rpc.events = []any{map[string]any{"kind": "turn.started", "prompt": "旧问题"}}
	e.rpc.mu.Unlock()
	// 让 bridge 重新取一次历史（像一轮结束时那样）。
	e.rpc.notify("event", map[string]any{"turn": 1, "kind": "turn.finished", "reason": "stop"})
	time.Sleep(100 * time.Millisecond)

	s := e.events("")
	snap := decode(t, s.nextOf("snapshot").data)
	if hist, _ := snap["history"].([]any); len(hist) != 1 {
		t.Fatalf("快照里应有历史: %v", snap)
	}
	if info, _ := snap["info"].(map[string]any); info["model"] != "p/m" {
		t.Errorf("快照里应有 info: %v", snap["info"])
	}

	e.rpc.notify("event", map[string]any{"turn": 2, "kind": "turn.started", "prompt": "新问题"})
	e.rpc.notify("event", map[string]any{"turn": 2, "kind": "message.delta", "text": "半"})
	e.rpc.notify("event", map[string]any{"turn": 2, "kind": "message.completed", "content": "半句"})
	got := decode(t, s.nextOf("rpc").data)
	if p, _ := got["params"].(map[string]any); got["method"] != "event" || p["kind"] != "turn.started" {
		t.Errorf("实时消息应原样转发: %v", got)
	}
	s.nextOf("rpc")
	s.nextOf("rpc")

	// 另一个标签页这时连上：快照里有这一轮的事件，但没有已经完成的那次调用的增量。
	s2 := e.events("")
	snap2 := decode(t, s2.nextOf("snapshot").data)
	live, _ := snap2["live"].([]any)
	var kinds []string
	for _, ev := range live {
		kinds = append(kinds, ev.(map[string]any)["kind"].(string))
	}
	if strings.Join(kinds, ",") != "turn.started,message.completed" {
		t.Errorf("live = %v", kinds)
	}
}

// 断线重连带 Last-Event-ID：缺的还在缓冲里就只补发缺的，不重发快照。
func TestEventsResumeWithLastEventID(t *testing.T) {
	e := newTestEnv(t, Options{})
	s := e.events("")
	snap := s.nextOf("snapshot")
	s.resp.Body.Close()

	e.rpc.notify("notice", map[string]any{"message": "一"})
	e.rpc.notify("notice", map[string]any{"message": "二"})
	time.Sleep(100 * time.Millisecond)

	s2 := e.events(snap.id)
	first := s2.next()
	if first.event != "rpc" || !strings.Contains(first.data, "一") {
		t.Fatalf("应先补发缺的第一条: %+v", first)
	}
	if second := s2.next(); !strings.Contains(second.data, "二") {
		t.Errorf("第二条 = %+v", second)
	}
	// 太旧的 id（或者不认识的）就重发快照。
	s3 := e.events("999999")
	if ev := s3.next(); ev.event != "snapshot" {
		t.Errorf("不认识的 Last-Event-ID 应重发快照: %+v", ev)
	}
}

// 服务端请求广播给所有标签页，一个标签页回答后转给服务端，其他标签页收到 resolved。
func TestServerRequestAnsweredOnce(t *testing.T) {
	e := newTestEnv(t, Options{})
	a, b := e.events(""), e.events("")
	a.nextOf("snapshot")
	b.nextOf("snapshot")
	e.rpc.write(map[string]any{"jsonrpc": "2.0", "id": "srv-1", "method": "mcp/elicit", "params": map[string]any{"server": "fs"}})
	if m := decode(t, a.nextOf("rpc").data); m["method"] != "mcp/elicit" {
		t.Fatalf("标签页应收到服务端请求: %v", m)
	}
	b.nextOf("rpc")

	// 这时新连上的标签页从快照里也能看到它。
	c := e.events("")
	if snap := decode(t, c.nextOf("snapshot").data); len(snap["requests"].([]any)) != 1 {
		t.Errorf("快照里应有待回答的请求: %v", snap["requests"])
	}

	if r := e.post(`{"jsonrpc":"2.0","id":"srv-1","result":{"action":"accept","values":{}}}`, nil); r.StatusCode != http.StatusAccepted {
		t.Fatalf("回答应返回 202，得到 %d", r.StatusCode)
	}
	if m := decode(t, b.nextOf("resolved").data); m["id"] != "srv-1" {
		t.Errorf("resolved = %v", m)
	}
	time.Sleep(50 * time.Millisecond)
	var answered bool
	for _, m := range e.rpc.received() {
		answered = answered || (m["id"] == "srv-1" && m["result"] != nil)
	}
	if !answered {
		t.Error("回答应转给服务端")
	}
}

func TestSnapshotHistorySlots(t *testing.T) {
	cache := &historyCache{}
	send := func(cache *historyCache, text string) map[string]any {
		t.Helper()
		w := httptest.NewRecorder()
		m := sseMsg{seq: 3, event: "snapshot", snapshot: true, data: mustJSON(map[string]int{"seq": 3}),
			history: mustJSON([]string{text})}
		if err := writeSSE(w, m, cache); err != nil {
			t.Fatal(err)
		}
		_, data, _ := strings.Cut(w.Body.String(), "data: ")
		return decode(t, data)
	}
	text := strings.Repeat("测试\n", 12000)
	first := send(cache, text)
	if first["historySlot"] != float64(0) || first["history"].([]any)[0] != text {
		t.Fatal("首次快照缺少完整历史或槽号")
	}
	if again := send(cache, text); again["historySlot"] != float64(0) || again["history"] != nil || again["seq"] != float64(3) {
		t.Fatal("命中应只引用槽位，保留本次快照元数据")
	}
	for _, suffix := range []string{"A", "B", "C", "D"} {
		if changed := send(cache, text+suffix); changed["history"] == nil {
			t.Fatal("历史改变时不能复用旧内容")
		}
	}
	if send(cache, text)["history"] == nil || send(&historyCache{}, text)["history"] == nil {
		t.Fatal("槽位被覆盖或重新连接后必须重发历史")
	}
	if full := send(nil, text); full["historySlot"] != nil || full["history"] == nil {
		t.Fatal("普通 SSE 客户端应收到完整历史")
	}
}

// 会话切换类的方法成功后，所有标签页收到新快照。
func TestResetMethodBroadcastsSnapshot(t *testing.T) {
	e := newTestEnv(t, Options{})
	s := e.events("")
	s.nextOf("snapshot")
	e.rpc.mu.Lock()
	e.rpc.path = "restored.jsonl"
	e.rpc.events = []any{map[string]any{"kind": "turn.started", "prompt": "恢复的会话"}}
	e.rpc.mu.Unlock()
	resp := e.post(`{"jsonrpc":"2.0","id":1,"method":"session/resume","params":{"selector":"1"}}`, func(r *http.Request) {
		r.Header.Set("Prefer", "return=minimal")
	})
	msg := decode(t, readBody(t, resp))
	if msg["id"] != float64(1) || mustString(msg["result"]) != `{"notice":"切换提示"}` {
		t.Fatalf("精简响应应保留请求 id 和提示，不重复发送历史: %v", msg)
	}
	snap := decode(t, s.nextOf("snapshot").data)
	if snap["sessionPath"] != "restored.jsonl" {
		t.Fatalf("新快照会话路径错误: %v", snap["sessionPath"])
	}
	if hist := snap["history"].([]any); len(hist) != 1 || !strings.Contains(mustString(hist[0]), "恢复的会话") {
		t.Errorf("新快照里应是恢复的会话: %v", snap["history"])
	}
	e.rpc.mu.Lock()
	e.rpc.events = []any{map[string]any{"kind": "turn.started", "prompt": "分支"}}
	e.rpc.mu.Unlock()
	full := readBody(t, e.post(`{"jsonrpc":"2.0","id":2,"method":"session/navigate","params":{"turn":1}}`, nil))
	if !strings.Contains(full, "分支") {
		t.Fatalf("默认响应应保留完整历史: %s", full)
	}
	branch := decode(t, s.nextOf("snapshot").data)
	if branch["sessionPath"] != "restored.jsonl" || !strings.Contains(mustString(branch["history"]), "分支") {
		t.Fatalf("分支快照内容错误: %v", branch)
	}
	readBody(t, e.post(`{"jsonrpc":"2.0","id":3,"method":"session/new"}`, nil))
	empty := decode(t, s.nextOf("snapshot").data)
	if empty["sessionPath"] != "" || len(empty["history"].([]any)) != 0 {
		t.Fatalf("新会话仍有旧内容: %v", empty)
	}
	reads := 0
	for _, m := range e.rpc.received() {
		if m["method"] == "session/current" {
			reads++
		}
	}
	if reads != 1 {
		t.Errorf("除了启动时不应重新读取历史，实际读取 %d 次", reads)
	}
}

func mustString(v any) string { b, _ := json.Marshal(v); return string(b) }

// /api/files 只读当前会话 .images 目录里的图片。
func TestFilesAreConfinedToSessionImages(t *testing.T) {
	root := t.TempDir()
	sessions := filepath.Join(root, "sessions")
	group := filepath.Join(sessions, "--proj--")
	images := filepath.Join(group, "s1.images")
	if err := os.MkdirAll(images, 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(images, "a.png"), []byte("\x89PNG\r\n\x1a\nfake"), 0o600)
	os.WriteFile(filepath.Join(images, "a.txt"), []byte("text"), 0o600)
	os.WriteFile(filepath.Join(group, "x.png"), []byte("png"), 0o600)
	os.WriteFile(filepath.Join(root, "secret.png"), []byte("secret"), 0o600)

	e := newTestEnv(t, Options{SessionsDir: sessions})
	e.rpc.mu.Lock()
	e.rpc.path = filepath.Join(group, "s1.jsonl")
	e.rpc.mu.Unlock()
	e.rpc.notify("event", map[string]any{"turn": 1, "kind": "turn.finished", "reason": "stop"})
	time.Sleep(100 * time.Millisecond)

	r := e.get("/api/files/s1.images/a.png", true)
	if body := readBody(t, r); r.StatusCode != 200 || r.Header.Get("Content-Type") != "image/png" || !strings.HasSuffix(body, "fake") {
		t.Errorf("合法图片应能读到: %d %s", r.StatusCode, r.Header.Get("Content-Type"))
	}
	for _, p := range []string{
		"s1.images/a.txt",               // 不是图片
		"x.png",                         // 不在 .images 目录里
		"s1.images/../../../secret.png", // 跳出会话目录
		url.PathEscape("..") + "/" + url.PathEscape("..") + "/secret.png",
		"s1.images/missing.png",
	} {
		// 带 .. 的路径会被路由先清理并重定向（307），也算没给出文件。
		if r := e.get("/api/files/"+p, true); r.StatusCode != http.StatusNotFound && r.StatusCode != http.StatusTemporaryRedirect {
			t.Errorf("%s 不该给出文件，得到 %d", p, r.StatusCode)
		}
	}
	// 路由之外的检查同样要挡住 ..（将来别的调用方不经过路由清理）。
	for _, p := range []string{"../../secret.png", "s1.images/../../../secret.png", "/abs/a.png", `s1.images.png`} {
		if _, ok := e.srv.resolveImage(p); ok {
			t.Errorf("resolveImage(%q) 应拒绝", p)
		}
	}
	if r := e.get("/api/files/s1.images/a.png", false); r.StatusCode != http.StatusUnauthorized {
		t.Errorf("没有 Cookie 应 401，得到 %d", r.StatusCode)
	}
}

// 仓库里提交的占位页一定嵌进了程序：没构建前端时 sprout web 靠它说明情况。
func TestEmbeddedPlaceholder(t *testing.T) {
	b, err := embedded.ReadFile("dist/" + placeholderFile)
	if err != nil || !strings.Contains(string(b), "没有带 WebUI 前端") {
		t.Fatalf("占位页没有嵌入: %v", err)
	}
}

// 没构建前端时给占位页；构建过就给 index.html；/api 下写错的地址不被单页回退吞掉。
// 用固定的文件表而不是嵌入的产物：本地构建过前端时嵌入的是真正的 index.html。
func TestStatic(t *testing.T) {
	placeholder, _ := embedded.ReadFile("dist/" + placeholderFile)
	e := newTestEnv(t, Options{Dist: fstest.MapFS{placeholderFile: {Data: placeholder}}})
	for _, p := range []string{"/", "/some/route"} {
		r := e.get(p, false)
		if body := readBody(t, r); r.StatusCode != 200 || !strings.Contains(body, "没有带 WebUI 前端") {
			t.Errorf("%s 应返回占位页: %d", p, r.StatusCode)
		}
	}
	if r := e.get("/api/nope", true); r.StatusCode != http.StatusNotFound || !strings.Contains(r.Header.Get("Content-Type"), "json") {
		t.Errorf("/api 下不存在的地址应返回 JSON 404: %d %s", r.StatusCode, r.Header.Get("Content-Type"))
	}

	dist := fstest.MapFS{
		"index.html":      {Data: []byte("<html>app</html>")},
		"assets/app-1.js": {Data: []byte("console.log(1)")},
		"sprout.svg":      {Data: []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`)},
		"favicon.svg":     {Data: []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`)},
	}
	e2 := newTestEnv(t, Options{Dist: dist})
	for _, name := range []string{"sprout.svg", "favicon.svg"} {
		r := e2.get("/"+name, false)
		if body := readBody(t, r); body != string(dist[name].Data) || r.Header.Get("Content-Type") != "image/svg+xml" {
			t.Errorf("%s 应以 image/svg+xml 返回原图，实际为 %s", name, r.Header.Get("Content-Type"))
		}
	}
	if body := readBody(t, e2.get("/route", false)); body != "<html>app</html>" {
		t.Errorf("单页回退应返回 index.html: %q", body)
	}
	r := e2.get("/assets/app-1.js", false)
	if readBody(t, r); !strings.Contains(r.Header.Get("Cache-Control"), "immutable") {
		t.Errorf("带哈希的资源应长期缓存: %s", r.Header.Get("Cache-Control"))
	}
	if h := r.Header.Get("X-Frame-Options"); h != "DENY" || !strings.Contains(r.Header.Get("Content-Security-Policy"), "frame-ancestors 'none'") {
		t.Errorf("安全响应头缺失: %v", r.Header)
	}
}

// 服务端的流结束时，等着的请求拿到错误而不是一直挂着。
func TestBridgeShutdownFailsWaiters(t *testing.T) {
	var buf bytes.Buffer
	b := newBridge(&buf, nil)
	r, w := io.Pipe()
	go b.run(r)
	done := make(chan []byte, 1)
	go func() {
		resp, _ := b.forward(context.Background(), []byte(`{"jsonrpc":"2.0","id":3,"method":"turn/start"}`), false, true)
		done <- resp
	}()
	time.Sleep(50 * time.Millisecond)
	w.Close()
	select {
	case resp := <-done:
		if m := decode(t, string(resp)); m["id"] != float64(3) || m["error"] == nil {
			t.Errorf("应返回带原 id 的错误: %s", resp)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("服务端停止后请求一直挂着")
	}
}

func TestBackgroundRequestSurvivesParentTurn(t *testing.T) {
	e := newTestEnv(t, Options{})
	a := e.events("")
	a.nextOf("snapshot")
	e.rpc.write(map[string]any{"jsonrpc": "2.0", "id": "srv-child", "method": "mcp/elicit", "params": map[string]any{}})
	a.nextOf("rpc")
	e.rpc.notify("event", map[string]any{"turn": 1, "kind": "turn.finished", "reason": "stop"})
	a.nextOf("rpc")
	b := e.events("")
	if snap := decode(t, b.nextOf("snapshot").data); len(snap["requests"].([]any)) != 1 {
		t.Fatal("主轮结束误关子代理请求")
	}
	e.rpc.notify("request/cancelled", map[string]string{"id": "srv-child"})
	if m := decode(t, b.nextOf("resolved").data); m["id"] != "srv-child" {
		t.Fatal(m)
	}
}

func TestRemoteBrowserCannotOpenNativePicker(t *testing.T) {
	e := newTestEnv(t, Options{})
	for _, peer := range []string{"192.168.1.41:1234", "[::1]:1234", "127.0.0.1:1234"} {
		req := httptest.NewRequest("POST", e.base+"/api/rpc", strings.NewReader(`{"jsonrpc":"2.0","id":42,"method":"workspace/pick"}`))
		req.RemoteAddr = peer
		req.AddCookie(e.cookie)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Sprout", "1")
		req.Header.Set("Origin", e.base)
		req.Header.Set("X-Forwarded-For", "127.0.0.1")
		w := httptest.NewRecorder()
		e.srv.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatal(w.Code, w.Body.String())
		}
		r := decode(t, w.Body.String())["result"].(map[string]any)
		if (r["supported"] == false) != strings.HasPrefix(peer, "192.") {
			t.Fatal(peer, r)
		}
	}
	count := 0
	for _, m := range e.rpc.received() {
		if m["method"] == "workspace/pick" {
			count++
		}
	}
	if count != 2 {
		t.Fatalf("转发了 %d 次原生选择请求", count)
	}
}
