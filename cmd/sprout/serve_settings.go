package main

import (
	"fmt"
	"strings"

	"github.com/shumengya/sprout/internal/agent/platform"
	"github.com/shumengya/sprout/internal/rpc"
)

// 读取当前运行时，不重新扫描磁盘，也不把服务端地址、启动参数或认证配置发给浏览器。
func (b *rpcBackend) Settings() rpc.Settings {
	a := b.a
	out := rpc.Settings{MCP: []rpc.ServerSetting{}, Skills: []rpc.SkillSetting{}, Hooks: []rpc.HookSetting{}, Instructions: []rpc.Instruction{}}
	set, cfg := a.mcpSnapshot()
	if set == nil {
		set = newMCPSet(cfg)
	}
	for _, srv := range set.servers {
		item := rpc.ServerSetting{Name: srv.Name, Scope: srv.Scope, Enabled: cfg.Servers[srv.Name].Enable,
			Version: srv.Version, Transport: "stdio", Tools: []rpc.ToolSetting{}}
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
		out.Skills = append(out.Skills, rpc.SkillSetting{Name: sk.Name, Scope: sk.Source, Path: sk.Path, Description: sk.Desc, Enabled: sk.Enabled, Broken: sk.Broken})
	}
	project := projectDir(a.dataDir, a.cwd)
	for _, h := range a.hooks.Describe() {
		scope := "插件"
		if platform.SamePath(h.Dir, a.dataDir) {
			scope = "全局"
		} else if project != "" && platform.SamePath(h.Dir, project) {
			scope = "项目"
		}
		out.Hooks = append(out.Hooks, rpc.HookSetting{Event: h.Event, Name: h.Name, Matcher: h.Matcher, Scope: scope,
			Dir: h.Dir, Async: h.Async, Sequential: h.Sequential, TimeoutMS: h.Timeout.Milliseconds()})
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
	if kind == "skill" {
		notice, err = (skillStore{a}).SetSkill(name, enabled)
	} else {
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
	if err != nil {
		return "", err
	}
	_, notes := a.applyMCP()
	return strings.Join(append([]string{notice}, notes...), "\n"), nil
}
