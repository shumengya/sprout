package mcp

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func pngBase64(t *testing.T) string {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

func TestResourceAndAudioContent(t *testing.T) {
	prefix := filepath.Join(t.TempDir(), "outputs", "call")
	var blocks []Content
	err := json.Unmarshal([]byte(`[{"type":"resource","resource":{"uri":"file:///a","text":"内容"}},{"type":"resource_link","name":"报告","description":"摘要","uri":"doc://1","size":83},{"type":"audio","mimeType":"audio/wav","data":"YWJj"},{"type":"resource","resource":{"uri":"../../escape","blob":"YWJj","mimeType":"application/octet-stream"}},{"type":"audio","data":"!"}]`), &blocks)
	if err != nil {
		t.Fatal(err)
	}
	blocks = append(blocks, Content{Type: "resource", Resource: &ResourceContent{URI: "pic", Blob: pngBase64(t)}})
	text, imgs := renderContent(blocks, prefix)
	for _, s := range []string{"file:///a", "内容", "报告", "摘要", "doc://1", "83 字节", "base64 无效"} {
		if !strings.Contains(text, s) {
			t.Error(s, text)
		}
	}
	if len(imgs) != 1 || strings.Contains(text, "YWJj") {
		t.Fatal(text)
	}
	for _, p := range []string{prefix + ".3.wav", prefix + ".4.bin"} {
		data, err := os.ReadFile(p)
		if err != nil || string(data) != "abc" || !strings.Contains(text, p) {
			t.Fatal(p, err, text)
		}
	}
}

func TestRenderContentAttachesValidImages(t *testing.T) {
	good := pngBase64(t)
	text, imgs := renderContent([]Content{
		{Type: "text", Text: "截图："},
		// 声明的类型写错了：以内容嗅探为准。
		{Type: "image", MimeType: "image/jpeg", Data: good},
		{Type: "image", MimeType: "image/png", Data: "不是 base64"},
		{Type: "image", MimeType: "image/png", Data: base64.StdEncoding.EncodeToString([]byte("plain text"))},
		{Type: "image", MimeType: "image/png", Data: base64.StdEncoding.EncodeToString(make([]byte, maxImageBytes+1))},
	}, "")
	if len(imgs) != 1 || imgs[0].MediaType != "image/png" || imgs[0].Data != good {
		t.Fatalf("只有合格的那张应附上，类型取嗅探结果: %+v", imgs)
	}
	for _, want := range []string{"截图：", "[图片 1：image/png，已附在结果后]", "base64 无效", "不是支持的格式", "超过上限"} {
		if !strings.Contains(text, want) {
			t.Errorf("文本缺少 %q:\n%s", want, text)
		}
	}
}

// resultServer 是只有一个工具 t 的旧版服务端，tools/call 固定返回 result。
func resultServer(t *testing.T, result map[string]any) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch req.Method {
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "initialize":
			writeResult(t, w, req.ID, map[string]any{
				"protocolVersion": "2025-06-18",
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]any{"name": "r", "version": "1.0"},
			})
		case "tools/list":
			writeResult(t, w, req.ID, map[string]any{"tools": []map[string]any{{"name": "t", "inputSchema": map[string]any{"type": "object"}}}})
		case "tools/call":
			writeResult(t, w, req.ID, result)
		default:
			writeError(t, w, req.ID, -32601, "不支持 "+req.Method)
		}
	}))
}

func runResultTool(t *testing.T, result map[string]any) string {
	t.Helper()
	srv := resultServer(t, result)
	defer srv.Close()
	c, err := Dial(context.Background(), Spec{Name: "r", URL: srv.URL}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	res, err := NewTool(c, "t", "t", c.Tools()[0]).Run(context.Background(), json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	if res.Truncated {
		t.Errorf("小结果不应标记截断")
	}
	return res.Stdout
}

func TestStructuredContentOnlyWithoutText(t *testing.T) {
	// 规范建议服务端在 text 里也放一份序列化 JSON；有 text 时再附 structuredContent 就是重复。
	got := runResultTool(t, map[string]any{
		"content":           []map[string]any{{"type": "text", "text": `{"a":1}`}},
		"structuredContent": map[string]any{"a": 1},
	})
	if strings.Contains(got, "structuredContent") {
		t.Errorf("有 text 时不应再附 structuredContent:\n%s", got)
	}

	got = runResultTool(t, map[string]any{"content": []any{}, "structuredContent": map[string]any{"a": 1}})
	if !strings.Contains(got, "--- structuredContent ---\n{\"a\":1}") {
		t.Errorf("没有 text 时应附 structuredContent:\n%s", got)
	}
}

func TestClipKeepsHeadTailAndValidUTF8(t *testing.T) {
	if s, cut := clip("短", ""); cut || s != "短" {
		t.Errorf("未超上限应原样返回: %q %v", s, cut)
	}
	// 三字节的汉字铺满，切点几乎必然落在字符中间。
	s := "开头" + strings.Repeat("汉", maxOutput) + "结尾"
	got, cut := clip(s, "")
	if !cut {
		t.Fatal("超过上限应标记截断")
	}
	if !utf8.ValidString(got) {
		t.Error("截断后应仍是合法 UTF-8")
	}
	if !strings.HasPrefix(got, "开头") || !strings.HasSuffix(got, "结尾") || !strings.Contains(got, "…[中间已截断 ") {
		t.Errorf("应保留头尾并插入截断标记: %q … %q", got[:30], got[len(got)-30:])
	}
	if len(got) > maxOutput+100 {
		t.Errorf("截断后 %d 字节，超过上限 %d 太多", len(got), maxOutput)
	}
}

func TestClipSavesFullText(t *testing.T) {
	prefix := filepath.Join(t.TempDir(), "s.outputs", "call_1")
	s := strings.Repeat("汉", maxOutput)
	got, _ := clip(s, prefix)
	if data, err := os.ReadFile(prefix + ".txt"); err != nil || string(data) != s {
		t.Fatalf("应把完整文本存到 %s.txt: %v", prefix, err)
	}
	if !strings.Contains(got, "完整输出已保存到 "+prefix+".txt]") {
		t.Errorf("截断标记里应给出路径")
	}
}

func TestToolResultIsClipped(t *testing.T) {
	srv := resultServer(t, map[string]any{"content": []map[string]any{{"type": "text", "text": strings.Repeat("x", 300*1024)}}})
	defer srv.Close()
	c, err := Dial(context.Background(), Spec{Name: "r", URL: srv.URL}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	res, err := NewTool(c, "t", "t", c.Tools()[0]).Run(context.Background(), json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	if !res.Truncated || len(res.Stdout) > maxOutput+100 {
		t.Errorf("300KB 结果应被截断到约 %d 字节: truncated=%v len=%d", maxOutput, res.Truncated, len(res.Stdout))
	}
	if !strings.Contains(res.ForModel(), "truncated: true") {
		t.Error("交给模型的文本应标明 truncated: true")
	}
}
