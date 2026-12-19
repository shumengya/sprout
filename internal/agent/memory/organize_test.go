package memory

import (
	"context"
	"strings"
	"testing"

	"github.com/shumengya/sprout/internal/agent"
)

type memoryProvider func(agent.Request) agent.Response

func (p memoryProvider) Stream(_ context.Context, req agent.Request, _ func(agent.Chunk) error) (agent.Response, error) {
	return p(req), nil
}

func TestOrganizePreservesManualAndProvenance(t *testing.T) {
	s := Scope{t.TempDir(), "项目"}
	original := "手工前缀\r\n" + autoStart + "\r\n- 应当保留\r\n- 待纠正\r\n" + autoEnd + "\r\n手工后缀\r\n"
	if err := s.Save(Index, "", original); err != nil {
		t.Fatal(err)
	}
	sources := []Source{{ID: "session-1", Prompts: []string{"用新命令"}}}
	reply := `{"remove":[2],"add":[{"source":"session-1","text":"新命令"},{"source":"session-1","text":"新命令"}]}`
	p := memoryProvider(func(req agent.Request) agent.Response {
		if len(req.Tools) > 0 || !strings.Contains(req.System, "当前项目") || !strings.Contains(req.Messages[0].Text(), "用新命令") {
			t.Fatal(req)
		}
		if !strings.Contains(req.System, retentionRule) || !strings.Contains(req.System, "用户要求不记录") {
			t.Fatal("历史整理缺少记忆筛选规则", req.System)
		}
		return agent.Response{Message: agent.NewTextMessage(agent.RoleAssistant, reply), Usage: agent.Usage{InputTokens: 77}}
	})
	run := func() error {
		u, err := s.Organize(t.Context(), p, agent.FastRequest{Model: "small"}, sources, false, "2026-12-18")
		if u.InputTokens != 77 {
			t.Fatal(u)
		}
		return err
	}
	if err := run(); err != nil {
		t.Fatal(err)
	}
	expected := strings.Replace(original, "- 待纠正", "- 新命令（2026-12-18 · session-1）", 1)
	if got, err := s.Read(Index); err != nil || got != expected {
		t.Fatal(got, err)
	}
	for _, bad := range []string{`{}`, `{"remove":[12],"add":[]}`, `{"remove":[1],"add":[{"source":"unknown","text":"虚构"}]}`} {
		reply = bad
		if err := run(); err == nil {
			t.Fatal("不应接受", bad)
		}
		if got, err := s.Read(Index); err != nil || got != expected {
			t.Fatal(got, err)
		}
	}
}
