package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shumengya/sprout/internal/agent/config"
	"github.com/shumengya/sprout/internal/agent/session"
)

// 浏览器里的归档：移进归档区后只在 ListArchived 里出现，在归档区也能重命名、删除，取消归档后回到 List。
func TestSessionStoreArchive(t *testing.T) {
	dataDir, cwd := t.TempDir(), t.TempDir()
	group := filepath.Join(config.SessionsDir(dataDir), session.Slug(cwd))
	if err := os.MkdirAll(group, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(id string) string {
		p := filepath.Join(group, "20260101-000000_"+id+".jsonl")
		body := `{"type":"session","id":"` + id + `"}` + "\n" + `{"type":"user","content":"临时问题 ` + id + `"}` + "\n"
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	junk, other := write("junk0001"), write("keep0002")
	s := sessionStore{&app{dataDir: dataDir, cwd: cwd}}

	if err := s.Archive(junk); err != nil {
		t.Fatal(err)
	}
	if list, _ := s.List(false); len(list) != 1 || list[0].Path != other {
		t.Fatalf("会话列表 = %+v", list)
	}
	archived, err := s.ListArchived(false)
	if err != nil || len(archived) != 1 || !strings.HasPrefix(archived[0].Path, config.ArchiveDir(dataDir)) {
		t.Fatalf("归档列表 = %+v / %v", archived, err)
	}
	if all, _ := s.ListArchived(true); len(all) != 1 {
		t.Errorf("全部目录的归档列表 = %+v", all)
	}

	// 归档区里的会话照样能起名。
	if err := s.Rename(archived[0].Path, "没用的测试"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.ListArchived(false); got[0].Name != "没用的测试" {
		t.Errorf("归档区重命名后 = %+v", got)
	}

	if err := s.Unarchive(archived[0].Path); err != nil {
		t.Fatal(err)
	}
	if list, _ := s.List(false); len(list) != 2 {
		t.Fatalf("取消归档后列表 = %+v", list)
	}

	// 再归档一次后在归档区彻底删除。
	if err := s.Archive(junk); err != nil {
		t.Fatal(err)
	}
	archived, _ = s.ListArchived(false)
	if err := s.Delete(archived[0].Path); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.ListArchived(false); len(got) != 0 {
		t.Errorf("删除后归档区 = %+v", got)
	}
}
