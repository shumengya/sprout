package session

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// 归档把会话连同图片、子代理记录移到归档区的同一相对位置，列表跟着变；取消归档原样移回。
func TestArchiveRoundTrip(t *testing.T) {
	root, archive := t.TempDir(), filepath.Join(t.TempDir(), "sessions-archive")
	mod := time.Now().Add(-48 * time.Hour).Truncate(time.Second)
	p := mkSession(t, root, "arch0001", mod, "临时问题")
	keep := mkSession(t, root, "keep0002", mod, "留着的")
	base := strings.TrimSuffix(p, ".jsonl")
	for _, d := range []string{base + ".images", base + ".agents", base + ".outputs"} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "x"), []byte("1"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	to, err := Archive(root, archive, p, keep)
	if err != nil {
		t.Fatal(err)
	}
	rel, _ := filepath.Rel(root, p)
	if want := filepath.Join(archive, rel); to != want {
		t.Fatalf("归档到 %s，期望 %s", to, want)
	}
	toBase := strings.TrimSuffix(to, ".jsonl")
	for _, f := range []string{to, filepath.Join(toBase+".images", "x"), filepath.Join(toBase+".agents", "x"), filepath.Join(toBase+".outputs", "x")} {
		if _, err := os.Stat(f); err != nil {
			t.Errorf("归档区缺少 %s: %v", f, err)
		}
	}
	for _, f := range []string{p, base + ".images", base + ".agents", base + ".outputs"} {
		if _, err := os.Stat(f); err == nil {
			t.Errorf("原位置还留着 %s", f)
		}
	}
	if st, _ := os.Stat(to); !st.ModTime().Equal(mod) {
		t.Errorf("归档不该改变最近使用时间：%v → %v", mod, st.ModTime())
	}
	if list, _ := List(root, listCwd); len(list) != 1 || list[0].ID != "keep0002" {
		t.Errorf("会话列表 = %+v", list)
	}
	if list, _ := List(archive, listCwd); len(list) != 1 || list[0].ID != "arch0001" {
		t.Errorf("归档列表 = %+v", list)
	}

	back, err := Unarchive(archive, root, to)
	if err != nil || back != p {
		t.Fatalf("取消归档 = %s / %v", back, err)
	}
	if _, err := os.Stat(filepath.Join(base+".images", "x")); err != nil {
		t.Errorf("图片目录没移回来: %v", err)
	}
	if list, _ := List(root, listCwd); len(list) != 2 {
		t.Errorf("移回后列表 = %+v", list)
	}
}

func TestArchiveRefusals(t *testing.T) {
	root, archive := t.TempDir(), t.TempDir()
	p := mkSession(t, root, "busy0001", time.Now(), "正在用")
	if _, err := Archive(root, archive, p, p); err == nil || !strings.Contains(err.Error(), "当前正在使用") {
		t.Errorf("当前会话应拒绝归档，得到 %v", err)
	}
	if _, err := Archive(root, archive, filepath.Join(t.TempDir(), "x.jsonl"), ""); err == nil {
		t.Error("会话目录之外的文件应拒绝")
	}
	if _, err := Unarchive(archive, root, p); err == nil {
		t.Error("不在归档区的文件不能取消归档")
	}

	// 目标已有同名会话：不覆盖，原文件不动。
	rel, _ := filepath.Rel(root, p)
	clash := filepath.Join(archive, rel)
	if err := os.MkdirAll(filepath.Dir(clash), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(clash, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Archive(root, archive, p, ""); err == nil {
		t.Error("目标已存在时应报错")
	}
	if _, err := os.Stat(p); err != nil {
		t.Errorf("失败时原文件应保留: %v", err)
	}
	if b, _ := os.ReadFile(clash); string(b) != "old" {
		t.Error("不该覆盖归档区里已有的文件")
	}
}
