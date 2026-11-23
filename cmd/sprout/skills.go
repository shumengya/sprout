package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/shumengya/sprout/internal/agent/config"
	"github.com/shumengya/sprout/internal/agent/skills"
	"github.com/shumengya/sprout/internal/tui"
)

// agentSkillRoots 返回 .agents/skills 的位置。scanAgents 关闭时这些目录下的技能一律不加载，
// 所以需要单独算一份来判断某个已注册的技能是不是被开关挡住的。
func agentSkillRoots(cwd, home string) []string {
	var roots []string
	if filepath.IsAbs(cwd) {
		roots = append(roots, filepath.Join(cwd, ".agents", "skills"))
	}
	if home != "" {
		roots = append(roots, filepath.Join(home, ".agents", "skills"))
	}
	return roots
}

// underDir 报告 path 是否落在 root 目录之内（含 root 本身）。
func underDir(path, root string) bool {
	if root == "" {
		return false
	}
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// skillRoots 返回要扫描的技能目录，按优先级从高到低排列：靠前的先被采用，
// 同名技能后出现的被遮蔽（内容完全相同则静默跳过）。
//
// 扫到的新技能会被自动登记进 skills.jsonc（注册才生效）。.agents/skills 只在
// scanAgents 开启时扫：那是别的 agent 客户端的目录，用户可以整体关掉。
func skillRoots(dataDir, cwd, home string, scanAgents bool) []skills.Root {
	var roots []skills.Root
	add := func(dir string, src skills.Source) {
		if dir != "" {
			roots = append(roots, skills.Root{Dir: dir, Source: src})
		}
	}
	if projectDir(dataDir, cwd) != "" {
		add(filepath.Join(cwd, ".sprout", "skills"), skills.SourceProject)
	}
	add(filepath.Join(dataDir, "skills"), skills.SourceUser)
	if scanAgents {
		if projectDir(dataDir, cwd) != "" {
			add(filepath.Join(cwd, ".agents", "skills"), skills.SourceProject)
		}
		if home != "" {
			add(filepath.Join(home, ".agents", "skills"), skills.SourceUser)
		}
	}
	return roots
}

// sourceFor 判断技能目录属于哪一处扫描位置，都不匹配时算自定义（手动注册的路径）。
func sourceFor(dir, dataDir, cwd, home string, scanAgents bool) skills.Source {
	for _, r := range skillRoots(dataDir, cwd, home, scanAgents) {
		if underDir(dir, r.Dir) {
			return r.Source
		}
	}
	return skills.SourceExtra
}

// skillRegistry 是两份技能注册表合起来的视图。项目的 <工作目录>/.sprout/skills.jsonc 登记项目里的技能
// （.sprout/skills 与 .agents/skills），只在这个目录启动时生效，可以随项目提交；数据目录的 skills.jsonc
// 登记全局技能和用户手动注册的路径。同名时项目的优先。
type skillRegistry struct {
	global, project *config.SkillsFile
	globalPath      string
	projectPath     string // 空串表示没有项目级（见 projectDir）
}

// loadSkillRegistry 读取两份注册表。项目注册表不存在时是空表，等扫到项目技能再生成。
func loadSkillRegistry(dataDir, cwd string) (*skillRegistry, error) {
	r := &skillRegistry{globalPath: config.SkillsPath(dataDir), project: &config.SkillsFile{}}
	var err error
	if r.global, err = config.LoadSkills(r.globalPath); err != nil {
		return nil, err
	}
	if projectDir(dataDir, cwd) != "" {
		r.projectPath = config.ProjectSkillsPath(cwd)
		if r.project, err = config.LoadSkills(r.projectPath); err != nil {
			return nil, err
		}
	}
	return r, nil
}

// Entry 返回技能的注册信息，项目注册表优先。
func (r *skillRegistry) Entry(name string) (config.SkillEntry, bool) {
	if e, ok := r.project.Entry(name); ok {
		return e, true
	}
	return r.global.Entry(name)
}

// ScansAgents 只看数据目录的 skills.jsonc：它是用户对别的 agent 客户端目录的整体开关，不随项目变。
func (r *skillRegistry) ScansAgents() bool { return r.global.ScansAgents() }

// pathOf 返回登记 name 的那份注册表，面板改开关时写回它。
func (r *skillRegistry) pathOf(name string) string {
	if _, ok := r.project.Entry(name); ok {
		return r.projectPath
	}
	return r.globalPath
}

// resolveSkillDir 把注册表里的 path 换成绝对路径：相对路径按注册表所在目录解析。
func resolveSkillDir(p, base string) string {
	if filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(base, p)
}

// legacyProjectSkill 报告数据目录注册表里的 dir 是不是某个项目的技能（<项目>/.sprout/skills 或
// <项目>/.agents/skills 之下）。旧版把扫到的项目技能也登记进了全局注册表，换个目录启动照样加载；
// 现在这些条目一律不加载，所属项目里由项目注册表重新登记（沿用原来的开关）。
func legacyProjectSkill(dir, dataDir, home string) bool {
	if underDir(dir, filepath.Join(dataDir, "skills")) || (home != "" && underDir(dir, filepath.Join(home, ".agents", "skills"))) {
		return false
	}
	for d := filepath.Clean(dir); ; {
		parent := filepath.Dir(d)
		if parent == d {
			return false
		}
		if strings.EqualFold(filepath.Base(d), "skills") {
			switch strings.ToLower(filepath.Base(parent)) {
			case ".agents":
				return true
			case ".sprout":
				// 数据目录也常叫 .sprout（data/.sprout、~/.sprout，可能是切换前的那个）：它总有 models.jsonc，项目的没有。
				if _, err := os.Stat(filepath.Join(parent, "models.jsonc")); err != nil {
					return true
				}
			}
		}
		d = parent
	}
}

// skillCatalog 扫描技能目录、把新发现的技能登记进注册表，再按注册表加载。
//
// 只有注册表里的技能才生效：项目里新出现的技能登记进项目注册表（相对路径），数据目录 skills/ 与
// ~/.agents/skills 里的登记进数据目录的，用户手动注册的任意路径则原样加载。返回值里的 problems
// 是需要告知用户、但不影响启动的问题（遮蔽、解析失败、被开关挡住等）。
func skillCatalog(dataDir, cwd, home string) (reg *skillRegistry, list []skills.Skill, problems []string, err error) {
	path := config.SkillsPath(dataDir)
	// 数据目录可能还不存在（首次运行、测试里的临时目录），先建出来再写模板。
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, nil, nil, err
	}
	if _, err := config.EnsureSkillsTemplate(path); err != nil {
		return nil, nil, nil, err
	}
	// 数据目录下的技能目录预先建好，用户知道该往哪放；建不了不影响启动。
	if err := os.MkdirAll(filepath.Join(dataDir, "skills"), 0o755); err != nil {
		problems = append(problems, "无法创建技能目录 "+filepath.Join(dataDir, "skills")+"："+err.Error())
	}
	cfg, err := config.LoadSkills(path)
	if err != nil {
		return nil, nil, nil, err
	}

	discovered, scanProblems := skills.Discover(skillRoots(dataDir, cwd, home, cfg.ScansAgents()))
	problems = append(problems, scanProblems...)

	// 旧版的 "disabled": [...] 迁移成注册表：仍在磁盘上的技能照旧登记，禁用状态保留。
	// 项目技能不进全局注册表，留给下面登记进项目注册表。
	if len(cfg.Legacy) > 0 && len(cfg.Skills) == 0 {
		migrated := &config.SkillsFile{Skills: make(map[string]config.SkillEntry, len(discovered))}
		for _, sk := range discovered {
			if sk.Source == skills.SourceProject {
				continue
			}
			off := slices.ContainsFunc(cfg.Legacy, func(n string) bool { return strings.EqualFold(strings.TrimSpace(n), sk.Name) })
			migrated.Skills[sk.Name] = config.SkillEntry{Path: sk.Dir, Enable: !off}
		}
		if err := config.WriteSkills(path, migrated); err != nil {
			return nil, nil, nil, err
		}
		problems = append(problems, "skills.jsonc 已从旧的禁用列表迁移为注册表格式")
	}

	if reg, err = loadSkillRegistry(dataDir, cwd); err != nil {
		return nil, nil, nil, err
	}
	// 新发现的技能自动登记；已有条目不覆盖（用户可能改过路径或开关）。
	added := 0
	for _, sk := range discovered {
		target, dir, enable := reg.globalPath, sk.Dir, true
		if sk.Source == skills.SourceProject {
			if _, ok := reg.project.Entry(sk.Name); ok {
				continue
			}
			target = reg.projectPath
			// 存相对路径：项目注册表会随仓库提交，绝对路径换台机器就失效。
			if rel, err := filepath.Rel(filepath.Dir(target), sk.Dir); err == nil {
				dir = rel
			}
			// 旧版登记在全局注册表里的同一个技能，沿用它的开关。
			if e, ok := reg.global.Entry(sk.Name); ok && strings.EqualFold(filepath.Clean(resolveSkillDir(e.Path, dataDir)), filepath.Clean(sk.Dir)) {
				enable = e.Enable
			}
			if _, err := config.EnsureProjectSkillsTemplate(target); err != nil {
				problems = append(problems, "无法创建项目技能注册表 "+target+"："+err.Error())
				continue
			}
		} else if _, ok := reg.global.Entry(sk.Name); ok {
			continue
		}
		ok, err := config.AddSkill(target, sk.Name, dir)
		if err == nil && ok && !enable {
			err = config.SetSkillEnabled(target, sk.Name, false)
		}
		if err != nil {
			problems = append(problems, "自动注册技能 "+sk.Name+" 失败："+err.Error())
			continue
		}
		if ok {
			added++
		}
	}
	if added > 0 {
		if reg, err = loadSkillRegistry(dataDir, cwd); err != nil {
			return nil, nil, nil, err
		}
	}

	// 按注册表逐个加载，项目的在前。名字以注册名为准：面板、开关和提示词里的名字必须一致。
	agents := agentSkillRoots(cwd, home)
	byName := make(map[string]skills.Skill, len(discovered))
	for _, sk := range discovered {
		byName[sk.Name] = sk
	}
	load := func(name string, e config.SkillEntry, project bool) {
		dir := strings.TrimSpace(e.Path)
		switch {
		case dir == "":
			sk, ok := byName[name]
			if !ok {
				problems = append(problems, fmt.Sprintf("技能 %q 没有写 path，扫描位置里也没找到", name))
				return
			}
			dir = sk.Dir
		case project:
			dir = resolveSkillDir(dir, filepath.Dir(reg.projectPath))
		default:
			dir = resolveSkillDir(dir, dataDir)
		}
		if !project && legacyProjectSkill(dir, dataDir, home) {
			return
		}
		if !reg.ScansAgents() && slices.ContainsFunc(agents, func(root string) bool { return underDir(dir, root) }) {
			// scanAgents 是用户自己关的，跳过不算问题，不提示：.agents 下常有十来个技能，逐个提示会刷满一屏。
			return
		}
		src := skills.SourceProject
		if !project {
			src = sourceFor(dir, dataDir, cwd, home, reg.ScansAgents())
		}
		sk, warns, loadErr := skills.Load(dir, src)
		problems = append(problems, warns...)
		if loadErr != nil {
			problems = append(problems, fmt.Sprintf("技能 %q 未加载：%v", name, loadErr))
			return
		}
		if sk.Name != name {
			problems = append(problems, fmt.Sprintf("技能注册名 %q 与 SKILL.md 里的 name %q 不一致，以注册名为准", name, sk.Name))
			sk.Name = name
		}
		list = append(list, sk)
	}
	for _, name := range reg.project.Names() {
		load(name, reg.project.Skills[name], true)
	}
	for _, name := range reg.global.Names() {
		// 项目里登记了同名技能就用项目的；两边目录里都有时扫描阶段已经提示过遮蔽。
		if _, ok := reg.project.Entry(name); !ok {
			load(name, reg.global.Skills[name], false)
		}
	}
	return reg, list, problems, nil
}

// skillInfos 把技能转成界面用的形状。带上路径是为了让 TUI 认出
// “模型正在读某个技能的正文”，在对话区标出来；Enabled 来自注册表的开关。
func skillInfos(list []skills.Skill, cfg *skillRegistry) []tui.SkillInfo {
	if len(list) == 0 {
		return nil
	}
	out := make([]tui.SkillInfo, len(list))
	for i, sk := range list {
		e, _ := cfg.Entry(sk.Name)
		out[i] = tui.SkillInfo{
			Name: sk.Name, Path: sk.Path, Desc: sk.Description,
			Source: scopeLabel(sk.Source == skills.SourceProject), Enabled: e.Enable,
		}
	}
	return out
}

// activeSkills 返回启用的技能；系统提示词里只列这些。
func (a *app) activeSkills() []skills.Skill {
	a.mu.Lock()
	list, cfg := a.skills, a.skillCfg
	a.mu.Unlock()
	out := make([]skills.Skill, 0, len(list))
	for _, sk := range list {
		if e, ok := cfg.Entry(sk.Name); ok && e.Enable {
			out = append(out, sk)
		}
	}
	return out
}

// skillInfosLocked 按当前注册表生成展示信息。
func (a *app) skillInfosLocked() []tui.SkillInfo {
	a.mu.Lock()
	list, cfg := a.skills, a.skillCfg
	a.mu.Unlock()
	return skillInfos(list, cfg)
}

// commitSkills 在锁内换上一批技能与注册表，供面板操作使用。
func (a *app) commitSkills(cfg *skillRegistry, list []skills.Skill) {
	a.mu.Lock()
	a.skills, a.skillCfg, a.skillsDirty = list, cfg, true
	a.mu.Unlock()
}

// reloadSkills 重新扫描并加载注册表，结果写回 app。
func (a *app) reloadSkills() (problems []string, err error) {
	cfg, list, problems, err := skillCatalog(a.dataDir, a.cwd, a.env.home)
	if err != nil {
		return nil, err
	}
	a.commitSkills(cfg, list)
	return problems, nil
}

// skillStore 把 app 适配成 tui.SkillPanel。
//
// 操作在 tea.Cmd 的 goroutine 里跑；完成后由 TUI 在空闲时调 applyMCP 重建 agent，
// 因为技能目录是系统提示词的一部分，改完必须重造 agent 才生效。
type skillStore struct{ a *app }

var _ tui.SkillPanel = skillStore{}

func (s skillStore) Skills() []tui.SkillInfo { return s.a.skillInfosLocked() }

// ScanAgents 报告是否加载 .agents/skills 下的技能。
func (s skillStore) ScanAgents() bool {
	s.a.mu.Lock()
	defer s.a.mu.Unlock()
	return s.a.skillCfg.ScansAgents()
}

// Trigger 手动触发一个技能：按名字找到已启用的技能，读出正文组成一条提问。
// 输入里的名字不是注册技能时返回 tui.ErrUnknownSkill，由 TUI 决定按普通提问处理。
func (s skillStore) Trigger(name, task string) (string, error) {
	a := s.a
	a.mu.Lock()
	list, cfg := a.skills, a.skillCfg
	a.mu.Unlock()

	var found *skills.Skill
	for i := range list {
		if list[i].Name == name {
			found = &list[i]
			break
		}
	}
	if found == nil {
		// 名字大小写不同也算同一个：技能名规范是小写，但用户手打时未必记得。
		for i := range list {
			if strings.EqualFold(list[i].Name, name) {
				found = &list[i]
				break
			}
		}
	}
	if found == nil {
		return "", tui.ErrUnknownSkill
	}
	if e, ok := cfg.Entry(found.Name); !ok || !e.Enable {
		return "", fmt.Errorf("技能 %s 已停用，用 /skills 打开后再试", found.Name)
	}
	body, err := skills.Body(*found)
	if err != nil {
		return "", err
	}
	return skills.Invocation(*found, body, task), nil
}

// SetSkill 启用或停用一个已注册的技能：写回 skills.jsonc。技能文件本身不动。
func (s skillStore) SetSkill(name string, enable bool) (string, error) {
	a := s.a
	a.mu.Lock()
	path := a.skillCfg.pathOf(name)
	a.mu.Unlock()
	if err := config.SetSkillEnabled(path, name, enable); err != nil {
		return "", err
	}
	cfg, err := loadSkillRegistry(a.dataDir, a.cwd)
	if err != nil {
		return "", err
	}
	a.commitSkills(cfg, a.skillList())
	action := "启用"
	if !enable {
		action = "停用"
	}
	return fmt.Sprintf("已%s技能 %s，下一轮对话生效", action, name), nil
}

// SetScanAgents 打开或关闭 .agents/skills 的自动加载，并立即重新扫描。
func (s skillStore) SetScanAgents(on bool) (string, error) {
	a := s.a
	if err := config.SetScanAgents(config.SkillsPath(a.dataDir), on); err != nil {
		return "", err
	}
	problems, err := a.reloadSkills()
	if err != nil {
		return "", err
	}
	notice := "已关闭 .agents/skills 的自动加载，其中的技能不再交给模型"
	if on {
		notice = "已开启 .agents/skills 的自动加载"
	}
	for _, p := range problems {
		notice += "\n" + p
	}
	return notice, nil
}

// Rescan 重新扫描技能目录：新技能自动注册，删掉的照旧留在注册表里。
func (s skillStore) Rescan() (string, error) {
	a := s.a
	problems, err := a.reloadSkills()
	if err != nil {
		return "", err
	}
	enabled := 0
	for _, sk := range a.skillInfosLocked() {
		if sk.Enabled {
			enabled++
		}
	}
	notice := fmt.Sprintf("已重新扫描技能：共 %d 个，启用 %d 个", len(a.skillInfosLocked()), enabled)
	for _, p := range problems {
		notice += "\n" + p
	}
	return notice, nil
}

// skillList 返回锁内的技能列表副本。
func (a *app) skillList() []skills.Skill {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]skills.Skill(nil), a.skills...)
}
