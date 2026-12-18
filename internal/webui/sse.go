package webui

import (
	"bytes"
	"fmt"
	"io"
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
	var cache *historyCache
	if r.URL.Query().Get("history") == "slots" {
		cache = &historyCache{}
	}
	for _, m := range initial {
		if writeSSE(w, m, cache) != nil {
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
			if writeSSE(w, m, cache) != nil {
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

// 槽位只在当前 SSE 连接内有效。新连接从空槽开始，不依赖其他标签页或断线前的状态。
type historyCache struct {
	slots [4][]byte
	next  int
}

func (c *historyCache) store(history []byte) (slot int, hit bool) {
	for i, h := range c.slots {
		if bytes.Equal(h, history) {
			return i, true
		}
	}
	slot = c.next
	c.slots[slot] = history
	c.next = (slot + 1) % len(c.slots)
	return slot, false
}

// data 和 history 都是单行 JSON。直接写入同一个 data 字段，不再拼出整份快照的副本。
func writeSSE(w http.ResponseWriter, m sseMsg, cache *historyCache) error {
	if _, err := fmt.Fprintf(w, "id: %d\nevent: %s\ndata: ", m.seq, m.event); err != nil {
		return err
	}
	if m.snapshot {
		prefix := "{"
		history := m.history
		if cache != nil && len(m.history) >= 64<<10 && len(m.history) <= 8<<20 {
			slot, hit := cache.store(m.history)
			prefix = fmt.Sprintf(`{"historySlot":%d,`, slot)
			if hit {
				history = nil
			}
		}
		if history != nil {
			if _, err := io.WriteString(w, prefix+`"history":`); err != nil {
				return err
			}
			if _, err := w.Write(history); err != nil {
				return err
			}
			prefix = ","
		}
		if _, err := io.WriteString(w, prefix); err != nil {
			return err
		}
		m.data = m.data[1:]
	}
	if _, err := w.Write(m.data); err != nil {
		return err
	}
	_, err := io.WriteString(w, "\n\n")
	return err
}
