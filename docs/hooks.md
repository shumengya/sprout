# Agent Hooks：hooks.jsonc

支持两层配置：`sprout datadir` 显示的**数据目录下的 `hooks.jsonc`**，以及**当前工作目录的 `.sprout/hooks.jsonc`**。[默认模板](../examples/hooks.example.jsonc) 不执行任何命令。TUI、`sprout run`、JSON-RPC、WebUI 共用同一套内核规则。主、子代理共用配置；恢复会话只重放记录，不重跑历史 Hook。

- **全局配置从旧版升级**：新文件缺失或为零字节时，若同目录的 `hook.jsonc` 非空，继续只读旧文件；否则生成新模板。新文件有内容时只读新文件，不合并、不回退到旧文件掩盖配置错误。可以直接把旧文件改名，扁平规则仍有效。要关闭全局规则，写 `{"hooks":{}}`；项目规则仍会生效。
- **从 Claude Code / Codex 迁入**：取出 `hooks` 对象，按下表核对事件、工具参数和返回值。支持分组式 `command`，不是完整的设置文件导入器。可保留顶层 `$schema`（不下载）。不读取其他 Agent 的配置或插件；不支持 `http`、`prompt`、`agent`、`mcp_tool` 处理器和交互审批。
- **信任边界**：Hook 是以当前用户身份启动的进程，继承环境变量，不是沙箱。只用可信的数据目录、脚本和解释器。不要在全局命令里运行相对项目的脚本，也不要把 stdin 内容拼成可执行代码。工具输入、输出、提示词和错误可能含敏感数据；不要把密钥放进拒绝理由、日志或注入的上下文。避免递归启动使用同一套 Hook 的 Sprout。

## 项目级 Hook

项目根目录下手动创建 `.sprout/hooks.jsonc`，格式与全局配置相同，可以和 `.sprout/hooks/` 下的脚本一起提交到 Git。只检查启动时的工作目录，不向父目录搜索，不创建项目模板，也不读取 `hooks.local.jsonc` 或项目的 `hook.jsonc`。如果 `.sprout` 本身就是数据目录，只按全局加载一次。

```text
项目目录/
└── .sprout/
    ├── hooks.jsonc
    └── hooks/
        └── check.ps1
```

**启动时默认加载项目配置，无需授权。** 文件缺失或为零字节时只用全局规则；配置有误时启动报错并指出文件位置。修改配置后重启 Sprout 生效。

同一事件先执行全局组，再执行项目组。项目组可以接着处理全局组改写的参数和追加的上下文，不会替换全局组，也不会让全局组重复执行。原有事件顺序不变，例如 `BeforeTool` 仍先于 `PreToolUse`。

## 插件 Hook

[轻量插件](plugins.md) 的根目录可放 `hooks.jsonc`，在全局、项目规则之后按插件 ID 顺序执行。插件脚本可用 `SPROUT_PLUGIN_ROOT` 和 `SPROUT_PLUGIN_DATA` 定位资源与持久化目录。

## 示例：阻止直接编辑生成文件

在 `hooks.jsonc` 所在目录保存 `hooks/check.ps1`（PowerShell 7）。项目级对应 `.sprout/hooks/check.ps1`：

```powershell
$ErrorActionPreference = 'Stop'
[Console]::InputEncoding = [Text.UTF8Encoding]::new($false)
[Console]::OutputEncoding = [Text.UTF8Encoding]::new($false)
$ev = [Console]::In.ReadToEnd() | ConvertFrom-Json
if ($ev.tool_input.file_path -like '*.generated.go') {
    [Console]::Error.WriteLine('请改生成器模板，不要直接编辑生成文件。')
    exit 2
}
```

在 `hooks.jsonc` 注册：

```jsonc
{
  "hooks": {
    "PreToolUse": [
      {
        "matcher": "^(Write|Edit)$",
        "hooks": [
          {
            "type": "command",
            "command": "pwsh",
            "args": ["-NoProfile", "-NonInteractive", "-File", "./hooks/check.ps1"],
            "timeout": 10
          }
        ]
      }
    ]
  }
}
```

命中时，工具不会执行，模型收到配对的失败结果和脚本给出的理由。其他调用可以继续。这个例子只检查 `Write` 和 `Edit`，并不能限制 shell 或其他工具修改文件。

## 命令、分组和匹配

事件下是分组数组。组与组按声明顺序运行；**同组默认并行**，看到相同输入，结果按声明顺序处理，拒绝不能被放行覆盖。并行返回不同改写会阻止该调用。需要后一个脚本检查前一个改写的参数时，在 `matcher` 同级设 `"sequential": true`。

- `matcher` 是区分大小写的 Go 正则，默认可匹配子串，精确匹配请写 `^…$`。省略、空串、`*` 匹配全部。各事件可匹配的值见下表；标为「—」的事件不要写 `matcher`。
- `type` 必须为 `command`。不写 `args` 时，`command` 是在**项目工作目录**运行的命令行，可用 `shell: "bash"` 或 `"powershell"`。沿用 `models.jsonc` 中的 shell 路径和平台探测，默认优先 Bash，再选 PowerShell。Windows 可用 `commandWindows` 覆盖命令，覆盖时默认用 PowerShell。
- Sprout 扩展：带 `args` 数组（包括 `[]`）时直接启动 `command`，不经 shell，不插值，不能再指定 `shell`。此时进程工作目录为 **`hooks.jsonc` 所在目录**；可执行文件裸名按 PATH 查找，带目录的相对路径相对该目录。两种模式都设置 `SPROUT_HOOK_DIR`（全局为数据目录，项目为工作目录下的 `.sprout`）和 `CLAUDE_PROJECT_DIR`（项目工作目录）。
- `timeout` 单位为**秒**，省略或 `0` 为 600，最大 600。stdout 上限 1 MiB，stderr 上限 256 KiB。`name` 用于定位命令，`enable: false` 禁用，`statusMessage` 写入日志。启动时校验事件、字段、正则和超时。
- `async: true` 在后台执行，输出不能参与决策或注入上下文；顺序组也不会等待它。`UserPromptSubmit`、`PreToolUse`、`PreCompact`、`BeforeTool`、`BeforeModelRequest`、`SessionEnd`、`Interrupt` 不接受异步。切换或退出会话时给异步命令共 2 秒收尾，之后取消；`SessionEnd` 另有共 2 秒预算。

例如，同一条规则根据系统选择脚本（这里没有 `args`）：

```json
{"type":"command","command":"bash \"$SPROUT_HOOK_DIR/hooks/check.sh\"","commandWindows":"& (Join-Path $env:SPROUT_HOOK_DIR 'hooks/check.ps1'); exit $LASTEXITCODE","timeout":10}
```

## 事件与 stdin

每次调用写入一个以换行结束的 UTF-8 JSON 对象。分组协议包含 `hook_event_name`、`session_id`、`turn_id`、`cwd`、`model`、`transcript_path`、`permission_mode`（`bypassPermissions` 或 `plan`，仅说明运行模式）。首条消息落盘前会话 ID 已分配，记录路径可能为空。子代理另带 `agent_id`（派出调用 ID）、`agent_type`，记录创建后还有 `agent_transcript_path`。不传图片字节或模型思维链。

| 事件 | matcher | 触发点和作用 |
| --- | --- | --- |
| `SessionStart` | `source`：`startup`、`clear`、`resume` | 首次提问或手动摘要时触发一次；可追加本会话主代理的系统上下文。切换模型或重建工具不会重复触发。 |
| `UserPromptSubmit` | — | 主代理收到本轮或排队的 `prompt`，可拒绝或补充本轮系统上下文。拒绝首条则不调用模型；拒绝排队输入不终止原轮。历史和内核事件只保留拦截说明，不保留被拒绝的原文和图片。 |
| `PreToolUse` | 工具名 | 已注册工具派发前，可拒绝、替换完整参数或补充信息。按改写后的 `run_in_background` 决定是否转入后台。 |
| `PostToolUse` | 工具名 | 成功后，含 `tool_response` 文本和 `result`；可为模型补充反馈。 |
| `PostToolUseFailure` | 工具名 | 工具报错、非零退出、超时或取消，另带 `error`。被拦截、未注册或未派发的调用不触发。 |
| `PreModelRequest` / `PostModelRequest` | — | 对话及摘要的每次模型请求尝试，包括重试；仅诊断，不改写请求。后者提供 `status`（`completed`、`failed`、`cancelled`），有数据时附 `error`、`token_usage`。 |
| `PreCompact` / `PostCompact` | `trigger`：`manual`、`auto` | 生成摘要前和成功后，不含仅裁剪旧输出。前者可拒绝本次摘要，后者带 `compact_summary`。拒绝自动摘要不终止本轮。 |
| `SubagentStart` | `agent_type` | 子代理开始时，可补充该子代理的系统上下文。 |
| `Stop` / `SubagentStop` | — / `agent_type` | 主 / 子代理正常作答并准备结束时，含 `last_assistant_message` 和 `stop_hook_active`。可要求继续；取消、出错和长度截断不触发。 |
| `Interrupt` | — | 主轮取消后通知，和取消后的 `TurnFinished` 共用 1 秒。 |
| `SessionEnd` | `reason`：`clear`、`other` | 已启动的会话被清空、切换或正常关闭。进程被强制终止时无法保证执行。 |

工具事件还提供 `tool_use_id`、`tool_name` 和 `tool_input`。分组可按注册名或兼容名匹配：内置工具如 `bash` / `Bash`、`powershell` / `PowerShell`、`read` / `Read`、`agent` / `Agent`；MCP 可按注册名或 `mcp__服务端__工具` 别名匹配。`tool_name` 用兼容名，`tool.name` 保留真实注册名。`Read`、`Write`、`Edit`、`Delete` 的 `path` 在 `tool_input` 中映射成 `file_path`，`updatedInput` 会反向转换，不能同时提供两个字段。其他参数使用 Sprout 本身的 schema。

`result` 含 `content`、`error`（如有）、`exit_code`、`timed_out`、`cancelled`、`duration_ms`、`background`。后台仅在真实结束时触发一次后置事件，不针对占位结果触发；跨轮任务仍使用派出时的 `turn_id`。独占工具等待同步后置 Hook 完成才释放执行名额。

## stdout、退出码和决策

退出 `0` 且 stdout 为空表示无意见。也可以输出单个 JSON 对象，`hookSpecificOutput.hookEventName` 若提供必须与当前事件一致。以下每行是独立的返回示例：

```jsonc
// PreToolUse：拒绝本次调用。ask 因没有审批入口也按拒绝处理。
{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"请改生成器模板。"}}
// PreToolUse：完整替换输入，不是补丁；不会改写原始模型调用或厂商签名。
{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"allow","updatedInput":{"file_path":"README.md"}}}
// UserPromptSubmit：追加上下文，不改用户原文。
{"hookSpecificOutput":{"hookEventName":"UserPromptSubmit","additionalContext":"当前分支只维护文档。"}}
// Stop / SubagentStop：要求再检查一次。
{"decision":"block","reason":"请先确认测试结果。"}
```

- `SessionStart`、`SubagentStart`、`UserPromptSubmit` 也能直接输出纯文本作为上下文。工具事件的 `additionalContext` 随工具反馈交给模型，不覆盖原始结果；后台调用的前置补充随占位返回，后置补充随真实结果送达。
- 分组命令退出 `2` 时，忽略 stdout，使用 stderr 作为 `decision: "block"` 的理由。前置决策拒绝当前操作；工具后置只反馈，不能撤销已执行的操作；`Stop` / `SubagentStop` 将理由作为同轮 `user.queued` 继续请求模型，**可能产生额外费用**。再次触发时 `stop_hook_active` 为 `true`，每轮最多追加 3 次。其他通知不改变结果。
- `continue: false` 配合 `stopReason` 在前置决策中拒绝当前操作，在 `Stop` / `SubagentStop` 中结束而不再续跑；它不是全局进程终止开关。`systemMessage` 只写日志，`suppressOutput: true` 抑制这条日志。
- 对启动失败、超时、其他非零退出、输出超限或不合法的决策，Sprout 对前置决策采取保守策略：**阻止受影响的操作**。通知类错误只记录警告。不把普通错误退出的 stderr 交给模型。退出 `2` 的理由可能进入会话，不要把调试信息当作拒绝理由。

## 旧协议与 Sprout 扩展

仍支持 `BeforeModelRequest`（每个逻辑对话请求一次，可用 `{"appendSystem":"提示"}` 追加系统文本或拒绝，网络重试不重复添加）、`TurnFinished`（每轮结束，含 `reason` 和正常回答的 `answer`）、`BeforeTool`（先于 `PreToolUse`）、`AfterTool`（先于成功 / 失败分流，仅观察）。旧工具输入为 `tool.id`、`tool.name`、`tool.arguments`，旧决策 `action: "allow" | "deny" | "rewrite"` 和 `reason` / `arguments` 仍有效。

这四个事件也接受旧式扁平条目，如 `{"matcher":"write|edit","command":"pwsh","args":["-File","check.ps1"],"timeout":5000}`。旧格式始终直接执行、匹配完整注册名、超时单位为**毫秒**（默认 5000，最大 600000），非零退出不转发 stderr。迁入分组时别忘了换算超时。
