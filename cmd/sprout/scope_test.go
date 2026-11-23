package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shumengya/sprout/internal/agent/config"
	"github.com/shumengya/sprout/internal/agent/skills"
)

// 全局与项目两级配置（技能注册表、mcp.jsonc）的合并与写回。

func writeSkillAt(t *testing.T, dir, name string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := "---\nname: " + name + "\ndescription: 演示 " + name + "。\n---\n正文\n"
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func skillNames(list []skills.Skill) map[string]skills.Source {
	out := map[string]skills.Source{}
	for _, sk := range list {
		out[sk.Name] = sk.Source
	}
	return out
}

// 项目技能登记进项目自己的注册表（相对路径），全局注册表不沾；换个项目启动就看不到它。
func TestProjectSkillsUseProjectRegistry(t *testing.T) {
	root := t.TempDir()
	dataDir := filepath.Join(root, "data", ".sprout")
	projA, projB := filepath.Join(root, "a"), filepath.Join(root, "b")
	writeSkillAt(t, filepath.Join(projA, ".sprout", "skills", "only-a"), "only-a")
	writeSkillAt(t, filepath.Join(dataDir, "skills", "shared"), "shared")
	if err := os.MkdirAll(projB, 0o755); err != nil {
		t.Fatal(err)
	}

	reg, list, problems, err := skillCatalog(dataDir, projA, "")
	if err != nil || len(problems) != 0 {
		t.Fatalf("%v / %v", err, problems)
	}
	if got := skillNames(list); got["only-a"] != skills.SourceProject || got["shared"] != skills.SourceUser {
		t.Fatalf("项目 A 里的技能 = %v", got)
	}
	for _, info := range skillInfos(list, reg) {
		if want := map[string]string{"only-a": "项目", "shared": "全局"}[info.Name]; info.Source != want {
			t.Errorf("面板里 %s 的范围 = %q，期望 %q", info.Name, info.Source, want)
		}
	}
	pf, err := config.LoadSkills(config.ProjectSkillsPath(projA))
	if err != nil {
		t.Fatal(err)
	}
	if e := pf.Skills["only-a"]; e.Path != "skills/only-a" || !e.Enable {
		t.Errorf("项目注册表应存相对路径: %+v", pf.Skills)
	}
	if _, ok := reg.global.Entry("only-a"); ok {
		t.Error("项目技能不该进全局注册表")
	}
	if reg.pathOf("only-a") != config.ProjectSkillsPath(projA) || reg.pathOf("shared") != config.SkillsPath(dataDir) {
		t.Errorf("开关应写回各自的注册表: %q / %q", reg.pathOf("only-a"), reg.pathOf("shared"))
	}

	_, list, _, err = skillCatalog(dataDir, projB, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := skillNames(list); len(got) != 1 || got["shared"] == "" {
		t.Errorf("项目 B 里只该有全局技能: %v", got)
	}
	if _, err := os.Stat(config.ProjectSkillsPath(projB)); !os.IsNotExist(err) {
		t.Error("没有项目技能的目录不该生成注册表")
	}
}

// 面板停用项目技能写的是项目注册表。
func TestProjectSkillToggleWritesProjectRegistry(t *testing.T) {
	root := t.TempDir()
	dataDir, proj := filepath.Join(root, "data"), filepath.Join(root, "proj")
	writeSkillAt(t, filepath.Join(proj, ".sprout", "skills", "demo"), "demo")
	reg, list, _, err := skillCatalog(dataDir, proj, "")
	if err != nil {
		t.Fatal(err)
	}
	a := &app{dataDir: dataDir, cwd: proj, env: testEnv(nil, shellSet(true, true))}
	a.commitSkills(reg, list)
	if _, err := (skillStore{a: a}).SetSkill("demo", false); err != nil {
		t.Fatal(err)
	}
	pf, _ := config.LoadSkills(config.ProjectSkillsPath(proj))
	if pf.Skills["demo"].Enable {
		t.Error("项目注册表里应已停用")
	}
	if len(a.activeSkills()) != 0 {
		t.Error("停用后不该再交给模型")
	}
}

// 旧版把项目技能登记进了全局注册表：别的项目里不再加载，所属项目里转进项目注册表并沿用开关。
func TestLegacyGlobalEntryForProjectSkill(t *testing.T) {
	root := t.TempDir()
	dataDir := filepath.Join(root, "data", ".sprout")
	projA, projB := filepath.Join(root, "a"), filepath.Join(root, "b")
	skillDir := filepath.Join(projA, ".sprout", "skills", "old")
	writeSkillAt(t, skillDir, "old")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// 数据目录有 models.jsonc，借此和项目的 .sprout 区分开。
	if err := os.WriteFile(config.ModelsPath(dataDir), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	legacy := `{"skills": {"old": {"path": "` + filepath.ToSlash(skillDir) + `", "enable": false}}}`
	if err := os.WriteFile(config.SkillsPath(dataDir), []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(projB, 0o755); err != nil {
		t.Fatal(err)
	}

	if _, list, _, err := skillCatalog(dataDir, projB, ""); err != nil || len(list) != 0 {
		t.Fatalf("别的项目里不该加载 A 的技能: %+v / %v", list, err)
	}
	reg, list, _, err := skillCatalog(dataDir, projA, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := skillNames(list); got["old"] != skills.SourceProject {
		t.Fatalf("项目 A 里应按项目技能加载: %v", got)
	}
	if e, _ := reg.project.Entry("old"); e.Enable {
		t.Error("应沿用全局条目里的停用状态")
	}
}

// 数据目录自己的技能哪怕目录名是 .sprout/skills，也不能当成旧的项目条目。
func TestLegacyProjectSkillKeepsDataDirs(t *testing.T) {
	root := t.TempDir()
	dataDir := filepath.Join(root, "home", ".sprout")
	oldData := filepath.Join(root, "bin", "data", ".sprout")
	if err := os.MkdirAll(oldData, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config.ModelsPath(oldData), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(root, "home")
	for dir, want := range map[string]bool{
		filepath.Join(dataDir, "skills", "x"):                 false,
		filepath.Join(oldData, "skills", "x"):                 false, // 切换前的数据目录
		filepath.Join(home, ".agents", "skills", "x"):         false,
		filepath.Join(root, "proj", ".sprout", "skills", "x"): true,
		filepath.Join(root, "proj", ".agents", "skills", "x"): true,
		filepath.Join(root, "elsewhere", "my-skills", "x"):    false,
	} {
		if got := legacyProjectSkill(dir, dataDir, home); got != want {
			t.Errorf("legacyProjectSkill(%q) = %v，期望 %v", dir, got, want)
		}
	}
}

// 项目注册表里的同名技能优先于全局手动注册的。
func TestProjectSkillShadowsGlobalEntry(t *testing.T) {
	root := t.TempDir()
	dataDir, proj := filepath.Join(root, "data"), filepath.Join(root, "proj")
	global := filepath.Join(root, "mine", "demo")
	writeSkillAt(t, global, "demo")
	writeSkillAt(t, filepath.Join(proj, ".sprout", "skills", "demo"), "demo")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	manual := `{"skills": {"demo": {"path": "` + filepath.ToSlash(global) + `", "enable": true}}}`
	if err := os.WriteFile(config.SkillsPath(dataDir), []byte(manual), 0o600); err != nil {
		t.Fatal(err)
	}
	_, list, _, err := skillCatalog(dataDir, proj, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Source != skills.SourceProject {
		t.Fatalf("同名时只加载项目的: %+v", list)
	}
}

// 项目 mcp.jsonc 叠在全局之上，同名以项目为准；开关写回服务端所在的那份；不往项目里写模板。
func TestProjectMCPConfigMerges(t *testing.T) {
	root := t.TempDir()
	dataDir, proj, other := filepath.Join(root, "data"), filepath.Join(root, "proj"), filepath.Join(root, "other")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	global := `{"servers": {
  "shared": {"enable": true, "url": "https://global.example.com/mcp"},
  "only-global": {"enable": false, "command": "g"}
}}`
	if err := os.WriteFile(config.MCPPath(dataDir), []byte(global), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(proj, ".sprout"), 0o755); err != nil {
		t.Fatal(err)
	}
	project := `{
  // 项目自带
  "servers": {
    "shared": {"enable": true, "url": "https://project.example.com/mcp"},
    "only-project": {"enable": true, "command": "p"}
  }
}`
	if err := os.WriteFile(config.ProjectMCPPath(proj), []byte(project), 0o600); err != nil {
		t.Fatal(err)
	}

	f, err := loadMCPConfig(dataDir, proj)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(f.ServerNames(), ","); got != "only-global,only-project,shared" {
		t.Errorf("合并后的服务端 = %s", got)
	}
	if f.Servers["shared"].URL != "https://project.example.com/mcp" {
		t.Errorf("同名应以项目为准: %+v", f.Servers["shared"])
	}
	scopes := map[string]string{}
	for _, info := range newMCPSet(f).servers {
		scopes[info.Name] = info.Scope
	}
	if scopes["shared"] != "项目" || scopes["only-project"] != "项目" || scopes["only-global"] != "全局" {
		t.Errorf("面板里的范围 = %v", scopes)
	}
	if p := mcpConfigPath(dataDir, proj, "only-project"); p != config.ProjectMCPPath(proj) {
		t.Errorf("项目服务端应写回项目配置，得到 %q", p)
	}
	if p := mcpConfigPath(dataDir, proj, "only-global"); p != config.MCPPath(dataDir) {
		t.Errorf("全局服务端应写回数据目录，得到 %q", p)
	}
	if err := config.SetMCPServerEnabled(mcpConfigPath(dataDir, proj, "only-project"), "only-project", false); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(config.ProjectMCPPath(proj)); !strings.Contains(string(b), "// 项目自带") {
		t.Errorf("写回应保留项目配置的注释:\n%s", b)
	}

	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}
	f, err = loadMCPConfig(dataDir, other)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Servers) != 2 || f.Servers["shared"].URL != "https://global.example.com/mcp" {
		t.Errorf("别的目录只该有全局服务端: %+v", f.Servers)
	}
	if _, err := os.Stat(config.ProjectMCPPath(other)); !os.IsNotExist(err) {
		t.Error("不该往项目里写 mcp.jsonc 模板")
	}
}

// 工作目录的 .sprout 就是数据目录时，不再按项目读一遍。
func TestProjectScopeSkippedWhenItIsDataDir(t *testing.T) {
	home := t.TempDir()
	dataDir := filepath.Join(home, ".sprout")
	writeSkillAt(t, filepath.Join(dataDir, "skills", "demo"), "demo")
	_, list, _, err := skillCatalog(dataDir, home, home)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Source != skills.SourceUser {
		t.Fatalf("应只按全局加载一次: %+v", list)
	}
	if _, err := loadMCPConfig(dataDir, home); err != nil {
		t.Fatal(err)
	}
}
