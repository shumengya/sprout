# 工具注册（tools.jsonc）

工具是否交给模型、模型看到什么描述和参数，都由数据目录下的 `tools.jsonc` 决定。
文件不存在或为空时，启动会用内置模板重建。

设计参照 pi：一个工具就是一份普通定义（名字 + 描述 + JSON Schema 参数 + 执行方式）。
区别是把「执行方式」也做成了配置，所以 `ls`、`rg` 这类工具不必写 Go 代码。

## 条目字段

```jsonc
"<工具名>": {
  "enable": true,          // 必须为 true 才注册
  "description": "...",    // 给模型看：什么时候用、做什么、边界在哪
  "parameters": { ... },   // JSON Schema，type 必须是 object
  "parallel": false,       // 可选：同一批调用里能否和别的调用并行
  "background": true,      // 可选：能否转入后台执行
  "exec": { ... },         // 外部工具的执行方式；内置工具写了会报错
}
```

- 工具名：字母开头，后接字母、数字、`_`、`-`，最长 64 字符。模型把它当函数名用。
- 没写出的工具视为**未注册**；`enable: false` 或省略 `enable` 同样不启用。
- 内置工具（`bash`、`powershell`、`read`、`glob`、`grep`、`write`、`edit`、`delete`、`agent`）由程序实现，`description` / `parameters`
  只覆盖默认值，省略即用内置值。`parameters` 同样要满足 `type: "object"`，写错启动即报错。
  `agent` 派出子代理，子代理的类型不在这里配置，见 `docs/subagents.md`；覆盖它的 `parameters` 时要保留 `prompt`、`description`、`agent`、`action` 和 `task_id` 字段名。
  `bash` / `powershell` 覆盖描述时，程序仍会在末尾追加
  当前环境的版本说明（如 PowerShell 5.1 不支持 `&&`），避免写死的描述误导模型。
- 其他名字是外部工具：必须给 `description` 与 `exec`，否则启动报错。
- 写错名字或字段在启动时直接报错并列出可用工具，不会悄悄失效。
- 手改文件后需要重启 sprout 才会生效；`/model` 切换模型时按同一份配置重建工具表。
  TUI 的 `/tools` 面板可以直接开关内置与外部工具：只改 `enable`，保留注释与排版，改完重读整份 `tools.jsonc` 并在空闲时重建 agent，不用重启。
- 模型的 `tools: false` 优先级更高：该模型下不向服务端提供任何工具。

## 并行

模型在同一次回复里发出的多个工具调用默认并行执行，最多同时 4 个（`Config.MaxParallelTools`）。
工具可以声明自己不可并行（实现 `tool.Parallelizable`，`Parallel()` 返回 false），这种调用**独占执行**：

- 等同一批里排在它前面的调用全部结束才开始；
- 执行期间不启动别的调用；
- 结束后才轮到排在它后面的调用。

内置的 `write`、`edit`、`delete` 声明为不可并行，两个调用并发改同一个文件会互相覆盖。`bash`、`powershell`、
`read`、`glob`、`grep`、`agent`、外部工具和 MCP 工具默认可并行。`tools.jsonc` 里的 `parallel` 可以覆盖工具自己的声明，
比如给会改共享状态的外部工具写 `"parallel": false`。无论怎样调度，历史里的工具结果始终按调用顺序排列。

## 后台执行

跑得久的工具可以声明**可后台**（实现 `tool.Backgroundable`，`Background()` 返回 true）。内核会在这种工具的参数 schema 末尾加一个布尔参数 `run_in_background`，模型每次调用时自己决定要不要用。参数描述要求模型默认不用：前台执行更简单可靠，只有调用明显要跑很久、而等待期间确实有别的独立工作要做时才放到后台；只是想同时做几件事时不需要它，同一次回复里的多个调用本来就并行。

- 不写或为 false：和普通工具一样前台执行，等结果。
- 为 true：调用当场返回一段占位说明（含任务编号，就是这次 tool call 的 id），真正的执行在后台继续，ReAct 循环接着请求模型。后台调用不占这一批的并行名额，但在派发顺序里照样排在前面的独占调用之后。
- 执行结束后，结果作为一条以 `[后台任务已结束：<工具>，任务编号 <id>]` 开头的用户消息送进历史。送达只发生在安全点：一批工具执行完之后（排在用户的排队输入之前），模型给出没有工具调用的回答之后，或在交互会话两轮之间。
- **交互会话中的 `agent` 例外**：任务由会话托管，主轮答完不等待；可通过 `/agents` 或 `agent` 的 `list`、`send`、`cancel` 操作管理。空闲时只收报告，不自动调用模型。详见 [子代理](subagents.md)。
- 其余后台任务属于发起它的那一轮：模型给完答案时还有后台任务没结束，这一轮就等它们，结果到了再请求一次模型。等待期间用户排队的输入会马上接进来，不必等后台任务结束。
- 取消这一轮会取消本轮发起的任务，不影响此前轮次的后台子代理；一轮出错或超过步数结束时，还在跑的后台任务被终止。它们的结果（“被取消”“被终止”加上已收集的输出）照样送进历史，模型下一轮能看到。

`run_in_background` 在执行前从参数里去掉，工具自己看不到它。不可并行的工具不能后台执行：后台调用一定会和之后的调用重叠，独占执行的承诺兑现不了。所以 `tool.Background` 同时要求可并行，`tools.jsonc` 里 `background: true` 与 `parallel: false` 同时写会报错，给默认不可并行的 `write` / `edit` / `delete` 写 `background: true` 也会在启动时报错。

内置工具里只有 `agent` 默认可后台。`tools.jsonc` 的 `background` 可以覆盖工具自己的声明：给跑得久的外部工具（测试、构建）写 `"background": true`，或者给 `agent` 写 `"background": false` 不让模型把子代理放到后台。后台结果不带图片：目前能转入后台的工具都不产出图片。

## exec

| 字段 | 说明 |
| --- | --- |
| `shell` | `bash` / `powershell` / `direct`。前两者经 shell 解释；`direct` 直接启动程序，不经 shell |
| `command` | `bash` / `powershell` 下是完整命令行；`direct` 下是可执行文件路径（也可写 `"git status --short"` 简写） |
| `args` | 仅 `direct` 使用，按顺序传给程序；每一项都可以含占位符，也可以写成数组（参数组，见下文） |
| `stdin` | 写给程序标准输入的内容，可含占位符（原样代入，不加引号）。省略时程序读到空输入。大段文本走这里，不受命令行长度限制（Windows 约 32K 字符） |
| `env` | 额外的环境变量，叠在继承的环境上；值里的 `${变量名}` 展开成 sprout 进程的环境变量，和 `mcp.jsonc` 一样，令牌不必写进配置 |
| `timeoutSeconds` | 省略取 120，最大 600 |

### 参数占位符

命令里的 `{{参数名}}` 会替换成模型传入的值：

- `bash` 下自动加单引号并转义，路径带空格、引号、`$()` 都不会被 shell 解释；
- `powershell` 下按单引号字符串转义（`'` 写成 `''`）；
- `direct` 下按原样作为独立 argv 项，不转义、不展开变量；
- 参数没传时替换成空串（`direct` 下的规则见下一节）；`parameters.required` 里列了却没传会直接报错并点名。

数组与对象类型的值按 JSON 序列化后代入。`command`、`args`、`stdin` 里引用的参数必须在 `parameters.properties` 里声明，写错名字启动时就报错，而不是执行时悄悄代入空串。

### direct 模式的可选参数

命令行工具的可选参数多是 `--flag 值` 或单独的开关，`direct` 下按这几条展开：

- 一项正好是一个占位符（如 `"{{path}}"`）：参数没传或为 `null` 时省略这一项，不传空串；值是数组时展开成多项。
- 一项写成数组就是**参数组**，如 `["--limit", "{{limit}}"]`：组里引用的参数都传了才出现；有一个没传、为 `null` 或 `false`，整组省略。
- 参数组里正好是一个占位符、值为 `true` 的那项本身不输出，整组当开关用：`["--json", "{{json}}"]` 在 `json` 为 `true` 时只传 `--json`。
- 参数组里必须有占位符，固定的参数直接写成字符串。

```jsonc
"supertool": {
  "enable": true,
  "description": "用 supertool 在本地索引里搜索，返回匹配的文件和行。",
  "parameters": {
    "type": "object",
    "properties": {
      "query": { "type": "string" },
      "limit": { "type": "integer" },
      "json":  { "type": "boolean" },
      "paths": { "type": "array", "items": { "type": "string" } }
    },
    "required": ["query"]
  },
  "exec": {
    "shell": "direct",
    "command": "D:/tools/supertool.exe",
    "args": ["search", "{{query}}", ["--limit", "{{limit}}"], ["--json", "{{json}}"], "{{paths}}"],
    "env": { "SUPERTOOL_TOKEN": "${SUPERTOOL_TOKEN}" }
  }
}
```

| 模型传入 | 执行 |
| --- | --- |
| `{"query": "x"}` | `supertool search x` |
| `{"query": "x", "limit": 5, "json": true, "paths": ["a", "b"]}` | `supertool search x --limit 5 --json a b` |
| `{"query": "x", "json": false}` | `supertool search x` |

`bash` / `powershell` 模式没有参数组：命令是一整行文本，没传的参数替换成空串。参数多、可选项多的工具用 `direct`。

参数少的命令行工具直接写进 `tools.jsonc` 就够了。工具需要多个子命令共用一份说明、返回图片或结构化结果、或者要在服务端保持状态时，再做成 MCP 服务端（见 `docs/mcp.md`）。

### 需要哪个 shell

- `exec.shell` 为 `bash` / `powershell` 时，本机必须探测到对应 shell。没有的话这个工具
  不注册，原因显示在 TUI 的 `/tools` 里，不影响其他工具。
- `direct` 不需要 shell。

## 内置工具

`bash` 和 `powershell` 失败时，模型收到的结果会对超时、常见语法或转义错误、找不到命令和连接错误附加 `hint`。建议不改写原始输出或退出码，也不自动重试命令。

`glob` 和 `grep` 需要 PATH 中的 `rg`（ripgrep），不经过 shell。旧配置可在 `/tools` 中分别启用。默认从工作目录递归查找，按 rg 的忽略规则及显式 glob 筛选。未命中会正常返回“没有匹配结果”，无效正则、路径错误等仍报告失败。输出沿用 shell 的截断、完整输出保存与取消机制。

TUI 和 WebUI 的搜索卡片先显示搜索词，再显示筛选条件和路径。`grep` 预览只显示文件名、行号和匹配行；点击卡片标题可展开查看原始路径和换行显示的长行。要查看命中位置的上下文，可让模型用 `read` 读取对应文件和行段。

`bash` 和 `powershell` 可用 `stdin` 一次性传入 UTF-8 文本，不额外添加换行，不连接用户终端。省略时命令读到 EOF。让程序从标准输入读脚本，可避免多层引号转义，例如：

```json
{"command":"uv run python -X utf8 -","stdin":"name = 'Sprout'\nprint(f'你好，{name}')"}
```

`stdin` 和其他调用参数一样会显示在工具卡片中并保存在会话里，不要用来传密钥。

`write` 的 `content` 和 `edit` 每条修改的 `new_string` 必须显式传字符串。空字符串表示写空文件或删除匹配片段；漏传或传 `null` 都会拒绝整次写入。

| 工具 | 参数 | 说明 |
| --- | --- | --- |
| `bash` | `command`、`stdin`、`timeout_seconds` | 执行 bash 命令；Windows 上需要真实的 Git Bash / MSYS2 / Cygwin |
| `glob` | `pattern`、`path` | 按通配符查找文件，如 `{"pattern":"**/*_test.go","path":"internal"}` |
| `grep` | `pattern`、`path`、`glob`、`literal`、`ignore_case` | 按行搜索正则，返回文件名与行号；如 `{"pattern":"New(","literal":true,"glob":"*.go"}` |
| `powershell` | `command`、`stdin`、`timeout_seconds` | 执行 PowerShell 命令；优先 `pwsh` 7+，回退 5.1 |
| `read` | `path`、`offset`、`limit` | 按行读文本文件：默认从第 1 行读 2000 行，行号随内容返回。文件头是图片时（png / jpeg / gif / webp，不看扩展名）按识图的缩放规则作为图片附在结果里，结果文本写明是否缩小过；当前模型没标 `vision` 时模型只看到占位说明 |
| `write` | `path`、`content` | 创建或覆盖文本文件，自动建父目录，先写临时文件再原子替换。结果写明新增、删除了多少行；界面的工具卡片显示带行号的 diff（覆盖前原文是二进制或超过 10MB 时没有 diff） |
| `edit` | `path`、`old_string`、`new_string`、`replace_all`、`edits` | 把文件里的一段原文换成新内容：默认要求唯一匹配，匹配到多处或找不到都报错且不改文件；`replace_all` 替换全部。同一文件的多处改动放进 `edits`（每项含 `old_string`、`new_string`、`replace_all`）一次提交：每条都对照修改前的原文定位，彼此不能重叠，任何一条失败整批不写入，报错指出第几条；`edits` 与顶层 `old_string` / `new_string` 只能用一种。保留原换行符风格与权限。结果写明新增、删除了多少行；界面的工具卡片显示带行号的 diff |
| `delete` | `path`、`recursive`、`dry_run` | 删除文件或目录，不进回收站。空目录可直接删，非空目录必须 `recursive: true`（否则报错并给出文件数、目录数与总大小）；`dry_run: true` 只统计不删。符号链接只删链接本身；Windows 只读文件先去掉只读位。磁盘根目录、工作目录及其上级、用户主目录及其上级一律拒绝 |

## 示例

包装 `ls`：

```jsonc
"ls": {
  "enable": true,
  "description": "列出目录内容，返回权限、大小和修改时间，不递归。",
  "parameters": {
    "type": "object",
    "properties": { "path": { "type": "string", "description": "要列出的目录" } },
    "required": ["path"]
  },
  "exec": { "shell": "bash", "command": "ls -la {{path}}" }
}
```

包装一个不需要 shell 的程序：

```jsonc
"git-status": {
  "enable": true,
  "description": "显示 git 工作区状态。",
  "exec": { "shell": "direct", "command": "git", "args": ["status", "--short"] }
}
```

覆盖内置工具的描述与参数（不需要 `exec`）：

```jsonc
"write": {
  "enable": true,
  "description": "只允许写工作目录下的 .md 文件。",
  "parameters": {
    "type": "object",
    "properties": { "path": { "type": "string" }, "content": { "type": "string" } },
    "required": ["path", "content"]
  }
}
```

注意：覆盖 `parameters` 只改变模型看到的 schema，**不会**让工具本身拒绝其他参数——
约束执行行为仍要改代码。这是当前实现的边界，不是沙箱。

模板与 `examples/tools.example.jsonc` 由测试保证一致。

## 与 MCP 工具的关系

MCP 服务端提供的工具和这里的工具是同等的：走同一张注册表，名字同样不带前缀（如 `web_search`），也能改名、改描述与参数、声明 `parallel` / `background`。区别只在配置写在哪：

- MCP 工具的开关、屏蔽与覆盖写在 `mcp.jsonc` 那个服务端下（`enable`、`excludeTools`、`tools`，见 `docs/mcp.md`「工具」），`tools.jsonc` 管不到它们。
- 内置工具名和 `tools.jsonc` 里写过的名字（含没启用的）优先；MCP 工具和它们或彼此重名时改叫 `<服务端>_<工具>`。
- 模型 `tools=false` 时不连接任何 MCP 服务端。
