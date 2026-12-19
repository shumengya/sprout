// Package webui 实现 sprout web：在本机起一个 HTTP 服务，浏览器通过它说 sprout serve 的 JSON-RPC。
//
// 本包只依赖标准库：业务全部在 JSON-RPC 服务端（docs/rpc.md），这里只有鉴权、来源检查、
// 消息转发与广播（bridge）、SSE 和静态文件。设计见 docs/m4-webui.md。
package webui

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

// cookieName 是登录后种下的 Cookie，值就是启动时生成的令牌。
const cookieName = "sprout_session"

// maxRPCBody 是 POST /api/rpc 的请求体上限，够放几张图片的 base64。
const maxRPCBody = 32 << 20

// Options 是 WebUI 服务的设置。
type Options struct {
	// AllowOrigins 是额外放行的来源（开发时的 Vite），它们的主机也加进 Host 白名单。
	AllowOrigins []string
	// SessionsDir 是数据目录下的 sessions/，/api/files 只读这下面的会话图片。
	SessionsDir string
	// Token 为空时启动时随机生成。测试用固定值。
	Token string
	// Dist 是前端文件，nil 时用嵌入的构建产物。
	Dist fs.FS
	Log  *slog.Logger
}

// Server 是 WebUI 的 HTTP 服务。
type Server struct {
	opts    Options
	ln      net.Listener
	b       *bridge
	token   string
	hosts   map[string]bool
	lanOnly bool
	lanURLs []string
	origins map[string]bool
	mux     *http.ServeMux
	dist    fs.FS
}

// New 在 ln 上建 WebUI 服务。toRPC / fromRPC 是 JSON-RPC 服务端的输入与输出（按行）。
// 返回后 bridge 已经开始读 fromRPC，并向服务端要了一次初始状态。
func New(ln net.Listener, toRPC io.Writer, fromRPC io.Reader, opts Options) (*Server, error) {
	if opts.Log == nil {
		opts.Log = slog.New(slog.DiscardHandler)
	}
	token := opts.Token
	if token == "" {
		raw := make([]byte, 32)
		if _, err := rand.Read(raw); err != nil {
			return nil, err
		}
		token = base64.RawURLEncoding.EncodeToString(raw)
	}
	dist := opts.Dist
	if dist == nil {
		sub, err := fs.Sub(embedded, "dist")
		if err != nil {
			return nil, err
		}
		dist = sub
	}
	s := &Server{opts: opts, ln: ln, b: newBridge(toRPC, opts.Log), token: token, dist: dist,
		hosts: map[string]bool{}, origins: map[string]bool{}}
	s.initHosts(ln.Addr())
	for _, o := range opts.AllowOrigins {
		u, err := url.Parse(o)
		if err != nil || u.Host == "" {
			return nil, errors.New("allowOrigins 里有不合法的来源：" + o)
		}
		s.origins[u.Scheme+"://"+u.Host] = true
		s.hosts[strings.ToLower(u.Host)] = true
	}

	s.mux = http.NewServeMux()
	s.mux.HandleFunc("GET /auth", s.handleAuth)
	s.mux.Handle("POST /api/rpc", s.requireAuth(s.requireSameOrigin(http.HandlerFunc(s.handleRPC))))
	s.mux.Handle("GET /api/events", s.requireAuth(http.HandlerFunc(s.handleEvents)))
	s.mux.Handle("GET /api/files/{path...}", s.requireAuth(http.HandlerFunc(s.handleFile)))
	s.mux.HandleFunc("GET /", s.handleStatic)

	go s.b.run(fromRPC)
	go s.b.refresh(true)
	return s, nil
}

// AuthURL 是在终端里打印、给浏览器打开的地址，带令牌。监听在所有网卡上时给本机回环地址。
func (s *Server) AuthURL() string {
	host, port, _ := net.SplitHostPort(s.ln.Addr().String())
	if ip := net.ParseIP(host); ip == nil || ip.IsUnspecified() {
		host = "127.0.0.1"
	}
	return s.authURL(net.JoinHostPort(host, port))
}

func (s *Server) authURL(addr string) string {
	return "http://" + addr + "/auth?token=" + url.QueryEscape(s.token)
}

// LANAuthURLs 只包含本机网卡上的私网地址，不能把令牌发往 allowOrigins 里的主机。
func (s *Server) LANAuthURLs() []string { return s.lanURLs }

// Loopback 报告是否只监听回环地址。不是时调用方应警告用户。
func (s *Server) Loopback() bool {
	host, _, _ := net.SplitHostPort(s.ln.Addr().String())
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// Serve 处理请求直到 ctx 取消或服务端的流结束。
func (s *Server) Serve(ctx context.Context) error {
	srv := &http.Server{Handler: s, ReadHeaderTimeout: 10 * time.Second, ErrorLog: slog.NewLogLogger(s.opts.Log.Handler(), slog.LevelWarn)}
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(s.ln) }()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	// SSE 是长连接，不先断开的话 Shutdown 会一直等它们。
	s.b.closeSubscribers()
	sctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := srv.Shutdown(sctx); err != nil {
		srv.Close()
	}
	return nil
}

// ServeHTTP 先加安全响应头、校验 Host，再交给路由。
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("X-Frame-Options", "DENY")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data: blob:; style-src 'self' 'unsafe-inline'; "+
		"connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
	// 通配监听也会绑定公网网卡。只看 TCP 对端，不信任客户端提供的转发头。
	if s.lanOnly {
		peer, err := netip.ParseAddrPort(r.RemoteAddr)
		ip := peer.Addr().Unmap()
		if err != nil || !(ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()) {
			http.Error(w, "仅允许本机和局域网访问", http.StatusForbidden)
			return
		}
	}
	// DNS 重绑定：恶意域名解析到 127.0.0.1 后，浏览器发来的 Host 是那个域名，这里拒掉。
	if !s.hosts[strings.ToLower(r.Host)] {
		http.Error(w, "Host 不在允许范围内", http.StatusMisdirectedRequest)
		return
	}
	s.mux.ServeHTTP(w, r)
}

// handleAuth 校验地址里的令牌，种下 Cookie 后跳回首页，地址栏里不再留着令牌。
func (s *Server) handleAuth(w http.ResponseWriter, r *http.Request) {
	if !s.validToken(r.URL.Query().Get("token")) {
		http.Error(w, "令牌不对：请用启动 sprout web 时终端里打印的地址打开", http.StatusForbidden)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: s.token, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
	s.opts.Log.Info("webui 新的浏览器通过鉴权", "remote", r.RemoteAddr)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) validToken(t string) bool {
	return t != "" && subtle.ConstantTimeCompare([]byte(t), []byte(s.token)) == 1
}

func (s *Server) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(cookieName)
		if err != nil || !s.validToken(c.Value) {
			writeJSONError(w, http.StatusUnauthorized, "未登录：请用启动 sprout web 时终端里打印的地址打开")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// requireSameOrigin 防跨站调用：Origin 必须与 Host 同源（或在 allowOrigins 里），还要带自定义头。
// 跨站请求带自定义头需要预检，而这里从不回 CORS 头，预检必然失败。
func (s *Server) requireSameOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin == "" || (origin != "http://"+r.Host && !s.origins[origin]) {
			writeJSONError(w, http.StatusForbidden, "来源不对，拒绝跨站请求")
			return
		}
		if r.Header.Get("X-Sprout") != "1" {
			writeJSONError(w, http.StatusForbidden, "缺少 X-Sprout 请求头")
			return
		}
		if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			writeJSONError(w, http.StatusUnsupportedMediaType, "请求体必须是 application/json")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleRPC(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRPCBody))
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			writeJSONError(w, http.StatusRequestEntityTooLarge, "请求体超过 32 MB")
			return
		}
		writeJSONError(w, http.StatusBadRequest, "读取请求失败")
		return
	}
	peer, _ := netip.ParseAddrPort(r.RemoteAddr)
	ip := peer.Addr().Unmap()
	local, _ := r.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr)
	onHost := ip.IsLoopback() || (local != nil && ip.IsValid() && ip == local.AddrPort().Addr().Unmap())
	resp, status := s.b.forward(r.Context(), body, r.Header.Get("Prefer") == "return=minimal", onHost)
	switch status {
	case 0: // 浏览器已经断开
		return
	case http.StatusAccepted:
		w.WriteHeader(http.StatusAccepted)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Write(resp)
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	w.Write(mustJSON(map[string]string{"error": msg}))
}

// 通配监听时，Host 白名单和终端里的登录链接来自同一次网卡枚举。
func (s *Server) initHosts(addr net.Addr) {
	host, port, _ := net.SplitHostPort(addr.String())
	add := func(h string) { s.hosts[strings.ToLower(net.JoinHostPort(h, port))] = true }
	for _, h := range []string{"localhost", "127.0.0.1", "::1"} {
		add(h)
	}
	ip := net.ParseIP(host)
	switch {
	case ip != nil && ip.IsUnspecified():
		s.lanOnly = true
		if addrs, err := net.InterfaceAddrs(); err == nil {
			for _, a := range addrs {
				n, ok := a.(*net.IPNet)
				if !ok || !(n.IP.IsPrivate() || n.IP.IsLinkLocalUnicast() || n.IP.IsLoopback()) {
					continue
				}
				add(n.IP.String())
				if n.IP.IsPrivate() {
					s.lanURLs = append(s.lanURLs, s.authURL(net.JoinHostPort(n.IP.String(), port)))
				}
			}
		}
	case host != "":
		add(host)
	}
}
