package search

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestSearch(t *testing.T) {
	rg, err := exec.LookPath("rg")
	if err != nil {
		t.Skip("未安装 ripgrep")
	}
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "源 码"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"demo.go", "other.txt"} {
		if err := os.WriteFile(filepath.Join(dir, "源 码", name), []byte("hello\n--Find(中文) $HOME\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name, raw, want string
		fail            bool
	}{
		{"glob", `{"pattern":"**/*.go"}`, "demo.go", false},
		{"glob", `{"pattern":"*.rs"}`, "没有匹配结果", false},
		{"grep", `{"path":"源 码","pattern":"--find(中文) $HOME","ignore_case":true,"literal":true,"glob":"*.go"}`, "demo.go:2:--Find(中文) $HOME", false},
		{"grep", `{"pattern":"^he.lo$","glob":"*.go"}`, "demo.go:1:hello", false},
		{"grep", `{"pattern":"--version"}`, "没有匹配结果", false},
		{"grep", `{"pattern":"["}`, "", true},
		{"grep", `{"path":"missing","pattern":"abc"}`, "", true},
	} {
		tl := New(tc.name, rg, dir)
		if !json.Valid(tl.Parameters()) {
			t.Fatal(tl.Name())
		}
		res, err := tl.Run(t.Context(), json.RawMessage(tc.raw))
		if err != nil || (res.ExitCode != 0) != tc.fail || !strings.Contains(res.Stdout, tc.want) || strings.Contains(res.Stdout, "other.txt") || (tc.fail && res.Stderr == "") {
			t.Errorf("%s %s: %+v %v", tc.name, tc.raw, res, err)
		}
	}
}
