# Agent Hook：hook.jsonc

Hook 不需要安装插件。运行 `sprout datadir` 确认数据目录，启动对话时 Sprout 会在这里生成默认不执行命令的 `hook.jsonc`（缺失或零字节时）。[配置模板](../examples/hook.example.jsonc) 支持注释与尾逗号，修改配置后重启生效。只读数据目录这一份，**不会自动执行工作目录 `.sprout/hook.jsonc` 里的命令**。不要把不可信的仓库指定为数据目录。

TUI、`sprout run`、`sprout serve`、WebUI 都在 Agent 内核运行 Hook。主代理和子代理共用配置；子代理有独立的 `turn_id`，用 `agent_id` 关联父代理的派出调用。会话恢复只重放事件，不重新执行 Hook。

## 示例：阻止直接编辑生成文件

在数据目录创建 `hooks/check.ps1`，下面的例子使用 PowerShell 7。命令只读取 stdin，不把模型提供的参数拼成可执行代码。

```powershell
$ErrorActionPreference = 'Stop'
[Console]::InputEncoding = [Text.UTF8Encoding]::new($false)
[Console]::OutputEncoding = [Text.UTF8Encoding]::new($false)
$ev = [Console]::In.ReadToEnd() | ConvertFrom-Json
if ($ev.tool.arguments.path -like '*.generated.go') {
    @{ action = 'deny'; reason = '请改生成器模板，不要直接编辑生成文件。' } | ConvertTo-Json -Compress
}
```

在 `hook.jsonc` 中注册：

```jsonc
{
  "hooks": {
    "BeforeTool": [
      {
        "matcher": "write|edit",
        "command": "pwsh",
        "args": ["-NoProfile", "-NonInteractive", "-File", "./hooks/check.ps1"],
        "timeout": 5000
      }
    ]
  }
}
```

匹配时本次工具不会启动，模型收到拒绝原因，可以继续选择其他办法。不匹配时脚本正常退出、stdout 为空，工具照常执行。这里仅检查 `write`、`edit` 的 `path`，不能限制其他工具或本地进程，不是权限系统。

## 配置与执行

每个事件对应一个数组，按书写顺序执行。`command` 是可执行文件，裸名称按 PATH 查找，显式相对路径相对数据目录。`args` 是字符串数组，原样传递，不经过 shell，不插值。脚本须显式指定解释器。命令的工作目录是**数据目录**，要访问项目请读取 stdin 的 `cwd`。

- `enable` 省略时为 `true`，设为 `false` 暂停该条规则。清空数组可禁用整个事件。
- `matcher` 仅用于工具事件，是匹配**完整注册工具名**的 Go 正则（区分大小写），如 `write|edit`、`git_.*`。省略、空串或 `*` 表示全部。MCP 使用实际注册名，不假定有前缀。
- `timeout` 是单条命令的超时毫秒数，省略或 `0` 为 5000，上限 600000。命令复用工具的进程树取消和输出限制机制，stdout 上限 1 MiB、stderr 上限 256 KiB。未知事件、字段、无效正则和超出范围的超时会在启动时报错。
- 只配置可信命令。Hook 是以当前用户身份启动的本地进程，继承环境变量，不是沙箱。输入不提供模型密钥配置、思维链或图片数据，但用户输入、工具参数、工具输出和环境变量本身都可能包含敏感信息。不要把密钥写进拒绝原因、改写参数或追加的提示词。不要从 Hook 递归启动使用同一配置的 Sprout。

## 事件与数据

标准输入是一行 UTF-8 JSON，公共字段为 `event`、`cwd`、`model`、`turn_id`、`session_id`（有会话记录时）和 `agent_id`（仅子代理）。`turn_id` 是 Hook 关联标识，不是 RPC 轮号。可选文本为空时可省略。

| 事件 | 额外输入 | 允许的操作 |
| --- | --- | --- |
| `BeforeModelRequest` | `prompt`：最近一条用户角色消息的文本；`additional_context`：本次请求前面规则已追加的内容 | 向本次系统提示追加说明，或拒绝这次模型请求、结束本轮 |
| `BeforeTool` | `tool`：`id`、`name`、`arguments`（JSON 值，通常是对象） | 放行、拒绝当前调用、完整替换参数 |
| `AfterTool` | `tool`：实际交给工具的参数；`result`：工具的真实结果 | 仅观察；不能改写结果或撤销已执行的操作 |
| `TurnFinished` | `reason`：`stop`、`length`、`error`、`cancelled`、`max_steps`；正常作答时的 `answer` | 仅观察，在内核发出 `turn.finished` 前执行 |

`BeforeModelRequest` 只针对 ReAct 的逻辑请求，包括工具返回后的下一步。网络退避重试沿用同一份追加内容；重新构造请求（如上下文过长后压缩）会重新触发。追加内容不写入历史。摘要、标题、MCP Sampling 等独立请求不在此事件范围内。

`BeforeTool` 输入示例：

```json
{
  "event": "BeforeTool",
  "session_id": "ab12cd34",
  "turn_id": "example-turn",
  "cwd": "D:\\work\\demo",
  "model": "example-model",
  "tool": {"id": "call_1", "name": "read", "arguments": {"path": "README.md"}}
}
```

`AfterTool.result` 包含 `content`（工具返回给模型的文本，不含图片）、`error`（有错误时）、`exit_code`、`duration_ms`、`timed_out`、`cancelled`、`background`。非零退出码不等于工具启动失败。并行工具的观察命令可能并发运行；独占工具的观察结束后才释放执行名额。被拒绝、未注册或未派发的调用没有 `AfterTool`。

后台调用在 `BeforeTool` 通过后才派发，按改写后的 `run_in_background` 判断；这个内核字段会从支持后台的工具实参中去掉。`AfterTool` 在实际执行结束时触发一次，不针对占位结果触发。跨轮子代理的结果仍关联派出时的 `turn_id`，可能晚于主轮的 `TurnFinished`。

## 返回协议

成功退出（退出码 0），stdout 留空、`{}` 或 `{"action":"allow"}` 表示放行。也可以按事件返回下列**一个** JSON 对象：

```jsonc
// BeforeModelRequest：依次追加，规则之间用空行分隔
{"appendSystem":"本次审查优先检查测试覆盖。"}

// BeforeTool 或 BeforeModelRequest：立即停止当前规则链
{"action":"deny","reason":"请先检查项目规范。"}

// BeforeTool：替换整个参数对象，不是增量合并；后面的规则收到新参数
{"action":"rewrite","arguments":{"path":"docs/README.md","limit":100}}
```

- 工具名和调用 ID 不可改。改写后界面显示实际参数，原始模型调用不变，工具回复注明改写。会话将实际参数单独记为 `tool.effective_arguments`，见[会话格式](session-format.md)。
- 启动失败、非零退出、超时、输出超限或无效返回：前置事件停止当前操作。`BeforeTool` 产生与原调用 ID 配对的失败结果，其他调用继续；`BeforeModelRequest` 不发送这次请求。观察事件只记警告并继续下一条，不改变工具或本轮的结果。错误标注事件名和从 0 开始的数组下标。不要在 stdout 打印调试信息；stderr 不会转发给模型。
- 取消会中止正在执行的 Hook，不再启动该调用后续的命令。轮次已经取消时，`TurnFinished` 仍尝试通知，整条通知链共用 1 秒时间预算。
