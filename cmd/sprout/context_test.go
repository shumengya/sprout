package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shumengya/sprout/internal/agent/config"
)

func TestParseContextLimit(t *testing.T) {
	ok := map[string]int{
		"256k": 256000, "500K": 500000, "512k": 512000, "1m": 1000000, "1M": 1000000,
		"1.5m": 1500000, "1048576": 1048576, " 200k ": 200000, "4000": 4000,
	}
	for in, want := range ok {
		if got, err := parseContextLimit(in); err != nil || got != want {
			t.Errorf("parseContextLimit(%q) = %d, %v；want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"", "k", "abc", "-1m", "0", "256", "1e6", "inf", "0x10000", "1.2.3k", "2g", "5000m"} {
		if got, err := parseContextLimit(in); err == nil {
			t.Errorf("parseContextLimit(%q) 应报错，得到 %d", in, got)
		}
	}
	if _, err := parseContextLimit("256"); err == nil || !strings.Contains(err.Error(), "/context 256k") {
		t.Errorf("太小的值应提示单位：%v", err)
	}
}

func TestFmtWindow(t *testing.T) {
	for n, want := range map[int]string{1000000: "1M", 2000000: "2M", 256000: "256k", 1048576: "1048576", 1500000: "1500k", 999: "999"} {
		if got := fmtWindow(n); got != want {
			t.Errorf("fmtWindow(%d) = %q，want %q", n, got, want)
		}
	}
}

// limitConfig 有一大一小两个模型，用来看上限只调小、不调大。
const limitConfig = `{
  "default": "p/big",
  "providers": {
    "p": {"protocol": "openai-chat", "baseUrl": "https://x.test", "apiKey": "k", "models": {
      "big": {"contextWindow": 1000000},
      "small": {"contextWindow": 128000}
    }}
  }
}`

// /context 设的是全局上限：立即改到 agent 与信息栏，记进 settings.jsonc；
// 对所有模型生效，但窗口比上限小的模型不变；重启后沿用，off 取消。
func TestContextLimitGlobalCap(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, limitConfig)
	a, err := buildApp(dir, testEnv(nil, shellSet(true, true)), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := contextStore{a}
	if a.ag.ContextWindow() != 1000000 || a.info.ContextWindow != 1000000 {
		t.Fatalf("未设上限时按模型自己的窗口：agent=%d info=%d", a.ag.ContextWindow(), a.info.ContextWindow)
	}

	notice, err := s.Set("256k")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(notice, "全局上下文上限：256k") || !strings.Contains(notice, "原值 1M，实际按 256k") ||
		a.ag.ContextWindow() != 256000 || a.info.ContextWindow != 256000 {
		t.Fatalf("notice=%q agent=%d info=%d", notice, a.ag.ContextWindow(), a.info.ContextWindow)
	}
	if got, _ := s.Set("256k"); !strings.Contains(got, "已经是 256k") {
		t.Errorf("重复设置应说明没有变化：%q", got)
	}
	if _, err := s.Set("abc"); err == nil {
		t.Error("看不懂的参数应报错")
	}
	saved, err := config.LoadSettings(config.SettingsPath(dir))
	if err != nil || saved.ContextLimit != 256000 {
		t.Fatalf("应记进 settings.jsonc：%d %v", saved.ContextLimit, err)
	}

	// 重启后沿用；换到窗口更小的模型时用它自己的 128k，不会被调大。
	b, err := buildApp(dir, testEnv(nil, shellSet(true, true)), nil)
	if err != nil {
		t.Fatal(err)
	}
	if b.ag.ContextWindow() != 256000 {
		t.Fatalf("重启后应沿用上限：%d", b.ag.ContextWindow())
	}
	if _, err := (modelStore{b}).Switch("p/small"); err != nil {
		t.Fatal(err)
	}
	if b.ag.ContextWindow() != 128000 || b.info.ContextWindow != 128000 {
		t.Fatalf("窗口比上限小的模型不变：agent=%d info=%d", b.ag.ContextWindow(), b.info.ContextWindow)
	}
	if r := (contextStore{b}).Usage(); r.Window != 128000 || r.ModelWindow != 128000 || r.Limit != 256000 || r.Model != "p/small" {
		t.Errorf("Usage = %+v", r)
	}

	// 上限调到比小模型还小时它也受约束；off 后恢复各自的窗口。
	if _, err := (contextStore{b}).Set("100k"); err != nil || b.ag.ContextWindow() != 100000 {
		t.Fatalf("上限 100k：agent=%d err=%v", b.ag.ContextWindow(), err)
	}
	notice, err = contextStore{b}.Set("OFF")
	if err != nil || !strings.Contains(notice, "已取消全局上下文上限") || b.ag.ContextWindow() != 128000 {
		t.Fatalf("off：notice=%q err=%v agent=%d", notice, err, b.ag.ContextWindow())
	}
	if got, _ := (contextStore{b}).Set("off"); !strings.Contains(got, "没有设置全局上下文上限") {
		t.Errorf("没设置时 off 应说明：%q", got)
	}
	if saved, _ = config.LoadSettings(config.SettingsPath(dir)); saved.ContextLimit != 0 {
		t.Errorf("off 后 settings.jsonc 应写回 0：%d", saved.ContextLimit)
	}
}

// 手改 settings.jsonc 写了过小的值：提示后忽略，不挡住启动。
func TestContextLimitIgnoresTinySaved(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, limitConfig)
	if err := os.WriteFile(config.SettingsPath(dir), []byte(`{"contextLimit": 256}`), 0o644); err != nil {
		t.Fatal(err)
	}
	a, err := buildApp(dir, testEnv(nil, shellSet(true, true)), nil)
	if err != nil {
		t.Fatal(err)
	}
	if a.ag.ContextWindow() != 1000000 {
		t.Errorf("过小的值应忽略：%d", a.ag.ContextWindow())
	}
	if !strings.Contains(strings.Join(a.notices, "\n"), "contextLimit 是 256") {
		t.Errorf("应提示被忽略：%v", a.notices)
	}
}

// /context 的分布：AGENTS.md 单独算一类，各类相加等于内核的估算，工具定义列出最大的几个。
func TestContextUsageReport(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, limitConfig)
	if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte(strings.Repeat("全局说明。", 200)), 0o644); err != nil {
		t.Fatal(err)
	}
	a, err := buildApp(dir, testEnv(nil, shellSet(true, true)), nil)
	if err != nil {
		t.Fatal(err)
	}
	r := contextStore{a}.Usage()
	if len(r.Parts) != len(contextParts) {
		t.Fatalf("Parts = %+v", r.Parts)
	}
	sum := 0
	for _, p := range r.Parts {
		sum += p.Tokens
	}
	if sum != r.Estimated || r.Parts[0].Tokens == 0 || r.Parts[1].Name != "AGENTS.md" || r.Parts[1].Tokens < 200 || r.Parts[3].Tokens == 0 {
		t.Errorf("分布 = %+v，合计 %d，Estimated %d", r.Parts, sum, r.Estimated)
	}
	if r.ToolCount == 0 || len(r.Tools) != min(r.ToolCount, contextTopTools) || r.Window != 1000000 || r.Budget == 0 {
		t.Errorf("report = %+v", r)
	}
}
