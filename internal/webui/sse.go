package webui

import (
	"fmt"
	"net/http"
	"strconv"
	"time"
)

// pingInterval 是空闲时发心跳的间隔，防止中间代理或浏览器把空闲的长连接断掉。
const pingInterval = 20 * time.Second

// handleEvents 是 GET /api/events：先发快照或补发缺的消息，之后逐条转发广播。
func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	rc := http.NewResponseController(w)
	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	last, err := strconv.ParseInt(r.Header.Get("Last-Event-ID"), 10, 64)
	sub, initial := s.b.subscribe(last, err == nil)
	defer s.b.unsubscribe(sub)
	for _, m := range initial {
		if writeSSE(w, m) != nil {
			return
		}
	}
	if rc.Flush() != nil {
		return
	}

	ping := time.NewTicker(pingInterval)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case m, ok := <-sub.ch:
			if !ok {
				return
			}
			if writeSSE(w, m) != nil {
				return
			}
		case <-ping.C:
			if _, err := fmt.Fprint(w, "event: ping\ndata: {}\n\n"); err != nil {
				return
			}
		}
		if rc.Flush() != nil {
			return
		}
	}
}

// writeSSE 写一条消息。data 是单行 JSON（编码器会转义字符串里的换行），可以直接放进一个 data 字段。
func writeSSE(w http.ResponseWriter, m sseMsg) error {
	_, err := fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", m.seq, m.event, m.data)
	return err
}
