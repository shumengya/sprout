package memory

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestScopeAndIndex(t *testing.T) {
	global := Scope{t.TempDir(), "全局"}
	project := Scope{filepath.Join(t.TempDir(), ".sprout"), "项目"}
	both := []Scope{global, project}
	access := Access{Read: true, Write: true, Edit: true, Delete: true, Date: "2026-12-18", Session: "source-id"}
	prompt, errs := Prompt(both, access)
	if len(errs) > 0 || !strings.Contains(prompt, "source-id") || !strings.Contains(prompt, project.Dir()) {
		t.Fatal(prompt, errs)
	}
	for _, rule := range []string{
		"每轮最终答复前检查", "应主动更新记忆", "已有相同内容就不写", "明确要求不记录的内容不得写入",
		"会改变下次做法", "拿不准就不记", "每条用一句话", "操作流水账", "日志输出", "AGENTS.md 已写明",
	} {
		if !strings.Contains(prompt, rule) {
			t.Fatalf("动态提示缺少规则：%s", rule)
		}
	}
	if _, err := os.Stat(project.Base); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	if err := global.Save(Index, "", "偏好简洁"); err != nil {
		t.Fatal(err)
	}
	if err := project.Save(Index, "", "- [部署](deploy.md)：仅部署到测试机"); err != nil {
		t.Fatal(err)
	}
	if err := project.Save("deploy.md", "", "详情不提前加载"); err != nil {
		t.Fatal(err)
	}
	prompt, errs = Prompt(both, Access{Read: true})
	if len(errs) > 0 || !strings.Contains(prompt, "偏好简洁") || strings.Index(prompt, "仅部署") < strings.Index(prompt, "偏好简洁") || strings.Contains(prompt, "详情不提前加载") || strings.Contains(prompt, "用 write") || strings.Contains(prompt, "应主动更新记忆") {
		t.Fatal(prompt, errs)
	}
	if err := project.Save(Index, "旧版", "覆盖"); err == nil {
		t.Fatal("不应覆盖其他会话的更新")
	}
	path := filepath.Join(project.Base, "memory.jsonc")
	if err := os.WriteFile(path, []byte("{\n // 保留注释\n \"enable\":true,\n}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := project.SetEnabled(false); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(path); err != nil || !strings.Contains(string(b), "保留注释") {
		t.Fatal(string(b), err)
	}
	prompt, errs = Prompt(both, access)
	if len(errs) > 0 || !strings.Contains(prompt, "偏好简洁") || strings.Contains(prompt, project.Dir()) || strings.Contains(prompt, "仅部署") {
		t.Fatal(prompt, errs)
	}
	if err := global.SetEnabled(false); err != nil {
		t.Fatal(err)
	}
	if p, _ := Prompt(both, access); p != "" {
		t.Fatal(p)
	}
}

func TestPromptDistinguishesMissingAndEmptyIndex(t *testing.T) {
	global := Scope{t.TempDir(), "全局"}
	project := Scope{t.TempDir(), "项目"}
	if err := project.Save(Index, "", "\ufeff\n"); err != nil {
		t.Fatal(err)
	}
	scopes := []Scope{global, project}
	prompt, errs := Prompt(scopes, Access{Read: true, Write: true})
	if len(errs) != 0 || !strings.Contains(prompt, filepath.Join(global.Dir(), Index)+"\n（本轮开始时索引尚未创建") ||
		!strings.Contains(prompt, filepath.Join(project.Dir(), Index)+"\n（本轮开始时索引为空") {
		t.Fatal(prompt, errs)
	}
	if _, err := os.Stat(global.Dir()); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("查看记忆不应创建目录", err)
	}
	if prompt, errs := Prompt(scopes, Access{Read: true}); prompt != "" || len(errs) != 0 {
		t.Fatal("只读时不注入空索引", prompt, errs)
	}
}

func TestLongIndexDoesNotChangeFile(t *testing.T) {
	s := Scope{t.TempDir(), "全局"}
	text := strings.Repeat("芽", indexLimit) + "尾部"
	if err := s.Save(Index, "", text); err != nil {
		t.Fatal(err)
	}
	p, errs := Prompt([]Scope{s}, Access{})
	if len(errs) > 0 || !utf8.ValidString(p) || strings.Contains(p, "尾部") || !strings.Contains(p, "16 KiB") {
		t.Fatal(len(p), errs)
	}
	if got, err := s.Read(Index); err != nil || got != text {
		t.Fatal(len(got), err)
	}
}
