package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/shumengya/sprout/internal/agent/platform"
	"github.com/shumengya/sprout/internal/agent/subagent"
	"github.com/shumengya/sprout/internal/rpc"
)

func (b *rpcBackend) SubagentTypes() []rpc.SubagentType {
	a := b.a
	pluginScopes := make(map[string]string)
	for _, p := range a.plugins.info {
		for _, name := range p.Agents {
			pluginScopes[name] = p.Source
		}
	}
	defs := slices.Concat(a.subagents, a.plugins.agents)
	out := make([]rpc.SubagentType, 0, len(defs))
	for _, d := range defs {
		scope := scopeLabel(d.Source == subagent.SourceProject)
		if d.Source == subagent.SourcePlugin {
			scope = pluginScopes[d.Name]
		}
		out = append(out, rpc.SubagentType{Name: d.Name, Description: d.Description, Model: d.Model, Scope: scope, Source: string(d.Source)})
	}
	return out
}

// 读取当前运行时，不重新扫描磁盘，也不把服务端地址、启动参数或认证配置发给浏览器。
func (b *rpcBackend) Settings() rpc.Settings {
	a := b.a
	out := rpc.Settings{
		Tools: []rpc.RuntimeTool{}, Plugins: []rpc.PluginSetting{}, MCP: []rpc.ServerSetting{},
		Skills: []rpc.SkillSetting{}, Hooks: []rpc.HookSetting{}, Instructions: []rpc.Instruction{},
	}
	for _, tool := range (toolStore{a}).Tools() {
		out.Tools = append(out.Tools, rpc.RuntimeTool{Name: tool.Name, Builtin: tool.Builtin, Enabled: tool.Enabled, Active: tool.Active})
	}
	pluginSkills := make(map[string]string)
	for _, p := range a.plugins.info {
		for _, name := range p.Skills {
			pluginSkills[name] = p.Source
		}
		out.Plugins = append(out.Plugins, rpc.PluginSetting{
			ID: p.ID, Name: p.Name, Description: p.Description, Version: p.Version, Scope: p.Source,
			Enabled: p.Enabled, Error: p.Err, Hooks: p.Hooks, Servers: p.Servers,
			Skills: p.Skills, Prompts: p.Prompts, Agents: p.Agents,
		})
	}
	set, cfg := a.mcpSnapshot()
	if set == nil {
		set = newMCPSet(cfg)
	}
	for _, srv := range set.servers {
		item := rpc.ServerSetting{Name: srv.Name, Scope: srv.Scope, Enabled: cfg.Servers[srv.Name].Enable,
			Version: srv.Version, Transport: "stdio", Tools: []rpc.ToolSetting{}}
		if srv.Scope == "插件" {
			item.PluginScope = scopeLabel(cfg.Servers[srv.Name].Project)
		}
		if srv.URL != "" {
			item.Transport = "HTTP"
		}
		switch {
		case !a.sel.Model.SupportsTools():
			item.Status = "unsupported"
		case !item.Enabled:
			item.Status = "disabled"
		case srv.Pending && a.mcpReady != nil:
			item.Status = "connecting"
		case srv.Err != "":
			item.Status = "failed"
		case set.clients[srv.Name] == nil:
			item.Status = "disconnected"
		default:
			item.Status = "connected"
		}
		for _, tool := range srv.Tools {
			item.Tools = append(item.Tools, rpc.ToolSetting{Name: tool.Name, Enabled: tool.Enabled})
		}
		out.MCP = append(out.MCP, item)
	}
	for _, sk := range (skillStore{a}).Skills() {
		out.Skills = append(out.Skills, rpc.SkillSetting{Name: sk.Name, Scope: sk.Source, PluginScope: pluginSkills[sk.Name],
			Path: sk.Path, Description: sk.Desc, Enabled: sk.Enabled, Broken: sk.Broken})
	}
	project := projectDir(a.dataDir, a.cwd)
	for _, h := range a.hooks.Describe() {
		scope, pluginScope := "插件", ""
		if platform.SamePath(h.Dir, a.dataDir) {
			scope = "全局"
		} else if project != "" && platform.SamePath(h.Dir, project) {
			scope = "项目"
		} else {
			for _, p := range a.plugins.info {
				if platform.SamePath(h.Dir, p.Root) {
					pluginScope = p.Source
					break
				}
			}
		}
		out.Hooks = append(out.Hooks, rpc.HookSetting{Event: h.Event, Name: h.Name, Matcher: h.Matcher, Scope: scope,
			PluginScope: pluginScope, Dir: h.Dir, Async: h.Async, Sequential: h.Sequential, TimeoutMS: h.Timeout.Milliseconds()})
	}
	for _, d := range a.instr {
		out.Instructions = append(out.Instructions, rpc.Instruction{Scope: d.Scope, Path: d.Path, Text: d.Text})
	}
	return out
}

func (b *rpcBackend) SetEnabled(kind, name, tool string, enabled bool) (string, error) {
	a := b.a
	var notice string
	var err error
	switch kind {
	case "skill":
		notice, err = (skillStore{a}).SetSkill(name, enabled)
	case "tool":
		notice, err = (toolStore{a}).SetTool(name, enabled)
	case "plugin":
		found := false
		for _, item := range a.plugins.info {
			if item.ID == name {
				found = true
				break
			}
		}
		if !found {
			return "", fmt.Errorf("未注册插件 %s", name)
		}
		notice, err = a.reloadPlugins(name, enabled)
	case "mcp":
		if a.tasks != nil && len(a.tasks.List()) > 0 {
			return "", fmt.Errorf("后台子代理仍在运行，请等结束后再修改 MCP")
		}
		set, cfg := a.mcpSnapshot()
		if _, ok := cfg.Servers[name]; !ok {
			return "", fmt.Errorf("未配置 MCP 服务端 %s", name)
		}
		if set == nil && a.mcpReady != nil {
			return "", fmt.Errorf("MCP 还在连接，请稍后再试")
		}
		store := mcpStore{a}
		if tool == "" {
			if enabled && set != nil && set.clients[name] != nil {
				return "服务端已连接", nil
			}
			notice, err = store.SetServer(name, enabled)
		} else {
			if set == nil || set.clients[name] == nil {
				return "", fmt.Errorf("请先连接 MCP 服务端 %s", name)
			}
			found := false
			for _, t := range set.clients[name].Tools() {
				if t.Name == tool {
					found = true
					break
				}
			}
			if !found {
				return "", fmt.Errorf("服务端 %s 没有工具 %s", name, tool)
			}
			notice, err = store.SetTool(name, tool, enabled)
		}
	}
	return b.applySettings(notice, err)
}

func (b *rpcBackend) ReloadSettings(kind string) (string, error) {
	a := b.a
	switch kind {
	case "skills":
		return b.applySettings((skillStore{a}).Rescan())
	case "plugins":
		return b.applySettings(a.reloadPlugins("", false))
	case "mcp":
		if a.tasks != nil && len(a.tasks.List()) > 0 {
			return "", fmt.Errorf("后台子代理仍在运行，请等结束后再刷新 MCP")
		}
		if !a.sel.Model.SupportsTools() {
			return "", fmt.Errorf("当前模型不支持工具")
		}
		return b.applySettings((mcpStore{a}).Refresh())
	default:
		return "", fmt.Errorf("不支持重载 %s", kind)
	}
}

func (b *rpcBackend) applySettings(notice string, err error) (string, error) {
	if err != nil {
		return "", err
	}
	_, notes := b.a.applyMCP()
	return strings.Join(append([]string{notice}, notes...), "\n"), nil
}
