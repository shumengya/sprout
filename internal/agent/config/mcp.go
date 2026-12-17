package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// MCPServerNamePattern 是 mcp.jsonc 里服务端名字的合法形式。
//
// 名字会出现在重名时的工具名（<服务端>_<工具>）和 /mcp 面板里，所以不能有空格、点号这类字符。
var MCPServerNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,31}$`)

// MCPFile 对应 mcp.jsonc 的顶层结构。
type MCPFile struct {
	Servers map[string]MCPServer `json:"servers"`
}

// MCPServer 是一个 MCP 服务端的配置。url 与 command 二选一：
// 有 url 走 Streamable HTTP，有 command 则以子进程方式走 stdio。
type MCPServer struct {
	Enable bool `json:"enable"`
	// URL 是远程 MCP 端点，例如 https://mcp.example.com/mcp。
	URL string `json:"url"`
	// Headers 是 HTTP 请求头，放认证信息等。
	Headers map[string]string `json:"headers"`
	// Command / Args / Env / Cwd 用于启动本地 stdio 服务端。
	Command string            `json:"command"`
	Args    []string          `json:"args"`
	Env     map[string]string `json:"env"`
	Cwd     string            `json:"cwd"`
	// TimeoutSeconds 是单次请求超时，默认 60，最大 600。
	TimeoutSeconds int `json:"timeoutSeconds"`
	// ExcludeTools 是不交给模型的工具名（服务端上的原始名字）。
	ExcludeTools []string `json:"excludeTools"`
	// Tools 按服务端上的原始名字覆盖工具交给模型的样子，字段与 tools.jsonc 的同名字段含义相同。
	Tools map[string]MCPToolOverride `json:"tools"`
	// OAuth 非 nil 表示这个远程服务端用 OAuth 登录（sprout mcp login <名字>）；写 {} 即可，字段都可省略。
	OAuth *MCPOAuth `json:"oauth"`
	// Project 表示这一条来自项目的 .sprout/mcp.jsonc：合并两份配置时标上，不是配置项。
	Project bool `json:"-"`
}

// MCPToolOverride 是 servers.<名字>.tools 里的一项。都可省略，省略即用服务端给的值。
type MCPToolOverride struct {
	// Name 是注册给模型的名字；不写时用服务端上的名字，重名时自动换成 <服务端>_<工具>。
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
	// Parallel / Background 与 tools.jsonc 相同：MCP 工具默认可并行、不可后台。
	Parallel   *bool `json:"parallel"`
	Background *bool `json:"background"`
}

// MCPOAuth 是 oauth 段。
type MCPOAuth struct {
	ClientID          string `json:"clientId"`
	ClientMetadataURL string `json:"clientMetadataUrl"`
	Keyring           bool   `json:"keyring"`
	// Scopes 是要申请的权限；不写时用服务端要求的。
	Scopes []string `json:"scopes"`
	// CallbackPort 是本机回调端口，默认随机；预先注册了固定 redirect_uri 的客户端需要指定。
	CallbackPort int `json:"callbackPort"`
}

// MCPPath 是 mcp.jsonc 的路径。
func MCPPath(dataDir string) string { return joinDataDir(dataDir, "mcp.jsonc") }

// ProjectMCPPath 是工作目录里项目级 mcp.jsonc 的路径，格式与数据目录那份相同。
func ProjectMCPPath(cwd string) string { return filepath.Join(cwd, ".sprout", "mcp.jsonc") }

// LoadMCP 读取并解析 mcp.jsonc（与 models.jsonc 同样的 JSONC 规则）。
//
// 文件不存在时视为“没有配置 MCP 服务端”，返回空配置而不是错误：
// MCP 是可选扩展，不该因为缺文件而让 sprout 起不来。
func LoadMCP(path string) (*MCPFile, error) {
	var f MCPFile
	if err := decodeJSONC(path, &f); err != nil {
		// decodeJSONC 用 %w 包住了 os.ReadFile 的错误，这里能认出“文件不存在”。
		if errors.Is(err, fs.ErrNotExist) {
			return &MCPFile{}, nil
		}
		return nil, err
	}
	if probs := f.problems(); len(probs) > 0 {
		return nil, &ValidationError{Path: path, Problems: probs}
	}
	return &f, nil
}

// problems 返回所有校验问题，顺序稳定。
func (f *MCPFile) problems() []string {
	var out []string
	add := func(format string, args ...any) { out = append(out, fmt.Sprintf(format, args...)) }
	for _, name := range slices.Sorted(mapKeys(f.Servers)) {
		s := f.Servers[name]
		prefix := "servers." + name
		if !MCPServerNamePattern.MatchString(name) {
			add("%s 不是合法的服务端名：只能用字母或数字开头，后接字母、数字、下划线或连字符，最长 32 个字符", prefix)
		}
		hasURL, hasCmd := strings.TrimSpace(s.URL) != "", strings.TrimSpace(s.Command) != ""
		switch {
		case hasURL && hasCmd:
			add("%s 不能同时写 url 和 command：url 走远程 HTTP，command 走本地 stdio，二选一", prefix)
		case !hasURL && !hasCmd:
			if s.Enable {
				add("%s 已启用，但没有写 url 或 command，无法连接", prefix)
			}
		}
		if hasURL {
			if msg := checkBaseURL(s.URL); msg != "" {
				add("%s.url %s", prefix, msg)
			}
		}
		if hasCmd && len(s.Args) == 0 && strings.ContainsAny(s.Command, " \t") {
			add("%s.command 包含空格：stdio 服务端不经过 shell，请把程序路径写在 command，参数写进 args", prefix)
		}
		if s.TimeoutSeconds < 0 {
			add("%s.timeoutSeconds 不能为负数", prefix)
		}
		if s.TimeoutSeconds > 600 {
			add("%s.timeoutSeconds 不能超过 600", prefix)
		}
		if s.OAuth != nil {
			if hasCmd {
				add("%s.oauth 只用于 url 服务端：stdio 服务端不经过网络，凭证请放 env", prefix)
			}
			if p := s.OAuth.CallbackPort; p < 0 || p > 65535 {
				add("%s.oauth.callbackPort 必须在 0～65535 之间", prefix)
			}
		}
		for _, t := range s.ExcludeTools {
			if strings.TrimSpace(t) == "" {
				add("%s.excludeTools 里有空字符串", prefix)
			}
		}
		renamed := map[string]string{}
		for _, remote := range slices.Sorted(mapKeys(s.Tools)) {
			o := s.Tools[remote]
			p := prefix + ".tools." + remote
			if strings.TrimSpace(remote) == "" {
				add("%s.tools 里有空的工具名", prefix)
			}
			if o.Name != "" {
				switch {
				case !ToolNamePattern.MatchString(o.Name):
					add("%s.name 不是合法的工具名：只能用字母开头，后接字母、数字、下划线或连字符，最长 64 个字符", p)
				case IsBuiltin(o.Name):
					add("%s.name 不能用内置工具名 %q", p, o.Name)
				case renamed[o.Name] != "":
					add("%s.name 与 %s 重名：%q", p, renamed[o.Name], o.Name)
				}
				renamed[o.Name] = remote
			}
			if o.Background != nil && *o.Background && o.Parallel != nil && !*o.Parallel {
				add("%s 不能同时设 background: true 和 parallel: false：后台执行的调用一定会和之后的调用重叠", p)
			}
			out = append(out, schemaProblems(p, o.Parameters)...)
		}
	}
	return out
}

// mapKeys 返回 map 的键，配合 slices.Sorted 得到稳定顺序。
func mapKeys[V any](m map[string]V) func(func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

// ServerNames 返回全部服务端名（含未启用的），按名字排序。
func (f *MCPFile) ServerNames() []string {
	names := make([]string, 0, len(f.Servers))
	for name := range f.Servers {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// EnabledServers 返回已启用的服务端名，按名字排序。
func (f *MCPFile) EnabledServers() []string {
	var out []string
	for name, s := range f.Servers {
		if s.Enable {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

// IsExcluded 报告某个服务端上的工具是否被 excludeTools 屏蔽。
func (s MCPServer) IsExcluded(tool string) bool {
	for _, t := range s.ExcludeTools {
		if strings.EqualFold(strings.TrimSpace(t), tool) {
			return true
		}
	}
	return false
}

// ToolOverride 返回 tools 里给这个工具（服务端上的原始名字）写的覆盖；和 excludeTools 一样不区分大小写。
func (s MCPServer) ToolOverride(tool string) (MCPToolOverride, bool) {
	if o, ok := s.Tools[tool]; ok {
		return o, true
	}
	for k, o := range s.Tools {
		if strings.EqualFold(k, tool) {
			return o, true
		}
	}
	return MCPToolOverride{}, false
}
