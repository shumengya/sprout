package platform

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

type fakeRunKey map[string]string

func (k fakeRunKey) GetStringValue(name string) (string, uint32, error) {
	v, ok := k[name]
	if !ok {
		return "", 0, registry.ErrNotExist
	}
	return v, registry.SZ, nil
}

func (k fakeRunKey) SetStringValue(name, line string) error {
	k[name] = line
	return nil
}

func (k fakeRunKey) DeleteValue(name string) error {
	if _, ok := k[name]; !ok {
		return registry.ErrNotExist
	}
	delete(k, name)
	return nil
}

func TestServeAutostart(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "萌芽 Sprout.exe")
	if err := os.WriteFile(exe, nil, 0600); err != nil {
		t.Fatal(err)
	}
	target, err := filepath.EvalSymlinks(exe)
	if err != nil {
		t.Fatal(err)
	}
	key := fakeRunKey{}
	dir := `D:\数据 目录\A & B`
	for range 2 {
		if _, err := serveRunKey(key, exe, dir, "on"); err != nil {
			t.Fatal(err)
		}
	}
	if len(key) != 1 {
		t.Fatal(key)
	}
	for _, line := range key {
		args, err := windows.DecomposeCommandLine(line)
		if err != nil || !slices.Equal(args, []string{target, "serve", "start", "--data-dir", dir}) {
			t.Fatalf("启动参数：%q，%v", args, err)
		}
	}
	if _, err := serveRunKey(key, exe, `D:\other`, "on"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := serveRunKey(key, "", dir, "off"); err != nil {
			t.Fatal(err)
		}
	}
	for d, want := range map[string]string{dir: "未注册", `D:\other`: "已注册"} {
		if got, err := serveRunKey(key, "", d, "status"); err != nil || !strings.Contains(got, want) {
			t.Fatalf("%s: %q %v", d, got, err)
		}
	}
	if _, err := serveRunKey(key, exe, dir+strings.Repeat("长", 260), "on"); err == nil || len(key) != 1 {
		t.Fatal("超长命令不应写入启动项")
	}
	for i, want := range []string{"已开启", "已关闭"} {
		got, err := serveRunKey(key, exe, dir, "toggle")
		if err != nil || !strings.Contains(got, want) || len(key) != 2-i {
			t.Fatalf("切换登录自启：%q %v %v", got, err, key)
		}
	}
	if got, err := serveRunKey(key, "", `D:\other`, "status"); err != nil || !strings.Contains(got, "已注册") {
		t.Fatal("切换自启不应影响其他数据目录", got, err)
	}
}
