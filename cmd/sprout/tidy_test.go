package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/shumengya/sprout/internal/agent/config"
	"github.com/shumengya/sprout/internal/agent/session"
)

// junkServer 是 openai-chat 替身：把请求里摘录含“你好”的会话编号当作没用的返回。
func junkServer(t *testing.T) *httptest.Server {
	t.Helper()
	section := regexp.MustCompile(`## 会话 (\d+)`)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var req struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.Unmarshal(b, &req)
		text := req.Messages[len(req.Messages)-1].Content
		var junk []string
		idx := section.FindAllStringSubmatchIndex(text, -1)
		for i, m := range idx {
			end := len(text)
			if i+1 < len(idx) {
				end = idx[i+1][0]
			}
			if strings.Contains(text[m[0]:end], "你好") {
				junk = append(junk, text[m[2]:m[3]])
			}
		}
		answer, _ := json.Marshal(junk)
		chunk, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": string(answer)}}}})
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: "+string(chunk)+"\n\ndata: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)
	return srv
}

// 只把没起名、轮数不多的会话交给模型；判定没用的归档，其余原样留在列表里。
func TestTidierArchivesJunk(t *testing.T) {
	dir := t.TempDir()
	writeServerConfig(t, dir, junkServer(t).URL)
	e := testEnv(nil, shellSet(true, true))
	e.cwd = t.TempDir()
	a, err := buildApp(dir, e, nil)
	if err != nil || a.ag == nil {
		t.Fatalf("装配失败: %v / %s", err, a.disabled)
	}
	defer a.close()

	group := filepath.Join(config.SessionsDir(dir), session.Slug(e.cwd))
	if err := os.MkdirAll(group, 0o755); err != nil {
		t.Fatal(err)
	}
	n := 0
	write := func(name string, prompts ...string) string {
		n++
		p := filepath.Join(group, fmt.Sprintf("20260101-00000%d_s%07d.jsonl", n, n))
		body := fmt.Sprintf(`{"type":"session","id":"s%07d"}`+"\n", n)
		for _, q := range prompts {
			body += fmt.Sprintf(`{"type":"user","content":%q}`+"\n"+`{"type":"assistant","content":"好的"}`+"\n"+`{"type":"turn","reason":"stop"}`+"\n", q)
		}
		if name != "" {
			body += fmt.Sprintf(`{"type":"name","name":%q}`+"\n", name)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		mod := time.Now().Add(-time.Duration(n) * time.Hour)
		os.Chtimes(p, mod, mod)
		return p
	}
	write("", "你好啊")                   // 没用：归档
	write("", "帮我修一下登录超时")             // 有内容：保留
	write("起过名", "你好")                 // 起过名字：不交给模型
	write("", "你好", "继续", "再继续", "还有") // 超过 3 轮：不交给模型
	write("", "你好呀，你是什么模型")            // 没用：归档

	var last [2]int
	res, err := tidier{a}.Tidy(context.Background(), func(done, total int) { last = [2]int{done, total} })
	if err != nil {
		t.Fatal(err)
	}
	if res.Candidates != 3 || res.Checked != 3 || len(res.Archived) != 2 || len(res.Failed) != 0 {
		t.Fatalf("结果 = %+v", res)
	}
	if last != [2]int{3, 3} {
		t.Errorf("进度 = %v", last)
	}
	left, _ := sessionStore{a}.List(false)
	archived, _ := sessionStore{a}.ListArchived(false)
	if len(left) != 3 || len(archived) != 2 {
		t.Fatalf("剩下 %d 个，归档 %d 个", len(left), len(archived))
	}
	for _, s := range archived {
		if !strings.Contains(s.Prompt, "你好") || s.Name != "" || s.Turns != 1 {
			t.Errorf("不该归档 %+v", s)
		}
	}

	// 再跑一次：剩下的候选只有那个有内容的会话，不会再归档。
	res, err = tidier{a}.Tidy(context.Background(), func(int, int) {})
	if err != nil || res.Candidates != 1 || len(res.Archived) != 0 {
		t.Errorf("第二次 = %+v / %v", res, err)
	}
}
