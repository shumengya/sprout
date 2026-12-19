package main

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/shumengya/sprout/internal/agent"
	"github.com/shumengya/sprout/internal/agent/config"
	"github.com/shumengya/sprout/internal/agent/event"
	"github.com/shumengya/sprout/internal/agent/hook"
	"github.com/shumengya/sprout/internal/agent/mcp"
	"github.com/shumengya/sprout/internal/agent/memory"
	"github.com/shumengya/sprout/internal/agent/platform"
	"github.com/shumengya/sprout/internal/agent/session"
	"github.com/shumengya/sprout/internal/agent/skills"
	"github.com/shumengya/sprout/internal/agent/subagent"
	"github.com/shumengya/sprout/internal/agent/tool"
	"github.com/shumengya/sprout/internal/agent/tool/bash"
	"github.com/shumengya/sprout/internal/agent/tool/external"
	"github.com/shumengya/sprout/internal/agent/tool/file"
	"github.com/shumengya/sprout/internal/agent/tool/powershell"
	"github.com/shumengya/sprout/internal/agent/tool/search"
	"github.com/shumengya/sprout/internal/provider/anthropic"
	"github.com/shumengya/sprout/internal/provider/google"
	"github.com/shumengya/sprout/internal/provider/openai"
	"github.com/shumengya/sprout/internal/tui"
)

// env 汇集装配所需的外部输入，测试时可以替换。
type env struct {
	getenv  func(string) string
	cwd     string
	home    string // 用户主目录；为空时不扫描 ~/.agents/skills
	version string
	now     func() time.Time
	detect  func(cfgBash, cfgPS string) platform.Shells
	http    *http.Client       // nil 表示使用 provider 的默认客户端
	retry   *agent.RetryPolicy // nil 表示使用 agent 的默认重试策略；测试用它避免真的退避等待
	effort  string             // 命令行 --effort；空表示用 models.jsonc 的 default
	// interactive 表示当前界面能向用户要输入（TUI）。为 false 时握手不声明 elicitation 与 sampling。
	interactive bool
	// remote 表示输入请求要转给 RPC 客户端（sprout serve），而不是终端界面。
	remote           bool
	workspaceChanged func(string)
}

// app 是装配好的运行时。ag 为 nil 表示当前不能对话，原因在 disabled 里。
type app struct {
	closeOnce   sync.Once
	memories    []memory.Scope
	dataDir     string
	cwd         string
	cfg         *config.File
	tools       *config.ToolsFile // /tools 面板会在后台换掉它，由 mu 保护；读用 toolsFile
	mcpCfg      *config.MCPFile
	hooks       hook.Set
	baseHooks   hook.Set
	plugins     pluginSet
	hookSession hook.Session
	prompt      *agent.PromptTemplate // SYSTEMPROMPT.md；切模型、/new 时按同一份模板重新渲染
	instr       []agent.Instruction   // AGENTS.md：启动或设置页保存时更新
	skills      []skills.Skill        // 注册表里已加载的技能；/skills 重新扫描时整体替换
	// skillCfg 是数据目录与项目的技能注册表；skillsDirty 表示改过、等待空闲时重建 agent。
	skillCfg    *skillRegistry
	skillsDirty bool
	// toolsDirty 表示 /tools 面板改过 tools.jsonc 的开关，等待空闲时重建 agent。由 mu 保护。
	toolsDirty bool
	// subagents 是可派出的子代理类型（内置 + agents/*.md），启动时读一次。
	subagents []subagent.Definition
	tasks     *agent.Subagents
	env       env
	log       *slog.Logger
	sel       config.Selection
	reg       *tool.Registry
	mcp       *mcpSet // 已连接的 MCP 服务端；没有启用任何服务端时为 nil
	// MCP 在后台连接：mcpReady 在连接流程结束时关闭，mcpCancel 在退出时中止它。
	// mu 保护后台 goroutine 与界面线程共用的字段（mcp、info），避免数据竞争。
	mu          sync.Mutex
	mcpVersions *mcp.Versions
	mcpTools    *mcp.ToolCache // 工具列表缓存（mcp-tools.json）
	// mcpAuth 是 OAuth 令牌存储（mcp-auth.json）。各服务端共用一个实例：后台刷新令牌时整份文件读改写，
	// 多个实例各自加锁会互相覆盖。
	mcpAuth    *mcp.AuthStore
	mcpChanged chan struct{} // 服务端通知工具列表变了；TUI 据此在空闲时重建 agent
	input      *mcpInput     // 服务端要用户填表或确认采样时的通道；非交互界面为 nil
	mcpReady   chan struct{}
	mcpCancel  context.CancelFunc
	key        string // 当前模型的 API Key；后台重建 agent 时要用
	ag         *agent.Agent
	rec        *session.Recorder
	info       tui.Info
	effort     string // 当前思考档位，跨 /new、/resume 保留；切模型时尽量沿用
	// contextLimit 是 /context 设置的全局上下文上限（token，0 表示不限），来自 settings.jsonc；由 mu 保护。
	contextLimit int
	// statusline 是状态栏布局，来自 statusline.jsonc。
	statusline []tui.StatusItem
	disabled   string
	notices    []string
	// modelsLoaded 是上次读取 models.jsonc 时的文件状态，modelsSeen 是热加载检查上一次看到的状态；都由 mu 保护。
	modelsLoaded, modelsSeen fileStamp
}

func (a *app) close() { a.closeOnce.Do(a.release) }

func (a *app) release() {
	if a.input != nil {
		a.input.close() // 之后到达的输入请求直接失败，不再等一个已经退出的界面
	}
	if a.mcpCancel != nil {
		a.mcpCancel() // 正在连接的服务端随请求取消，不再等它们
	}
	a.waitMCP()
	if a.tasks != nil && a.ag != nil {
		a.tasks.Stop()
	}
	a.hookSession.End(a.hooks, "other", "", a.log)
	if a.rec != nil {
		a.rec.Close()
	}
	a.mu.Lock()
	m := a.mcp
	a.mu.Unlock()
	if m != nil {
		m.Close()
	}
}

// remember 把当前的模型和档位记进 settings.jsonc，下次启动直接沿用。
// 只在用户主动切换时调用（run 模式不改）：脚本里临时 --effort 不该覆盖交互时的选择。
// 写失败只记日志，不影响本次使用。
func (a *app) remember() {
	st := config.Settings{Model: a.sel.Ref(), Effort: a.effort}
	if err := config.SaveSettings(config.SettingsPath(a.dataDir), st); err != nil {
		a.log.Warn("保存上次的选择失败", "error", err.Error())
	}
}

// buildApp 读取配置并装配 agent。
//
// 配置文件缺失/语法错误/校验失败是致命的，返回 error；
// 缺少 API Key 不是：界面照常启动并显示配置提示，只是不发起请求（app.disabled 非空）。
func buildApp(dataDir string, e env, log *slog.Logger) (*app, error) {
	return loadApp(dataDir, e, log, nil)
}

// 切换项目时保留当前模型与档位，不重复执行启动时的会话清理。
func loadApp(dataDir string, e env, log *slog.Logger, previous *app) (*app, error) {
	if log == nil { // 测试和部分调用方不传日志；之后各处直接用 a.log，不再逐个判空
		log = slog.New(slog.DiscardHandler)
	}
	path := config.ModelsPath(dataDir)
	created, err := config.EnsureTemplate(path)
	if err != nil {
		return nil, err
	}
	stamp, _ := stampOf(path) // 先取时间戳再读，读的过程中被改了，热加载还能发现
	cfg, err := config.Load(path)
	if err != nil {
		return nil, err
	}

	// tools.jsonc 决定哪些工具交给模型；缺失或为空时补上模板（默认全开）。
	toolsPath := config.ToolsPath(dataDir)
	if _, err := config.EnsureToolsTemplate(toolsPath); err != nil {
		return nil, err
	}
	toolsCfg, err := config.LoadTools(toolsPath)
	if err != nil {
		return nil, err
	}

	shells := e.detect(cfg.Shell.BashPath, cfg.Shell.PowerShellPath)
	hooks, err := config.LoadHooks(config.HooksPath(dataDir), shells)
	if err != nil {
		return nil, err
	}
	if dir := projectDir(dataDir, e.cwd); dir != "" {
		project, err := config.LoadProjectHooks(config.HooksPath(dir), shells)
		if err != nil {
			return nil, err
		}
		for event, groups := range project {
			hooks[event] = append(hooks[event], groups...)
		}
	}

	// SYSTEMPROMPT.md 是系统提示词模板；缺失或为空时补上内置模板。
	prompt, err := loadSystemPrompt(config.SystemPromptPath(dataDir))
	if err != nil {
		return nil, err
	}
	// AGENTS.md 是用户写给 agent 的说明：数据目录一份全局，工作目录各级一份项目说明。
	// 读不了只提示，不影响启动——上级目录里的文件可能根本不归当前用户管。
	instr, instrProblems := loadInstructions(dataDir, e.cwd)
	for _, d := range instr {
		log.Info("已加载 AGENTS.md", "scope", d.Scope, "path", d.Path, "bytes", len(d.Text))
	}

	// 技能是“用到才翻的手册”：启动时只扫元数据，正文由模型自己按需 read。
	// skills.jsonc 是注册表：扫描到的新技能在这里自动登记，只有注册的才交给模型。
	skillCfg, skillList, skillProblems, err := skillCatalog(dataDir, e.cwd, e.home)
	if err != nil {
		return nil, err
	}
	for _, sk := range skillList {
		log.Info("已加载技能", "name", sk.Name, "source", string(sk.Source), "path", sk.Path)
	}

	plugins, pluginProblems, err := loadPlugins(dataDir, e.cwd, shells)
	if err != nil {
		return nil, err
	}

	// 缺文件视为没有，单个服务端连不上只记提示。
	mcpCfg, err := loadMCPConfig(dataDir, e.cwd)
	if err != nil {
		return nil, err
	}
	plugins.mergeMCP(mcpCfg)

	// statusline.jsonc 决定状态栏显示哪些项、在第几行、什么颜色。
	// 缺失或为空时写模板；项目名写错是配置问题，这里只提示并退回默认布局，不挡住启动。
	statusline, statusProblems, err := loadStatusline(dataDir)
	if err != nil {
		return nil, err
	}

	// models.jsonc 里没写的窗口、输出上限和价格从 models.dev 的本地缓存补，查不到用默认值。
	// 缓存由 `sprout models update` 维护；这里不联网，缺缓存不影响启动。
	// 必须在 Selected 之前：Selection 拷贝的是 Model 值，之后再补全就补不到它身上。
	applyModelsDev(cfg, config.LoadModelsDev(dataDir), log)
	// 旧版把上次的选择记在 state.json，改名后第一次启动把它搬过来，免得丢掉用户的选择。
	if err := config.MigrateStateFile(dataDir); err != nil {
		log.Warn("迁移 state.json 失败", "error", err.Error())
	}
	statePath := config.SettingsPath(dataDir)
	if _, err := config.EnsureSettings(statePath); err != nil {
		return nil, err
	}
	saved, stateErr := config.LoadSettings(statePath)
	// 记录读不出来或记的模型已经删掉，都退回 models.jsonc 的 default：只是个便利，不该挡住启动。
	var stateProblems []string
	sel, err := cfg.Selected()
	if err != nil {
		return nil, err
	}
	restored := false
	switch {
	case previous != nil:
		sel, err = cfg.Select(previous.sel.Ref())
		if err != nil {
			return nil, err
		}
		restored, saved.Effort, e.effort = true, previous.effort, ""
	case stateErr != nil && !config.IsSettingsMissing(stateErr):
		stateProblems = append(stateProblems, fmt.Sprintf("无法读取上次的选择记录，已使用默认模型：%v", stateErr))
	case stateErr == nil && saved.Model != "":
		if s, err := cfg.Select(saved.Model); err == nil {
			sel, restored = s, true
		} else {
			stateProblems = append(stateProblems, fmt.Sprintf("上次使用的模型 %s 已不在 models.jsonc 里，已退回默认模型：%v", saved.Model, err))
		}
	}

	effort, err := startEffort(sel, e.effort, saved.Effort, restored)
	if err != nil {
		return nil, err
	}
	contextLimit, limitProblems := loadContextLimit(saved.ContextLimit)
	stateProblems = append(stateProblems, limitProblems...)

	// 自动清理旧会话：默认关闭，settings.jsonc 的 cleanupPeriodDays 打开。在启动时、还没有会话文件被打开时做；
	// 随后 -c 找“最近的会话”时自然找不到已经删掉的。
	var cleanNotices []string
	if days := saved.CleanupPeriodDays; previous == nil && stateErr == nil && days > 0 {
		removed, err := session.CleanOlder(config.SessionsDir(dataDir), e.now().AddDate(0, 0, -days), "", false)
		if err != nil {
			log.Warn("清理旧会话失败", "error", err.Error())
		}
		if len(removed) > 0 {
			log.Info("清理旧会话", "removed", len(removed), "days", days)
			cleanNotices = append(cleanNotices, fmt.Sprintf("已删除 %d 个超过 %d 天没用过的会话（settings.jsonc 的 cleanupPeriodDays）。", len(removed), days))
		}
	}

	a := &app{
		dataDir: dataDir, cwd: e.cwd, cfg: cfg, tools: toolsCfg, mcpCfg: mcpCfg, baseHooks: hooks,
		mcpTools: mcp.LoadTools(config.MCPToolsPath(dataDir)), mcpChanged: make(chan struct{}, 1),
		mcpAuth: mcp.NewAuthStore(config.MCPAuthPath(dataDir)),
		prompt:  prompt, instr: instr, skills: skillList, skillCfg: skillCfg, env: e, log: log, sel: sel, effort: effort,
		contextLimit: contextLimit, statusline: statusline, modelsLoaded: stamp, modelsSeen: stamp,
	}
	a.memories = []memory.Scope{{Base: dataDir, Label: "全局"}}
	if dir := projectDir(dataDir, e.cwd); dir != "" {
		a.memories = append(a.memories, memory.Scope{Base: dir, Label: "项目"})
	}
	if e.interactive {
		a.tasks = agent.NewSubagents(func() *agent.Agent { return a.ag })
		a.input = newMCPInput(e.remote)
	}
	a.notices = append(a.notices, statusProblems...)
	a.notices = append(a.notices, stateProblems...)
	a.notices = append(a.notices, cleanNotices...)
	a.notices = append(a.notices, instrProblems...)
	a.notices = append(a.notices, skillProblems...)
	a.notices = append(a.notices, pluginProblems...)
	subs, subagentProblems := loadSubagents(dataDir, e.cwd, cfg)
	a.subagents = subs
	a.notices = append(a.notices, subagentProblems...)
	for _, d := range a.subagents {
		if d.Source != subagent.SourceBuiltin {
			log.Info("已加载子代理定义", "name", d.Name, "source", string(d.Source), "path", d.Path)
		}
	}
	a.info = tui.Info{
		Model: sel.ModelName, Provider: sel.ProviderName + "，" + sel.Provider.Protocol,
		Cwd: e.cwd, DataDir: dataDir, Vision: sel.Model.SupportsVision(), Effort: effortLabel(sel, effort),
		ContextWindow: a.contextWindow(sel), Price: tuiPrice(sel.Model.Price),
	}
	a.installPlugins(plugins)
	a.info.Skills = a.skillInfosLocked()
	// 模型不支持工具时连 MCP 没有意义：那些工具注册了也发不下去。
	// 连接放到后台：服务端在网络那头，等它们就绪要几秒，界面不该陪着等。
	// 只要配置里有服务端就建集合，哪怕一个都没启用——/mcp 面板要把它们列出来供用户打开。
	if sel.Model.SupportsTools() && len(mcpCfg.Servers) > 0 {
		a.startMCP(mcpCfg)
	}
	reg, err := a.registerTools(shells, e)
	if err != nil {
		a.close()
		return nil, err
	}

	key, keyErr := sel.APIKey(e.getenv)
	switch {
	case keyErr != nil && created:
		a.disabled = fmt.Sprintf("已生成配置文件 %s\n请填入 API Key 后重启 sprout：%s", path, sel.KeyHint())
	case keyErr != nil:
		a.disabled = fmt.Sprintf("%v\n配置文件：%s；修改后需要重启 sprout。", keyErr, path)
	default:
		if created {
			a.notices = append(a.notices, "已生成配置文件 "+path)
		}
		a.reg = reg
		a.key = key
		a.enable(key, reg, e, log)
	}
	return a, nil
}

// registerTools 按 tools.jsonc 的开关注册工具。
//
// 开关只表达“想不想用这个工具”，不表达“本机有没有”：bash / powershell 还必须探测到可执行文件。
// 已启用但本机不可用的工具不进注册表（模型看不到），原因写进 info.Unavailable 供 /tools 展示；
// 被关掉的工具同样记一笔，让用户知道它为什么不见了。
func (a *app) registerTools(shells platform.Shells, e env) (*tool.Registry, error) {
	shellProblems := map[string]string{}
	for _, p := range shells.Problems {
		shellProblems[string(p.Kind)] = p.Reason
	}
	// 探测实现没有给出原因时（比如某个平台根本没做这项探测），也别在界面上留个空冒号。
	reason := func(kind string) string {
		if r := shellProblems[kind]; r != "" {
			return r
		}
		return "本机未检测到"
	}

	tools := a.toolsFile() // 整个注册过程用同一份配置
	reg := tool.NewRegistry()
	a.info.Tools = nil
	a.info.Unavailable = nil
	if !a.sel.Model.SupportsTools() {
		a.notices = append(a.notices, fmt.Sprintf("模型 %s 在配置中 tools=false，本次不向模型提供任何工具。", a.sel.Ref()))
		return reg, nil
	}

	add := func(t tool.Tool, detail string) error {
		// tools.jsonc 里写了 description / parameters / parallel / background 时覆盖内置值；外部工具本来就用配置值，包一层也无害。
		if entry, ok := tools.Entry(t.Name()); ok && (entry.Description != "" || len(entry.Parameters) > 0 || entry.Parallel != nil || entry.Background != nil) {
			t = tool.Decorator{Tool: t, DescriptionText: entry.Description, ParamSchema: entry.Parameters,
				ParallelOverride: entry.Parallel, BackgroundOverride: entry.Background}
			// write / edit / delete 默认不可并行，配置校验看不到这层隐含的冲突，在这里报错，免得开关静默失效。
			if entry.Background != nil && *entry.Background && !tool.Parallel(t) {
				return fmt.Errorf("tools.jsonc：%s 不可并行，不能设 background: true（后台执行的调用一定会和之后的调用重叠）", t.Name())
			}
		}
		if err := reg.Register(t); err != nil {
			return err
		}
		a.info.Tools = append(a.info.Tools, tui.ToolInfo{Name: t.Name(), Detail: detail})
		return nil
	}

	for _, name := range config.KnownTools {
		if !tools.Enabled(name) {
			// 区分“配置里根本没写这条”和“写了但关着”：前者常见于升级后才新增的内置工具，
			// 用户按提示补一条即可，不必翻模板找位置。
			if _, ok := tools.Entry(name); ok {
				a.info.Unavailable = append(a.info.Unavailable, fmt.Sprintf("%s 未启用（tools.jsonc 中设成了 enable: false）", name))
			} else {
				a.info.Unavailable = append(a.info.Unavailable,
					fmt.Sprintf("%s 未启用（tools.jsonc 里没有这个条目；加上 \"%s\": { \"enable\": true } 即可）", name, name))
			}
			continue
		}
		switch name {
		case config.ToolBash:
			if sh := shells.Bash; sh != nil {
				if err := add(bash.New(*sh, e.cwd), sh.Label+"  "+sh.Path); err != nil {
					return nil, err
				}
			} else {
				a.info.Unavailable = append(a.info.Unavailable,
					fmt.Sprintf("bash 已在 tools.jsonc 启用，但本机不可用：%s", reason(config.ToolBash)))
			}
		case config.ToolPowerShell:
			if sh := shells.PowerShell; sh != nil {
				if err := add(powershell.New(*sh, e.cwd), sh.Label+"  "+sh.Path); err != nil {
					return nil, err
				}
			} else {
				a.info.Unavailable = append(a.info.Unavailable,
					fmt.Sprintf("powershell 已在 tools.jsonc 启用，但本机不可用：%s", reason(config.ToolPowerShell)))
			}
		case config.ToolRead:
			if err := add(file.NewRead(e.cwd), "内置  按行读取文本文件"); err != nil {
				return nil, err
			}
		case config.ToolGlob, config.ToolGrep:
			if shells.Ripgrep == "" {
				a.info.Unavailable = append(a.info.Unavailable, name+" 需要 ripgrep，请安装并将 rg 加入 PATH")
				continue
			}
			if err := add(search.New(name, shells.Ripgrep, e.cwd), "内置  ripgrep  "+shells.Ripgrep); err != nil {
				return nil, err
			}
		case config.ToolWrite:
			if err := add(file.NewWrite(e.cwd), "内置  创建或覆盖文本文件"); err != nil {
				return nil, err
			}
		case config.ToolEdit:
			if err := add(file.NewEdit(e.cwd), "内置  按原文片段修改文件"); err != nil {
				return nil, err
			}
		case config.ToolDelete:
			if err := add(file.NewDelete(e.cwd), "内置  删除文件或目录（不进回收站）"); err != nil {
				return nil, err
			}
		case config.ToolAgent:
			// 子代理的工具表在每次调用时才从 reg 里筛：之后注册的外部工具和 MCP 工具同样能交给它。
			t := subagent.New(reg, slices.Concat(a.subagents, a.plugins.agents), a.spawnSubagent)
			if err := add(t, "内置  委派子代理："+strings.Join(t.Names(), "、")); err != nil {
				return nil, err
			}
		}
	}

	// 外部工具：tools.jsonc 里非内置名字的条目，按名字排序注册在内置工具之后。
	for _, name := range tools.Names() {
		if config.IsBuiltin(name) {
			continue
		}
		entry, _ := tools.Entry(name)
		x := entry.Exec
		var sh platform.Shell
		switch x.Shell {
		case config.ExecBash:
			if shells.Bash == nil {
				a.info.Unavailable = append(a.info.Unavailable,
					fmt.Sprintf("%s 需要 bash，但本机不可用：%s", name, reason(config.ToolBash)))
				continue
			}
			sh = *shells.Bash
		case config.ExecPowerShell:
			if shells.PowerShell == nil {
				a.info.Unavailable = append(a.info.Unavailable,
					fmt.Sprintf("%s 需要 powershell，但本机不可用：%s", name, reason(config.ToolPowerShell)))
				continue
			}
			sh = *shells.PowerShell
		}
		args := make([]external.Arg, len(x.Args))
		for i, a := range x.Args {
			args[i] = external.Arg{Items: a.Items, Group: a.Group}
		}
		var envs []string
		for _, k := range slices.Sorted(maps.Keys(x.Env)) {
			envs = append(envs, k+"="+expandEnv(x.Env[k], e.getenv))
		}
		t := external.New(external.Spec{
			Name: name, Description: entry.Description, Parameters: entry.Parameters,
			Shell: x.Shell, Command: x.Command, Args: args, Stdin: x.Stdin, Env: envs, TimeoutSeconds: x.TimeoutSeconds,
		}, e.cwd, sh)
		if err := add(t, "外部  "+x.Shell+"  "+x.Command); err != nil {
			return nil, err
		}
	}

	// MCP 工具排在内置与外部工具之后，名字不带前缀。内置名和 tools.jsonc 里写过的名字（含没启用的）都留给它们自己：
	// 否则 MCP 工具会占用一个关掉的内置名，还会被 add 套上那条配置的描述。撞名的规则见 registerMCPTools。
	// 集合与配置成对取：/mcp 面板会在另一个 goroutine 里换掉它们，分开取会配错版本。
	reserved := func(name string) bool {
		_, ok := tools.Entry(name)
		return ok || config.IsBuiltin(name)
	}
	set, f := a.mcpSnapshot()
	a.info.Unavailable = append(a.info.Unavailable, registerMCPTools(reg, set, f, reserved, add, a.log)...)
	return reg, nil
}

// buildAgent 用选定的模型与工具构造 agent。渲染模型切换时也走这里，保证两条路径的装配完全一致。
func (a *app) buildAgent(sel config.Selection, key string, reg *tool.Registry, rec *session.Recorder, e env, log *slog.Logger) (*agent.Agent, error) {
	system, err := a.systemPrompt(sel, reg, e)
	if err != nil {
		return nil, err
	}
	return a.newAgent(sel, key, reg, system, thinkingFor(sel, a.effort), rec, e, log, "", "")
}

// systemPrompt 按 SYSTEMPROMPT.md、AGENTS.md 和技能目录拼出系统提示词。子代理也用它，只是工具表不同。
func (a *app) systemPrompt(sel config.Selection, reg *tool.Registry, e env) (string, error) {
	_, _, full, err := a.systemParts(sel, reg, e, a.instr)
	return full, err
}

// systemParts 按拼接顺序返回系统提示词的三个阶段：模板渲染结果、追加 AGENTS.md 之后、再追加技能目录之后（完整提示词）。
// /context 用相邻两段的差估算 AGENTS.md 与技能目录各占多少。
func (a *app) systemParts(sel config.Selection, reg *tool.Registry, e env, docs []agent.Instruction) (base, withInstr, full string, err error) {
	base, err = a.prompt.Render(agent.PromptInfo{
		OS: platform.OSName(), Cwd: e.cwd, Now: e.now(), Tools: reg.Names(),
		Vision: sel.Model.SupportsVision(),
	})
	if err != nil {
		return "", "", "", err
	}
	withInstr = agent.AppendInstructions(base, docs)
	// 技能目录追加在最后：和 AGENTS.md 一样，做成模板变量会让旧模板静默失效。
	// 只列启用的：/skills 里停用的技能不该再出现在提示词里。
	_, hasRead := reg.Get(config.ToolRead)
	return base, withInstr, skills.AppendCatalog(withInstr, a.activeSkills(), hasRead), nil
}

// newAgent 用拼好的系统提示词构造 agent。rec 为 nil 表示不落盘。
func (a *app) newAgent(sel config.Selection, key string, reg *tool.Registry, system string, th agent.Thinking, rec *session.Recorder, e env, log *slog.Logger, agentID, agentType string) (*agent.Agent, error) {
	prov, err := newProvider(sel, key, e, log)
	if err != nil {
		return nil, err
	}
	var sink event.Sink
	var savePath func(string) string
	if rec != nil { // 不能直接传 nil 的 *Recorder：装进接口后不等于 nil，内核会去调用它
		sink = rec
		// 每次调用时再取路径：/new 之后记录器换了文件，完整输出要跟着新会话走。
		savePath = func(callID string) string { return session.OutputPath(rec.Path(), callID) }
	}
	var planRead tool.Tool
	if reg != nil {
		if _, ok := reg.Get(config.ToolRead); ok {
			planRead = file.NewPlanRead(e.cwd)
		}
	}
	// 子代理关联父会话。主记录器可能因 /new 或恢复而换文件，只在本轮开始时读取一次。
	parent := rec
	prompts := a.plugins.prompts
	if agentID != "" {
		prompts = nil
		parent = a.rec
	}
	var access memory.Access
	if reg != nil {
		_, access.Read = reg.Get(config.ToolRead)
		if agentID == "" {
			_, access.Write = reg.Get(config.ToolWrite)
			_, access.Edit = reg.Get(config.ToolEdit)
			_, access.Delete = reg.Get(config.ToolDelete)
		}
	}
	return agent.New(agent.Config{
		Memory: func(plan bool) string {
			current := access
			if plan {
				current = memory.Access{Read: access.Read}
			} else if rec != nil && agentID == "" {
				current.Session, _ = rec.HookIdentity()
				current.Date = e.now().Format(time.DateOnly)
			}
			text, problems := memory.Prompt(a.memories, current)
			for _, err := range problems {
				log.Warn("加载长期记忆失败", "error", err)
			}
			return text
		},
		Prompts: prompts, Hooks: a.hooks, HookSession: &a.hookSession, HookMeta: func() hook.Meta {
			meta := hook.Meta{Cwd: e.cwd, AgentID: agentID, AgentType: agentType}
			if agentID != "" && rec != nil {
				meta.AgentTranscript = rec.Path()
			}
			if parent != nil {
				meta.SessionID, meta.Transcript = parent.HookIdentity()
			}
			return meta
		},
		Provider: prov, Model: sel.ModelName, Tools: reg, PlanRead: planRead, System: system,
		MaxOutputTokens: sel.Model.MaxOutput, ContextWindow: a.contextWindow(sel),
		MaxTokensParam: sel.Model.MaxTokensParam,
		Thinking:       th,
		Vision:         sel.Model.SupportsVision(),
		Recorder:       sink, SavePath: savePath, Retry: e.retry, Logger: log,
	})
}

// enable 构造 provider、会话记录器和 agent。任何一步失败都只是让对话不可用，并说明原因。
func (a *app) enable(key string, reg *tool.Registry, e env, log *slog.Logger) {
	rec := session.NewRecorder(config.SessionsDir(a.dataDir), session.Info{
		Provider: a.sel.ProviderName, Model: a.sel.ModelName, Cwd: e.cwd,
		Tools: reg.Names(), Version: e.version,
	}, log)
	ag, err := a.buildAgent(a.sel, key, reg, rec, e, log)
	if err != nil {
		a.disabled = "无法初始化模型服务: " + err.Error()
		return
	}
	a.ag, a.rec = ag, rec
}

// newProvider 按 protocol 选择适配器。协议名已由 config 校验过，这里的 default 只防手工构造的配置。
func newProvider(sel config.Selection, key string, e env, log *slog.Logger) (agent.Provider, error) {
	p := sel.Provider
	switch p.Protocol {
	case config.ProtocolChat, config.ProtocolResponses:
		return openai.New(openai.Config{
			Protocol: p.Protocol, BaseURL: p.BaseURL, APIKey: key, HTTPClient: e.http, Logger: log,
		})
	case config.ProtocolAnthropic:
		return anthropic.New(anthropic.Config{BaseURL: p.BaseURL, APIKey: key, HTTPClient: e.http, Logger: log})
	case config.ProtocolGoogle:
		return google.New(google.Config{BaseURL: p.BaseURL, APIKey: key, HTTPClient: e.http, Logger: log})
	}
	return nil, fmt.Errorf("不支持的协议 %q", p.Protocol)
}
