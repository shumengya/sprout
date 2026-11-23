package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shumengya/sprout/internal/agent/config"
)

func dataDirStatus(root string) config.DataDirStatus {
	install := filepath.Join(root, "bin", "data", ".sprout")
	return config.DataDirStatus{Dir: install, Source: config.SourceUnset, Choice: config.ChoiceInstall,
		Install: install, Home: filepath.Join(root, "home", ".sprout")}
}

func TestDataDirShow(t *testing.T) {
	st := dataDirStatus(t.TempDir())
	var out bytes.Buffer
	code := runDataDir("", func() (config.DataDirStatus, error) { return st, nil }, nil, &out, &out)
	if code != 0 || !strings.Contains(out.String(), "* install  "+st.Install) || !strings.Contains(out.String(), "  home     "+st.Home) {
		t.Fatalf("应列出两个位置并标出当前选择，得到 %d:\n%s", code, out.String())
	}
	if strings.Contains(out.String(), "只在不指定时生效") {
		t.Fatal("没有 --data-dir / 环境变量时不应提示被覆盖")
	}

	st.Source, st.Dir = config.SourceEnv, filepath.Join(t.TempDir(), "env")
	out.Reset()
	runDataDir("", func() (config.DataDirStatus, error) { return st, nil }, nil, &out, &out)
	if !strings.Contains(out.String(), config.SourceEnv) || !strings.Contains(out.String(), "只在不指定时生效") {
		t.Fatalf("环境变量生效时应说明选择被覆盖，得到:\n%s", out.String())
	}
}

func TestDataDirSwitchHintsAboutOldData(t *testing.T) {
	st := dataDirStatus(t.TempDir())
	if err := os.MkdirAll(st.Install, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(st.Install, "models.jsonc"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	var got string
	set := func(c string) (string, error) {
		got = c
		return st.Home, os.MkdirAll(st.Home, 0o755) // 和真实的 set 一样会先建好目标目录
	}
	var out bytes.Buffer
	code := runDataDir("home", func() (config.DataDirStatus, error) { return st, nil }, set, &out, &out)
	if code != 0 || got != "home" {
		t.Fatalf("应记下 home，得到 %d %q:\n%s", code, got, out.String())
	}
	if !strings.Contains(out.String(), st.Home) || !strings.Contains(out.String(), "没有搬过来") {
		t.Fatalf("旧目录有数据、新目录为空时应提示手动复制，得到:\n%s", out.String())
	}
	if _, err := os.Stat(filepath.Join(st.Install, "models.jsonc")); err != nil {
		t.Fatal("切换不应动旧目录里的数据")
	}

	// 新目录已有内容时不提示。
	if err := os.WriteFile(filepath.Join(st.Home, "x"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	runDataDir("home", func() (config.DataDirStatus, error) { return st, nil }, set, &out, &out)
	if strings.Contains(out.String(), "没有搬过来") {
		t.Fatalf("新目录已有内容时不应提示，得到:\n%s", out.String())
	}
}

func TestDataDirSwitchRepairsBrokenChoice(t *testing.T) {
	broken := func() (config.DataDirStatus, error) {
		return config.DataDirStatus{}, errors.New("datadir 的内容无效")
	}
	var out, errOut bytes.Buffer
	if code := runDataDir("", broken, nil, &out, &errOut); code == 0 || !strings.Contains(errOut.String(), "无效") {
		t.Fatalf("只查看时应报出错误，得到 %d %q", code, errOut.String())
	}
	called := false
	set := func(string) (string, error) { called = true; return "D:/x", nil }
	if code := runDataDir("install", broken, set, &out, &errOut); code != 0 || !called {
		t.Fatalf("选择写坏了也应能重新选择，得到 %d %v", code, called)
	}
}

func TestDataDirSwitchFails(t *testing.T) {
	st := dataDirStatus(t.TempDir())
	var out, errOut bytes.Buffer
	code := runDataDir("home", func() (config.DataDirStatus, error) { return st, nil },
		func(string) (string, error) { return "", errors.New("不可写") }, &out, &errOut)
	if code == 0 || !strings.Contains(errOut.String(), "不可写") || strings.Contains(out.String(), "改为") {
		t.Fatalf("写入失败时应报错且不说已切换，得到 %d out=%q err=%q", code, out.String(), errOut.String())
	}
}
