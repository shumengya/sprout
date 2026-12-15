package config

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
)

// ToolsTemplate 是首次运行时生成的 tools.jsonc。
//
// 规则：只有出现在这里且 "enable": true 的工具才会交给 agent。
// 没出现的工具视为未注册；写错名字会在启动时直接报错，避免拼写错误导致工具悄悄失效。
const ToolsTemplate = `// Sprout 工具配置（JSONC：支持 // 和 /* */ 注释，以及尾逗号）。
//
// 只有 enable 为 true 的工具才会被 agent 发现和调用；改成 false 或删掉条目即关闭。
// 修改后需要重启 sprout 才会生效。
//
// 每个条目可以写：
//   enable       是否启用（必填 true 才算）
//   description  给模型看的工具说明。内置工具不写则用程序自带的描述
//   parameters   参数 JSON Schema（type 必须是 object）。内置工具不写则用程序自带的参数
//   parallel     同一批调用里能否和别的调用并行。false 表示独占执行：等前面的调用结束才开始，
//                执行期间不启动别的调用。不写则用工具自己的声明：write / edit / delete 为 false，其余为 true
//   background   能否转入后台执行。true 时模型可以在调用里加 "run_in_background": true，调用立即返回，
//                模型接着做别的事，执行结束后结果自动送达；一轮要等后台任务都结束才收尾，取消这一轮也会取消它们。
//                不写则用工具自己的声明：只有 agent 为 true。不可并行的工具（parallel 为 false）不能设为 true
//   exec         外部工具的执行方式；只有非内置工具需要，内置工具写了会报错
//
// exec 的写法：
//   "shell": "bash" | "powershell" | "direct"
//   "command": 要执行的命令；bash / powershell 下是完整命令行，direct 下是可执行文件
//   "args":    仅 direct 使用，按顺序传给程序。一项也可以写成数组（参数组），见下面的 supertool 示例
//   "stdin":   可选，写给程序标准输入的内容，可含 {{参数名}}（原样代入）；适合传大段文本
//   "env":     可选，额外的环境变量，值里的 ${变量名} 展开成 sprout 自己的环境变量
//   "timeoutSeconds": 可选，默认 120，最大 600
// 命令里的 {{参数名}} 会替换成模型传入的值；bash / powershell 下会自动加引号转义。
// 引用的参数必须在 parameters.properties 里声明，写错名字启动时会报错。
//
// direct 模式下的可选参数：
//   - 一项正好是 "{{x}}" 时，x 没传就省略这一项；x 是数组就展开成多项
//   - 参数组 ["--limit", "{{limit}}"]：组里的参数都传了才出现，没传、null 或 false 时整组省略
//   - 参数组里正好是 "{{x}}" 且 x 为 true 的那项不输出，整组当开关用：["--json", "{{json}}"] 为 true 时只传 --json
{
  "tools": {
    // bash：执行一条命令或脚本，返回 stdout、stderr 和退出码。
    // Windows 上只认真实的 Git Bash / MSYS2 / Cygwin；找不到时启动会在 /tools 里说明原因。
    "bash": { "enable": true },

    // powershell：Windows 上优先 pwsh（7+），回退 Windows PowerShell 5.1。
    "powershell": { "enable": true },

    // read：读取文本文件（按行号返回，可用 offset / limit 只读一部分）或图片（附在结果里交给模型看）。
    // 内置工具的描述和参数可以在这里覆盖：写上 description / parameters 即替换程序自带的那份，
    // 不写则沿用。下例把 read 限制成“只看 Markdown”，模型只会看到这两个参数。
    "read": {
      "enable": true,
      // "description": "读取一个 Markdown 文件，按行号返回。",
      // "parameters": {
      //   "type": "object",
      //   "properties": {
      //     "path": { "type": "string", "description": "文件路径。" },
      //     "limit": { "type": "integer", "description": "最多读多少行，默认 2000。" }
      //   },
      //   "required": ["path"]
      // }
    },

    // glob 按通配符找文件，grep 搜索内容。两者都需要 PATH 中的 rg（ripgrep）。
    "glob": { "enable": true },
    "grep": { "enable": true },

    // write：写入（覆盖）文本文件，自动创建缺失的父目录。
    "write": { "enable": true },

    // edit：把文件里的 old_string 替换成 new_string，其余内容原样保留；同一文件的多处改动可用 edits 一次提交。
    // 改已有文件的局部内容时优先用它，比先 read 再整份 write 更省 token，也不会抄错别处。
    "edit": { "enable": true },

    // delete：删除文件或目录，不进回收站。目录默认只接受空目录，删非空目录要显式 recursive。
    // 不确定影响范围时先 dry_run，只统计不删。盘符根、工作目录、用户主目录及其上级一律拒绝。
    "delete": { "enable": true },

    // agent：把一块独立的工作交给子代理。子代理有自己的上下文，做完只交回一份报告，
    // 同一次回复里的多个 agent 调用并行执行；子代理不能再派子代理。
    // 它默认可以转入后台（background 为 true）：主代理先派出子代理、接着做别的，报告之后自动送达。
    // 不想让模型这样用就写 "background": false。
    // 内置 general（全部工具）与 explore（只读：read + glob + grep + shell）两种类型；
    // 自定义类型写成 Markdown 放在 <数据目录>/agents/ 或 <工作目录>/.sprout/agents/，见 docs/subagents.md。
    "agent": { "enable": true },

    // 外部工具示例：把 ls 包装成一个工具。
    // 非内置名字必须给出 description 与 exec，否则启动时报错。
    // {{path}} 会替换成模型传入的 path；bash 下自动加引号，所以路径带空格也安全。
    "ls": {
      "enable": true,
      "description": "列出目录内容，返回权限、大小和修改时间，不递归。",
      "parameters": {
        "type": "object",
        "properties": {
          "path": { "type": "string", "description": "要列出的目录，传 \".\" 表示当前工作目录。" }
        },
        "required": ["path"]
      },
      "exec": { "shell": "bash", "command": "ls -la {{path}}" }
    },

    // 不给参数的直接命令（direct 模式，不经 shell 解释）：
    // "git-status": {
    //   "enable": false,
    //   "description": "显示 git 工作区状态。",
    //   "exec": { "shell": "direct", "command": "git", "args": ["status", "--short"] }
    // },

    // 跑得久的命令可以允许转入后台，模型不必干等（timeoutSeconds 照样生效）：
    // "go-test": {
    //   "enable": false,
    //   "description": "运行 Go 单元测试，返回测试输出。",
    //   "background": true,
    //   "exec": { "shell": "direct", "command": "go", "args": ["test", "./..."], "timeoutSeconds": 600 }
    // },

    // 包装自己写的命令行工具，带可选参数、开关和标准输入。
    // 模型传 {"query": "x"} 时执行 supertool search x；
    // 传 {"query": "x", "limit": 5, "json": true, "paths": ["a", "b"]} 时执行 supertool search x --limit 5 --json a b。
    // "supertool": {
    //   "enable": false,
    //   "description": "用 supertool 在本地索引里搜索，返回匹配的文件和行。",
    //   "parameters": {
    //     "type": "object",
    //     "properties": {
    //       "query": { "type": "string", "description": "要搜索的内容" },
    //       "limit": { "type": "integer", "description": "最多返回几条，默认 20" },
    //       "json":  { "type": "boolean", "description": "为 true 时输出 JSON" },
    //       "paths": { "type": "array", "items": { "type": "string" }, "description": "只在这些路径里搜" }
    //     },
    //     "required": ["query"]
    //   },
    //   "exec": {
    //     "shell": "direct",
    //     "command": "D:/tools/supertool.exe",
    //     "args": ["search", "{{query}}", ["--limit", "{{limit}}"], ["--json", "{{json}}"], "{{paths}}"],
    //     "env": { "SUPERTOOL_TOKEN": "${SUPERTOOL_TOKEN}" }
    //   }
    // },

    // 大段文本走标准输入，不受命令行长度限制（Windows 约 32K 字符）：
    // "fmt-md": {
    //   "enable": false,
    //   "description": "格式化一段 Markdown，返回格式化后的文本。",
    //   "parameters": { "type": "object", "properties": { "text": { "type": "string" } }, "required": ["text"] },
    //   "exec": { "shell": "direct", "command": "prettier", "args": ["--parser", "markdown"], "stdin": "{{text}}" }
    // },
  },
}
`

// EnsureToolsTemplate 在 path 不存在或为空时写入模板，已有内容则原样保留。
//
// 空文件也要写：早期版本会在数据目录预建一批空的配置文件占位，空文件不是可用的配置，
// 而 LoadTools 会把空内容当成语法错误。
func EnsureToolsTemplate(path string) (created bool, err error) {
	if info, statErr := os.Stat(path); statErr == nil && info.Size() > 0 {
		return false, nil
	} else if statErr != nil && !errors.Is(statErr, fs.ErrNotExist) {
		return false, fmt.Errorf("检查工具配置失败: %w", statErr)
	}

	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return false, fmt.Errorf("创建工具配置模板失败: %w", err)
	}
	if _, err := f.WriteString(ToolsTemplate); err != nil {
		f.Close()
		return false, fmt.Errorf("写入工具配置模板失败: %w", err)
	}
	return true, f.Close()
}

// toolsTemplateMatches 供测试比较模板与仓库里的示例文件，统一换行后再比。
func toolsTemplateMatches(b []byte) bool {
	return bytes.Equal(bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n")), []byte(ToolsTemplate))
}
