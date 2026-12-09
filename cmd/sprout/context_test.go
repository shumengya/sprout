package main

import (
	"os"
	"strings"
	"testing"

	"github.com/shumengya/sprout/internal/agent/config"
)

func TestParseContextWindow(t *testing.T) {
	ok := map[string]int{
		"256k": 256000, "500K": 500000, "512k": 512000, "1m": 1000000, "1M": 1000000,
		"1.5m": 1500000, "1048576": 1048576, " 200k ": 200000, "4000": 4000,
	}
	for in, want := range ok {
		if got, err := parseContextWindow(in); err != nil || got != want {
			t.Errorf("parseContextWindow(%q) = %d, %v；want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"", "k", "abc", "-1m", "0", "256", "1e6", "inf", "0x10000", "1.2.3k", "2g", "5000m"} {
		if got, err := parseContextWindow(in); err == nil {
			t.Errorf("parseContextWindow(%q) 应报错，得到 %d", in, got)
		}
	}
	if _, err := parseContextWindow("256"); err == nil || !strings.Contains(err.Error(), "/context 256k") {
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

// /context 设置后立即改到 agent 与信息栏，记进 settings.jsonc；重启后按模型沿用，reset 恢复原值。
func TestContextWindowSetPersistAndReset(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, effortConfig)
	a, err := buildApp(dir, testEnv(nil, shellSet(true, true)), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := contextStore{a}
	base := a.sel.Model.ContextWindow
	if s.Current() != base || a.ag.ContextWindow() != base || a.info.ContextWindow != base {
		t.Fatalf("初始窗口应是配置值 %d：current=%d agent=%d info=%d", base, s.Current(), a.ag.ContextWindow(), a.info.ContextWindow)
	}

	notice, err := s.Set("1m")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(notice, "→ 1M") || a.ag.ContextWindow() != 1000000 || a.info.ContextWindow != 1000000 {
		t.Fatalf("notice=%q agent=%d info=%d", notice, a.ag.ContextWindow(), a.info.ContextWindow)
	}
	if got, _ := s.Set("1m"); !strings.Contains(got, "已经是 1M") {
		t.Errorf("重复设置应说明没有变化：%q", got)
	}
	if _, err := s.Set("abc"); err == nil {
		t.Error("看不懂的参数应报错")
	}
	if !strings.Contains(s.Describe(), "/context 设置，原值") {
		t.Errorf("Describe 应说明是手动设置的：%q", s.Describe())
	}
	saved, err := config.LoadSettings(config.SettingsPath(dir))
	if err != nil || saved.ContextWindow["ds/flash"] != 1000000 {
		t.Fatalf("应记进 settings.jsonc：%v %v", saved.ContextWindow, err)
	}

	// 重启：同一模型沿用；换到别的模型用它自己的配置值，换回来再沿用。
	b, err := buildApp(dir, testEnv(nil, shellSet(true, true)), nil)
	if err != nil {
		t.Fatal(err)
	}
	if b.ag.ContextWindow() != 1000000 || b.info.ContextWindow != 1000000 {
		t.Fatalf("重启后应沿用：agent=%d info=%d", b.ag.ContextWindow(), b.info.ContextWindow)
	}
	if _, err := (modelStore{b}).Switch("ds/plain"); err != nil {
		t.Fatal(err)
	}
	if b.ag.ContextWindow() != b.sel.Model.ContextWindow || b.info.ContextWindow == 1000000 {
		t.Fatalf("别的模型不该用这个值：agent=%d", b.ag.ContextWindow())
	}
	if _, err := (modelStore{b}).Switch("ds/flash"); err != nil {
		t.Fatal(err)
	}
	if b.ag.ContextWindow() != 1000000 {
		t.Fatalf("换回来应沿用：%d", b.ag.ContextWindow())
	}

	notice, err = contextStore{b}.Set("RESET")
	if err != nil || !strings.Contains(notice, "恢复原值") || b.ag.ContextWindow() != base || b.info.ContextWindow != base {
		t.Fatalf("reset：notice=%q err=%v agent=%d", notice, err, b.ag.ContextWindow())
	}
	if got, _ := (contextStore{b}).Set("reset"); !strings.Contains(got, "没有手动设置过") {
		t.Errorf("没设置过时 reset 应说明：%q", got)
	}
	saved, _ = config.LoadSettings(config.SettingsPath(dir))
	if _, ok := saved.ContextWindow["ds/flash"]; ok {
		t.Errorf("reset 后应从 settings.jsonc 删掉：%v", saved.ContextWindow)
	}
}

// 手改 settings.jsonc 写了过小的值：提示后忽略，不挡住启动。
func TestContextWindowIgnoresTinySaved(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, effortConfig)
	if err := os.WriteFile(config.SettingsPath(dir), []byte(`{"contextWindow": {"ds/flash": 256}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	a, err := buildApp(dir, testEnv(nil, shellSet(true, true)), nil)
	if err != nil {
		t.Fatal(err)
	}
	if a.ag.ContextWindow() != a.sel.Model.ContextWindow {
		t.Errorf("过小的值应忽略：%d", a.ag.ContextWindow())
	}
	if !strings.Contains(strings.Join(a.notices, "\n"), "ds/flash 的 contextWindow 是 256") {
		t.Errorf("应提示被忽略：%v", a.notices)
	}
}
