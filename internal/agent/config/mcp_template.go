package config

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
)

// MCPTemplate 是首次运行时生成的 mcp.jsonc。
// examples/mcp.example.jsonc 必须与它逐字一致，由 mcp_test.go 保证。
//
// 模板里一个服务端都不启用：探测失败的远程服务会让每次启动都多等一轮超时，
// 用户想接什么自己打开注释即可。
const MCPTemplate = `// Sprout MCP 配置（JSONC：支持 // 和 /* */ 注释，以及尾逗号）。
// 改完之后在 TUI 里按 /mcp 面板的 r 重连即可生效，不必重启；面板里也能开关服务端和工具。
//
// MCP（Model Context Protocol）让 agent 用上外部服务端提供的工具。
// 每个服务端二选一：
//   url      远程端点，走 Streamable HTTP
//   command  本地程序，以子进程方式启动，走 stdio（args / env / cwd 配合）
//
// 每个服务端可以写：
//   enable         是否启用（必须显式写 true）
//   timeoutSeconds 单次请求超时，默认 60，最大 600
//   headers        远程服务端的请求头，用来放令牌等
//   oauth          远程服务端用 OAuth 登录：写 {} 后运行 sprout mcp login <服务端名>；
//                  可选 clientId、clientMetadataUrl（CIMD 文档 HTTPS 地址）、scopes、callbackPort；
//                  keyring: true 在下次登录时用系统钥匙串保护令牌，详见 docs/mcp.md
//   excludeTools   不交给模型的工具名（服务端上的原始名字）
//   tools          按服务端上的原始名字逐个调整工具，可写：
//                    name         注册给模型的名字（不写就用原名）
//                    description  给模型看的说明，替换服务端给的
//                    parameters   参数 JSON Schema（type 必须是 object），只改模型看到的，不约束服务端
//                    parallel     false 表示独占执行，不和同一批别的调用重叠（默认 true）
//                    background   true 表示模型可以把调用转入后台（默认 false；不能和 parallel: false 同时写）
//
// 服务端的工具和内置工具一样，直接用服务端上的名字注册给模型（如 web_search），不加前缀。
// 几个服务端有同名工具，或和内置工具、tools.jsonc 里的名字重名时，这些工具都改叫 <服务端名>_<工具名>
// （如 exa 与 parallel 都有 web_search 时，分别叫 exa_web_search、parallel_web_search）；
// 想要别的名字就在 tools 里写 name。/tools 里能看到每个工具最终的名字和来源。
//
// 项目里还可以放一份 <项目>/.sprout/mcp.jsonc，格式相同，只在那个目录启动时生效；
// 同名服务端以项目的为准，面板里的开关写回服务端所在的那份。
{
  "servers": {
    // 远程服务端示例：接一个托管式的搜索服务。
    // "tavily": {
    //   "enable": true,
    //   "url": "https://mcp.example.com/mcp",
    //   "headers": { "Authorization": "Bearer 你的令牌" },
    //   "timeoutSeconds": 60,
    //   "excludeTools": ["tavily_crawl"],
    //   "tools": {
    //     "tavily_search": { "name": "web_search" },
    //     "tavily_extract": { "background": true }
    //   }
    // },

    // 需要 OAuth 登录的远程服务端：配置好后运行 sprout mcp login github 在浏览器里授权。
    // "github": {
    //   "enable": true,
    //   "url": "https://api.example.com/mcp",
    //   "oauth": {}
    // },

    // 本地服务端示例：npx 启动的社区服务端。apiKey 这类机密建议放在 env 里，
    // 用 ${环境变量名} 引用当前进程的环境变量，避免明文写进配置文件。
    // "filesystem": {
    //   "enable": true,
    //   "command": "npx",
    //   "args": ["-y", "@modelcontextprotocol/server-filesystem", "D:/work"],
    //   "env": { "API_KEY": "${MY_API_KEY}" }
    // }
  }
}
`

// EnsureMCPTemplate 在 path 不存在或为空时写入模板，已有内容则原样保留。
func EnsureMCPTemplate(path string) (created bool, err error) {
	if info, statErr := os.Stat(path); statErr == nil && info.Size() > 0 {
		return false, nil
	} else if statErr != nil && !errors.Is(statErr, fs.ErrNotExist) {
		return false, fmt.Errorf("检查 MCP 配置失败: %w", statErr)
	}

	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return false, fmt.Errorf("创建 MCP 配置模板失败: %w", err)
	}
	if _, err := f.WriteString(MCPTemplate); err != nil {
		f.Close()
		return false, fmt.Errorf("写入 MCP 配置模板失败: %w", err)
	}
	return true, f.Close()
}

// mcpTemplateMatches 供测试比较模板与仓库里的示例文件，统一换行后再比。
func mcpTemplateMatches(b []byte) bool {
	return bytes.Equal(bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n")), []byte(MCPTemplate))
}
