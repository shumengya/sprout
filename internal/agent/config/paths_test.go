package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func exeAt(p string) func() (string, error) {
	return func() (string, error) { return p, nil }
}

func noHome() (string, error) { return "", errors.New("no home") }

func resolveIn(flag, env string, exe func() (string, error)) (string, error) {
	return locator{flag: flag, env: env, executable: exe, home: noHome}.resolve()
}

// choiceLocator 是一个装在 root/bin 下、主目录为 root/home 的程序。
func choiceLocator(root string) locator {
	home := filepath.Join(root, "home")
	return locator{
		executable: exeAt(filepath.Join(root, "bin", "sprout.exe")),
		home:       func() (string, error) { return home, nil },
	}
}

func TestDataDirChoiceHome(t *testing.T) {
	root := t.TempDir()
	l := choiceLocator(root)
	if _, err := l.setChoice(ChoiceHome); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "bin", "data", "datadir")); err != nil {
		t.Fatalf("选择应记在程序旁边的 data/datadir: %v", err)
	}
	want := filepath.Join(root, "home", ".sprout")
	dir, source, err := l.locate()
	if err != nil || dir != want || source != SourceChoice+" home" {
		t.Fatalf("选 home 后应为 %q，得到 %q（%s）, %v", want, dir, source, err)
	}
	// --data-dir 与环境变量仍优先于选择。
	l.env = filepath.Join(root, "env")
	if dir, source, _ := l.locate(); dir != l.env || source != SourceEnv {
		t.Fatalf("环境变量应优先于选择，得到 %q（%s）", dir, source)
	}
	l.flag = filepath.Join(root, "flag")
	if dir, source, _ := l.locate(); dir != l.flag || source != SourceFlag {
		t.Fatalf("--data-dir 应最优先，得到 %q（%s）", dir, source)
	}

	l = choiceLocator(root)
	if _, err := l.setChoice(ChoiceInstall); err != nil {
		t.Fatal(err)
	}
	want = filepath.Join(root, "bin", "data", ".sprout")
	if dir, source, _ := l.locate(); dir != want || source != SourceChoice+" install" {
		t.Fatalf("改回 install 后应为 %q，得到 %q（%s）", want, dir, source)
	}
}

func TestDataDirStatusDoesNotCreate(t *testing.T) {
	root := t.TempDir()
	st, err := choiceLocator(root).status()
	if err != nil {
		t.Fatal(err)
	}
	install := filepath.Join(root, "bin", "data", ".sprout")
	home := filepath.Join(root, "home", ".sprout")
	if st.Dir != install || st.Source != SourceUnset || st.Choice != ChoiceInstall || st.Install != install || st.Home != home {
		t.Fatalf("没选过时应是默认位置，得到 %+v", st)
	}
	if st.ChoiceDir(ChoiceHome) != home || st.ChoiceDir(ChoiceInstall) != install {
		t.Fatalf("ChoiceDir 不对: %+v", st)
	}
	if _, err := os.Stat(filepath.Join(root, "bin")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("只查看不应创建目录")
	}
}

func TestDataDirChoiceInvalidFile(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "bin", "data", "datadir")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	// 记事本存的带 BOM 和换行，照样认。
	if err := os.WriteFile(path, []byte("\ufeffhome\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if dir, _, err := choiceLocator(root).locate(); err != nil || dir != filepath.Join(root, "home", ".sprout") {
		t.Fatalf("带 BOM 的 home 应能识别，得到 %q, %v", dir, err)
	}
	if err := os.WriteFile(path, []byte("elsewhere"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, _, err := choiceLocator(root).locate()
	if err == nil || !strings.Contains(err.Error(), "sprout datadir") {
		t.Fatalf("内容无效时应报错并提示重新选择，不应回退，得到 %v", err)
	}
	// 显式指定时不读选择，写坏了也不挡路。
	if _, err := resolveIn(filepath.Join(root, "flag"), "", exeAt(filepath.Join(root, "bin", "sprout.exe"))); err != nil {
		t.Fatalf("显式指定时不应受选择文件影响: %v", err)
	}
}

func TestDataDirChoiceHomeUnavailable(t *testing.T) {
	root := t.TempDir()
	l := choiceLocator(root)
	l.home = noHome
	if _, err := l.setChoice(ChoiceHome); err == nil {
		t.Fatal("找不到主目录时不应能选 home")
	}
	if _, err := os.Stat(filepath.Join(root, "bin", "data", "datadir")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("选择失败时不应写下选择")
	}
}

func TestDataDirSetChoiceRejects(t *testing.T) {
	if _, err := choiceLocator(t.TempDir()).setChoice("usr"); err == nil {
		t.Fatal("未知位置应报错")
	}
	l := choiceLocator(t.TempDir())
	l.executable = exeAt(filepath.Join(t.TempDir(), "go-build1", "b001", "exe", "sprout.exe"))
	if _, err := l.setChoice(ChoiceHome); err == nil || !strings.Contains(err.Error(), "go run") {
		t.Fatalf("go run 下选择没有意义，应报错，得到 %v", err)
	}
}

func TestDataDirPrecedence(t *testing.T) {
	root := t.TempDir()
	flagDir := filepath.Join(root, "flag")
	envDir := filepath.Join(root, "env")
	exe := filepath.Join(root, "bin", "sprout.exe")

	got, err := resolveIn(flagDir, envDir, exeAt(exe))
	if err != nil || got != flagDir {
		t.Fatalf("flag 应最优先，得到 %q, %v", got, err)
	}
	got, err = resolveIn("", envDir, exeAt(exe))
	if err != nil || got != envDir {
		t.Fatalf("env 次之，得到 %q, %v", got, err)
	}
	got, err = resolveIn("", "", exeAt(exe))
	want := filepath.Join(root, "bin", "data", ".sprout")
	if err != nil || got != want {
		t.Fatalf("默认应在 exe 同级 data/.sprout，得到 %q, %v，期望 %q", got, err, want)
	}
	if st, err := os.Stat(want); err != nil || !st.IsDir() {
		t.Fatal("解析后目录应已创建")
	}
}

func TestDataDirRejectsGoRunTempBinary(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "go-build123456", "b001", "exe", "sprout.exe")
	_, err := resolveIn("", "", exeAt(exe))
	if err == nil || !strings.Contains(err.Error(), "--data-dir") || !strings.Contains(err.Error(), "go run") {
		t.Fatalf("go run 启动且未指定目录时应报错并提示 --data-dir，得到 %v", err)
	}
	// 显式指定则不受影响。
	if _, err := resolveIn(filepath.Join(t.TempDir(), "d"), "", exeAt(exe)); err != nil {
		t.Fatalf("显式指定后应放行: %v", err)
	}
}

func TestDataDirNotWritableReportsHint(t *testing.T) {
	// 路径上有一个普通文件，MkdirAll 必然失败，且不依赖权限模型，在 Windows 上同样可靠。
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := resolveIn(filepath.Join(blocker, "sub"), "", exeAt("unused"))
	if err == nil || !strings.Contains(err.Error(), "--data-dir") {
		t.Fatalf("不可写时应报错并提示 --data-dir，得到 %v", err)
	}
}

func TestDataDirDoesNotLeaveProbeFiles(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "d")
	if _, err := resolveIn(dir, "", exeAt("unused")); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Fatalf("可写性探测不应留下文件: %v", entries)
	}
}

func TestDataDirRelativeBecomesAbsolute(t *testing.T) {
	t.Chdir(t.TempDir())
	got, err := resolveIn(filepath.Join(".", "rel", ".sprout"), "", exeAt("unused"))
	if err != nil || !filepath.IsAbs(got) {
		t.Fatalf("相对路径应转成绝对路径，得到 %q, %v", got, err)
	}
}

func TestDataDirExecutableError(t *testing.T) {
	_, err := resolveIn("", "", func() (string, error) { return "", errors.New("boom") })
	if err == nil || !strings.Contains(err.Error(), "--data-dir") {
		t.Fatalf("得到 %v", err)
	}
}

func TestIsGoBuildPath(t *testing.T) {
	for p, want := range map[string]bool{
		`C:\Users\a\AppData\Local\Temp\go-build123\b001\exe\x.exe`: true,
		`/tmp/go-build99/b001/exe/x`:                               true,
		`C:\apps\sprout\bin\sprout.exe`:                            false,
		`/usr/local/bin/sprout`:                                    false,
	} {
		if got := isGoBuildPath(p); got != want {
			t.Errorf("isGoBuildPath(%q) = %v", p, got)
		}
	}
}

func TestSubdirHelpers(t *testing.T) {
	d := filepath.Join("x", ".sprout")
	if ModelsPath(d) != filepath.Join(d, "models.jsonc") ||
		SessionsDir(d) != filepath.Join(d, "sessions") ||
		LogsDir(d) != filepath.Join(d, "logs") {
		t.Fatal("子路径不对")
	}
}
