package rpc

import (
	"context"
	"testing"

	"github.com/shumengya/sprout/internal/agent/config"
)

type testCatalog struct{ wait chan struct{} }

func (c testCatalog) Index() ModelIndex {
	return ModelIndex{Providers: []string{"empty"}, Revision: "1"}
}
func (c testCatalog) Delete(d ModelDeletion) (string, error) {
	return "已删除 " + d.Name + "/" + d.Model, nil
}
func (c testCatalog) Provider(name string) (ProviderSettings, error) {
	return ProviderSettings{Name: name, HasKey: true}, nil
}
func (c testCatalog) Discover(ctx context.Context, p ProviderChange) (map[string]config.ModelParams, error) {
	select {
	case <-c.wait:
		return map[string]config.ModelParams{"p/m": {MaxOutput: 32000}}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
func (c testCatalog) Save(p ProviderChange) (string, error) { return "已保存 " + p.Name, nil }

func TestCatalogRPC(t *testing.T) {
	h := start(t, &fakeBackend{block: true})
	c := testCatalog{wait: make(chan struct{})}
	h.srv.Catalog = c
	h.send(`{"jsonrpc":"2.0","id":1,"method":"model/discover","params":{"name":"p"}}`)
	if r := h.request("model/provider", map[string]string{"name": "p"}, 0); r["hasKey"] != true || r["name"] != "p" {
		t.Fatal(r)
	}
	close(c.wait)
	r := h.until(isResponse(1), nil)["result"].(map[string]any)
	if r["models"].(map[string]any)["p/m"].(map[string]any)["maxOutput"] != float64(32000) {
		t.Fatal(r)
	}
	if got := h.request("model/save", map[string]string{"name": "p"}, 0); got["notice"] != "已保存 p" {
		t.Fatal(got)
	}
	index := h.request("model/list", nil, 0)
	if index["revision"] != "1" || index["providers"].([]any)[0] != "empty" {
		t.Fatal(index)
	}
	deletion := map[string]string{"name": "p", "kind": "model", "revision": "1"}
	h.request("model/delete", deletion, CodeInvalidParams)
	deletion["model"] = "org/a"
	if got := h.request("model/delete", deletion, 0); got["notice"] != "已删除 p/org/a" {
		t.Fatal(got)
	}
	deletion["kind"] = "provider"
	h.request("model/delete", deletion, CodeInvalidParams)
	delete(deletion, "model")
	h.request("model/delete", deletion, 0)
	h.request("turn/start", map[string]string{"text": "慢"}, 0)
	h.request("model/save", map[string]string{"name": "p"}, CodeBusy)
	h.request("model/delete", deletion, CodeBusy)
}
