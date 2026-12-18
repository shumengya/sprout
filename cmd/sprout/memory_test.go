package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shumengya/sprout/internal/agent"
	"github.com/shumengya/sprout/internal/agent/memory"
)

func TestMemoryReloadBetweenTurns(t *testing.T) {
	srv := newEchoServer(t)
	data := t.TempDir()
	writeServerConfig(t, data, srv.URL)
	env := testEnv(nil, shellSet(true, true))
	env.cwd = t.TempDir()
	a, err := buildApp(data, env, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	if len(a.memories) != 2 || a.memories[1].Dir() != filepath.Join(env.cwd, ".sprout", "memories") {
		t.Fatal(a.memories)
	}
	runTurn := func(text string) string {
		t.Helper()
		if err := a.ag.Run(t.Context(), agent.Input{Text: text}, nil); err != nil {
			t.Fatal(err)
		}
		srv.mu.Lock()
		defer srv.mu.Unlock()
		return srv.bodies[len(srv.bodies)-1]
	}
	if req := runTurn("一"); !strings.Contains(req, "长期记忆") {
		t.Fatal(req)
	}
	if _, err := os.Stat(filepath.Join(env.cwd, ".sprout", "memories")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	project := a.memories[1]
	if err := project.Save(memory.Index, "", "项目决策：只用纯 Go"); err != nil {
		t.Fatal(err)
	}
	if req := runTurn("二"); !strings.Contains(req, "项目决策：只用纯 Go") || !strings.Contains(req, "回答1") {
		t.Fatal(req)
	}
	r := contextStore{a}.Usage()
	if r.Parts[4].Name != "长期记忆" || r.Parts[4].Tokens == 0 {
		t.Fatal(r.Parts)
	}
	if err := project.SetEnabled(false); err != nil {
		t.Fatal(err)
	}
	if req := runTurn("三"); strings.Contains(req, "项目决策：只用纯 Go") || !strings.Contains(req, "回答2") {
		t.Fatal(req)
	}
}
