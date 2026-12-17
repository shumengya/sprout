package hook

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// Session 由会话而非某一代 Agent 持有；只在主轮开始或所有子代理退出后切换。
type Session struct {
	source string
	active bool
	meta   Meta
	extra  string
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

func (s *Session) Start(ctx context.Context, set Set, meta Meta, log *slog.Logger) string {
	s.meta = meta
	if !s.active {
		s.active = true
		s.ctx, s.cancel = context.WithCancel(context.Background())
		if s.source == "" {
			s.source = "startup"
		}
		in := Input{Meta: meta, Event: SessionStart, Source: s.source}
		_ = set.Run(ctx, &in, log)
		s.extra = in.AdditionalContext
	}
	return s.extra
}

func (s *Session) launch(run func(context.Context)) {
	s.wg.Go(func() { run(s.ctx) })
}

func (s *Session) End(set Set, reason, next string, log *slog.Logger) {
	if s.active {
		timer := time.AfterFunc(2*time.Second, s.cancel)
		s.wg.Wait()
		timer.Stop()
		s.cancel()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		in := Input{Meta: s.meta, Event: SessionEnd, Reason: reason}
		_ = set.Run(ctx, &in, log)
	}
	*s = Session{source: next}
}

func (s *Session) SetTranscript(path string) { s.meta.Transcript = path }
