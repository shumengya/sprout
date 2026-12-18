package session

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMemoryPromptsOnlyCompletedBranch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.jsonl")
	body := `{"type":"user","content":"以前的提问"}
{"type":"turn","reason":"stop"}
{"type":"user","content":"废弃分支"}
{"type":"turn","reason":"stop"}
{"type":"branch","turn":1}
{"type":"user","content":"要求"}
{"type":"user_queued","content":"补充"}
{"type":"tool","stdout":"工具输出"}
{"type":"assistant","content":"回复","reasoning":"思考"}
{"type":"turn","reason":"stop"}
{"type":"user","content":"取消的请求"}
{"type":"turn","reason":"cancelled"}
{"type":"user","content":"还未结束"}`
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	got, last, err := MemoryPrompts(path, 1)
	if err != nil || strings.Join(got, "|") != "要求 补充" || last != 4 {
		t.Fatal(got, last, err)
	}
}

func TestMemoryProgressDoesNotSkipTurns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "long.jsonl")
	body := strings.Repeat("{\"type\":\"user\",\"content\":\"前五轮\"}\n{\"type\":\"turn\",\"reason\":\"stop\"}\n", 5) + `{"type":"user","content":"第六轮"}
{"type":"turn","reason":"stop"}`
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	first, last, err := MemoryPrompts(path, 0)
	if err != nil || last != 5 || len(first) != 5 {
		t.Fatal(first, last, err)
	}
	second, last, err := MemoryPrompts(path, last)
	if err != nil || last != 6 || len(second) != 1 || second[0] != "第六轮" {
		t.Fatal(second, last, err)
	}
}
