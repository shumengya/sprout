package main

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/shumengya/sprout/internal/agent/config"
	"github.com/shumengya/sprout/internal/agent/hook"
	"github.com/shumengya/sprout/internal/agent/platform"
	"github.com/shumengya/sprout/internal/agent/skills"
	"github.com/shumengya/sprout/internal/agent/subagent"
	"github.com/shumengya/sprout/internal/tui"
)

// 插件只贡献运行时数据，不写入独立组件的注册表。
type pluginSet struct {
	info    []tui.PluginInfo
	prompts map[string]string
	skills  []skills.Skill
	agents  []subagent.Definition
	hooks   hook.Set
	servers map[string]config.MCPServer
}

func loadPlugins(dataDir, cwd string, shells platform.Shells) (pluginSet, []string, error) {
	list, problems, err := config.DiscoverPlugins(dataDir, projectDir(dataDir, cwd))
	if err != nil {
		return pluginSet{}, nil, err
	}
	set := pluginSet{hooks: make(hook.Set), prompts: map[string]string{}, servers: map[string]config.MCPServer{}}
	for _, p := range list {
		info := tui.PluginInfo{ID: p.ID, Name: p.Name, Version: p.Version, Author: p.Author, Description: p.Description, Root: p.Root, Registry: p.Registry, Source: scopeLabel(p.Project), Enabled: p.Enabled}
		if p.Enabled {
			warnings, err := set.loadBundle(p, shells, &info)
			problems = append(problems, warnings...)
			if err != nil {
				info.Err = err.Error()
				problems = append(problems, fmt.Sprintf("插件 %s 未加载：%v", p.ID, err))
			}
		}
		set.info = append(set.info, info)
	}
	return set, problems, nil
}

func (set *pluginSet) loadBundle(p config.Plugin, shells platform.Shells, info *tui.PluginInfo) ([]string, error) {
	hooks, err := config.LoadProjectHooks(config.HooksPath(p.Root), shells)
	if err != nil {
		return nil, err
	}
	servers, err := pluginServers(p)
	if err != nil {
		return nil, err
	}
	prefix := p.ID + ":"
	prompts := map[string]string{}
	dir := filepath.Join(p.Root, "prompts")
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	for _, file := range entries {
		if file.IsDir() || filepath.Ext(file.Name()) != ".md" {
			continue
		}
		name := strings.TrimSuffix(file.Name(), ".md")
		if name == "" || strings.ContainsAny(name, " :\t\r\n") {
			return nil, fmt.Errorf("无效的提示词文件名：%s", file.Name())
		}
		data, err := os.ReadFile(filepath.Join(dir, file.Name()))
		if err != nil {
			return nil, err
		}
		text := strings.TrimSpace(strings.TrimPrefix(string(data), "\ufeff"))
		if text == "" {
			return nil, fmt.Errorf("提示词 %s 为空", file.Name())
		}
		prompts[prefix+name] = text
	}
	list, warnings := skills.Discover([]skills.Root{{Dir: filepath.Join(p.Root, "skills"), Source: skills.SourcePlugin}})
	for i := range list {
		list[i].Name = prefix + list[i].Name
		if _, ok := prompts[list[i].Name]; ok {
			return warnings, fmt.Errorf("提示词与技能重名：%s", list[i].Name)
		}
	}
	defs, notes := subagent.Load([]subagent.Root{{Dir: filepath.Join(p.Root, "agents"), Source: subagent.SourcePlugin}})
	warnings = append(warnings, notes...)
	if err := os.MkdirAll(p.Data, 0700); err != nil {
		return warnings, err
	}
	for _, d := range defs {
		if d.Source != subagent.SourcePlugin {
			continue
		}
		d.Name = prefix + d.Name
		set.agents = append(set.agents, d)
		info.Agents = append(info.Agents, d.Name)
	}
	hooks.SetPluginEnv(p.Root, p.Data)
	for name, groups := range hooks {
		set.hooks[name] = append(set.hooks[name], groups...)
		info.Hooks += len(groups)
	}
	maps.Copy(set.servers, servers)
	maps.Copy(set.prompts, prompts)
	set.skills = append(set.skills, list...)
	info.Prompts = slices.Sorted(maps.Keys(prompts))
	info.Servers = slices.Sorted(maps.Keys(servers))
	for _, sk := range list {
		info.Skills = append(info.Skills, sk.Name)
	}
	return warnings, nil
}

func pluginServers(p config.Plugin) (map[string]config.MCPServer, error) {
	f, err := config.LoadMCP(config.MCPPath(p.Root))
	if err != nil {
		return nil, err
	}
	servers := map[string]config.MCPServer{}
	for name, s := range f.Servers {
		s.Project = p.Project
		if s.Command != "" {
			if s.Env == nil {
				s.Env = map[string]string{}
			}
			s.Env["SPROUT_PLUGIN_ROOT"], s.Env["SPROUT_PLUGIN_DATA"] = p.Root, p.Data
			if !filepath.IsAbs(s.Cwd) {
				s.Cwd = filepath.Join(p.Root, s.Cwd)
			}
		}
		servers[p.ID+":"+name] = s
	}
	return servers, nil
}

func (set pluginSet) mergeMCP(f *config.MCPFile) {
	if len(set.servers) == 0 {
		return
	}
	if f.Servers == nil {
		f.Servers = map[string]config.MCPServer{}
	}
	maps.Copy(f.Servers, set.servers)
}

func (a *app) installPlugins(set pluginSet) {
	a.plugins = set
	a.hooks = maps.Clone(a.baseHooks)
	for name, groups := range set.hooks {
		a.hooks[name] = slices.Concat(a.baseHooks[name], groups)
	}
	a.info.Plugins = set.info
}

// 由 TUI 的 switching 串行化。跨轮子代理仍可能使用旧 MCP 客户端，不中断它们。
func (a *app) reloadPlugins(id string, on bool) (string, error) {
	if a.tasks != nil && len(a.tasks.List()) != 0 {
		return "", fmt.Errorf("后台子代理仍在运行，请等结束后再重载插件")
	}
	if id != "" {
		for _, p := range a.plugins.info {
			if p.ID == id {
				if err := config.SetPluginEnabled(p.Registry, id, on); err != nil {
					return "", err
				}
				break
			}
		}
	}
	shells := a.env.detect(a.cfg.Shell.BashPath, a.cfg.Shell.PowerShellPath)
	next, notes, err := loadPlugins(a.dataDir, a.cwd, shells)
	if err != nil {
		return "", err
	}
	if len(a.plugins.servers) > 0 || len(next.servers) > 0 {
		a.waitMCP()
		old, f := a.mcpSnapshot()
		merged := &config.MCPFile{Servers: map[string]config.MCPServer{}}
		for name, s := range f.Servers {
			if _, plugin := a.plugins.servers[name]; !plugin {
				merged.Servers[name] = s
			}
		}
		next.mergeMCP(merged)
		var set *mcpSet
		if old != nil || a.sel.Model.SupportsTools() {
			set = newMCPSet(merged)
			if old != nil {
				// 只重连插件服务端。独立配置可能已由 /mcp 重新读盘，以当前配置为准。
				for name, c := range old.clients {
					if _, plugin := a.plugins.servers[name]; plugin || !merged.Servers[name].Enable {
						_ = c.Close()
					} else {
						set.clients[name] = c
					}
				}
				for i, srv := range set.servers {
					if _, plugin := next.servers[srv.Name]; !plugin {
						if j := old.find(srv.Name); j >= 0 {
							set.servers[i] = old.servers[j]
						}
					}
				}
			}
			for name := range next.servers {
				a.mcpTools.Drop(name)
			}
			versions := a.mcpVersionsLocked()
			connectMCP(context.Background(), set, &config.MCPFile{Servers: next.servers}, a.env, a.log, versions, a.specTweak())
			a.saveMCPTools()
			if err := versions.Save(); err != nil {
				a.log.Debug("写入 MCP 版本缓存失败", "error", err)
			}
		}
		a.mu.Lock()
		a.mcp, a.mcpCfg = set, merged
		a.mu.Unlock()
	}
	a.mu.Lock()
	a.installPlugins(next)
	a.skillsDirty = true
	a.mu.Unlock()
	if len(notes) > 0 {
		return strings.Join(notes, "；"), nil
	}
	return "已重新加载插件", nil
}
