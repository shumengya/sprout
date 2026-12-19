package rpc

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWorkspaceBrowser(t *testing.T) {
	backend := &fakeBackend{}
	h := start(t, backend)
	roots := h.request("workspace/list", nil, 0)["roots"].([]any)
	if len(roots) == 0 {
		t.Fatal("没有可选根目录")
	}
	for _, root := range roots {
		path := root.(string)
		if !filepath.IsAbs(path) || filepath.Dir(path) != path {
			t.Fatalf("不是根目录：%q", path)
		}
	}
	dir := t.TempDir()
	child := filepath.Join(dir, "中文 项目")
	if err := os.MkdirAll(filepath.Join(child, "src"), 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "file.txt")
	if err := os.WriteFile(file, []byte("不是目录"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{file, filepath.Join(dir, "missing")} {
		h.request("workspace/list", map[string]string{"path": path}, CodeSession)
	}
	h.request("workspace/list", map[string]string{"path": "relative"}, CodeInvalidParams)
	result := h.request("workspace/list", map[string]string{"path": dir}, 0)
	folders := result["folders"].([]any)
	if len(folders) != 1 || folders[0].(map[string]any)["path"] != child {
		t.Fatal(folders)
	}
	result = h.request("workspace/list", map[string]string{"path": child}, 0)
	trail := result["trail"].([]any)
	if trail[len(trail)-2].(map[string]any)["path"] != dir || trail[len(trail)-1].(map[string]any)["name"] != "中文 项目" {
		t.Fatal(trail)
	}
	if backend.newCount != 0 {
		t.Fatal("浏览时不应切换会话")
	}
}

func TestPickWorkspace(t *testing.T) {
	h := start(t, &fakeBackend{})
	if r := h.request("workspace/pick", nil, 0); r["supported"] != false {
		t.Fatal(r)
	}
	picks := make(chan string, 2)
	h.srv.PickFolder = func(_ string, closed <-chan struct{}) (string, error) {
		select {
		case path := <-picks:
			return path, nil
		case <-closed:
			return "", nil
		}
	}
	h.send(`{"jsonrpc":"2.0","id":1,"method":"workspace/pick"}`)
	h.request("workspace/pick", nil, CodeBusy)
	h.request("initialize", nil, 0)
	path := t.TempDir()
	picks <- path
	r := h.until(isResponse(1), nil)["result"].(map[string]any)
	if r["supported"] != true || r["path"] != path {
		t.Fatal(r)
	}
	picks <- ""
	if r := h.request("workspace/pick", nil, 0); r["supported"] != true || r["path"] != "" {
		t.Fatal(r)
	}
}
