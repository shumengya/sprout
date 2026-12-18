# 事件协议

内核（`internal/agent`）与各 surface（TUI、CLI、JSON-RPC，以及之后的 WebUI）之间只通过事件交互。定义在 `internal/agent/event`，本包不依赖任何其他内部包。会话落盘也订阅同一条事件流，不另开通道（见 `docs/session-format.md`）。

本文以代码为准；改事件时同步更新本文和 `docs/session-format.md`。

## 1. 入口

- 提交一轮：`Agent.Run(ctx, Input{Text, Images, Queued, Subagents}, sink)`。`Queued` 可为 nil；非 nil 时内核在每批工具执行完、下一次请求模型之前调用它，取走用户在这一轮进行中排队的输入，依次作为用户消息接在工具结果后面（每条发一个 `user.queued`）。模型给最终答案的那一步之后不再调用（还在等后台调用时例外，见第 3 节），没被取走的由 surface 自己在本轮结束后作为新的一轮发出。它在 agent 主 goroutine 里调用，与界面线程的同步由 surface 负责。
- `Subagents` 由交互入口按会话持有。空闲时收到 `Wake` 后调用 `Flush`，与 `Run` 串行转发进度、记录用量并写入完成报告。若有尚未排空的消息，下一次 `Run` 先送达再发 `turn.started`。
- 手动压缩：`Agent.Compact(ctx, focus, sink)`，与 `Run` 共用一把锁，会等当前一轮结束再执行。
- 取消：取消传入的 `ctx`。事件协议里没有单独的“命令”类型。
- `event.Sink` 只有一个方法 `Emit(Event)`；`event.SinkFunc` 把函数包装成 Sink。轮内事件由 agent 主 goroutine 发出（并行工具的结果也回到主 goroutine 再发），所以 Sink 不要求线程安全。

## 2. 事件一览

`Kind` 是稳定标识，供序列化和日志使用，JSON-RPC 对外推送时沿用这些名字（线上字段见 `docs/rpc.md`）。

| Kind | Go 类型 | 主要字段 | 落盘为 |
| --- | --- | --- | --- |
| `turn.started` | `TurnStarted` | `Prompt`、`Images`、`PlanID`（仅计划讨论轮） | `user` |
| `user.queued` | `UserQueued` | `Prompt`、`Images` | `user_queued` |
| `message.delta` | `MessageDelta` | `Text` | 不落盘 |
| `reasoning.delta` | `ReasoningDelta` | `Text` | 不落盘 |
| `message.completed` | `MessageCompleted` | `Content`、`Reasoning`、`ToolCalls`、`StopReason`、`ReasoningTokensEst`、`Native` | `assistant` |
| `tool.requested` | `ToolRequested` | `Call{ID, Name, Arguments}` | 由 `assistant.tool_calls` 和可选的 `tool.effective_arguments` 重放 |
| `tool.finished` | `ToolFinished` | `ID`、`Name`、`Command`、`Stdout`、`Stderr`、`ExitCode`、`Truncated`、`TimedOut`、`Cancelled`、`Duration`、`Content`、`Err`、`Images`、`Background`、`TokensEst`、`Change`、`EffectiveArguments` | `tool` |
| `background.finished` | `BackgroundFinished` | `Result`（字段同 `ToolFinished`）、`Message` | `background` |
| `usage` | `Usage` | `InputTokens`、`OutputTokens`、`TotalTokens`、`ReasoningTokens`、`CacheReadTokens`、`CacheWriteTokens`、`ContextTokens` | `usage` |
| `retrying` | `Retrying` | `Attempt`、`Max`、`Delay`、`Reason` | `retry`（仅审计） |
| `compacted` | `Compacted` | `Mode`、`TokensBefore`、`TokensAfter`、`Dropped`、`Summary`、`Err`、`Manual`、`PruneVersion`、`SplitTurn` | `compact` |
| `interrupted` | `Interrupted` | `Reason`、`Content`、`Reasoning`、`Partial` | `interrupted` |
| `error` | `Error` | `Message`、`Retryable` | `error` |
| `turn.finished` | `TurnFinished` | `Reason` | `turn` |
| `subagent` | `Subagent` | `CallID`、`Agent`、`Model`、`Price`（子模型单价快照）、`Event`（子代理的一个事件） | 内层是 `Usage` 时为 `subagent_usage`，其余不落盘 |

[Agent Hook](hooks.md) 在派发前决定是否拒绝或改写。`MessageCompleted.ToolCalls` 保留原始调用；`ToolRequested.Call.Arguments` 展示实际参数，改写时同步保存在 `ToolFinished.EffectiveArguments`。拒绝也有配对的工具结果，不会启动后台任务。Hook 不是额外的界面事件。

`TurnFinished.Reason` 取值：`stop`（模型给出最终答案）、`cancelled`（用户取消）、`error`（出错）、`max_steps`（超过 `Config.MaxSteps`）、`length`（输出被长度上限截断）。

## 3. 顺序保证

surface 可以依赖下面这些规则，内核和测试保证它们成立。

- 每轮以一个 `turn.started` 开始，以一个 `turn.finished` 结束，各有且仅有一次。`turn.finished` 是判断“这一轮结束了”的唯一依据。panic 也会被 recover，并以 `turn.finished(error)` 收尾。
- `TurnStarted.PlanID` 关联 TUI 正在讨论的 Markdown 文档。`Prompt` 是经过 `UserPromptSubmit` 检查的本轮输入，给模型的计划要求和磁盘快照不重复写进事件。仅 TUI 恢复此模式，不改变 RPC 的可用方法或事件字段。确认后开始的是普通轮次，输入含本次确认的全文，`PlanID` 为空。
- 一轮里可以有多次模型调用（中间夹着工具往返）。每次调用的顺序是：零或多个 `reasoning.delta` / `message.delta`，然后一个 `message.completed`，紧接着一个 `usage`。`usage` 和它前面的 `message.completed` 属于同一次调用，中间不会插别的事件。有后台调用在跑时，它们转发的 `subagent` 事件可能夹在增量之间（不会夹在 `message.completed` 与 `usage` 之间）。
- `error` 之后一定跟着 `turn.finished`，`Reason` 为 `error` 或 `max_steps`。
- `interrupted` 之后一定跟着 `turn.finished`，`Reason` 为 `cancelled` 或 `error`。
- 同一批工具调用并行执行（上限 `Config.MaxParallelTools`，默认 4；声明不可并行的工具如 `write` / `edit` / `delete` 独占执行，见 `docs/tools.md`「并行」）：`tool.requested` 按调用顺序发出，`tool.finished` 按完成顺序发出，用 `ID` 配对。被取消而没来得及执行的调用只有 `tool.finished`（`Cancelled` 为 true），没有 `tool.requested`。
- 子代理收到补充任务时也可在最终回答后发出内层 `user.queued` 并继续请求模型。主代理的真实排队输入只出现在一批工具的 `tool.finished` 全部发完之后、下一次模型调用之前，或者内核等后台调用的时候，属于当前这一轮，不会另起 `turn.started`。同一批取到几条就连发几条，顺序与排队顺序一致。
- 主代理收到 `/插件ID:名称 参数` 时，先展开命中的[插件提示词](plugins.md)，后续 Hook、事件和会话记录使用展开后的文本。
- [Agent Hooks](hooks.md) 在 `turn.started` / `user.queued` 前检查主代理的用户输入。被拒绝时事件只带拦截说明，不含原文和图片；首条被拒绝的轮次不会请求模型。`Stop` / `SubagentStop` 的继续理由也可在最终回答之后作为 `user.queued` 出现（前缀 `[Stop Hook]` / `[SubagentStop Hook]`），不再交给 `UserPromptSubmit`，每轮最多 3 次。
- 后台调用（见第 4 节 `ToolFinished.Background`）：`tool.requested` 之后立即是一个 `Background` 为 true 的 `tool.finished`，之后这次调用可能转发的 `subagent` 事件，最后是同一 `ID` 的 `background.finished`。轮内任务的 `background.finished` 只在三个时刻发出：一批工具的 `tool.finished` 全部发完之后（排在同一时刻的 `user.queued` 之前）；模型给出没有工具调用的回答、内核等待后台调用的时候；一轮因取消、出错或超过步数结束、内核终止后台调用的时候（排在 `interrupted` / `error` 之前）。交互会话的后台子代理不受这个轮次限制：其 `subagent` 和 `background.finished` 可以出现在发起轮的 `turn.finished` 之后，按调用 ID 对应到原卡片。
- `retrying` 只在本次调用还没向界面输出任何内容时出现，所以重试不会让 surface 收到重复的增量。
- `compacted` 可能出现在一轮中间（自动压缩，`Manual` 为 false），也可能由 `Agent.Compact` 在两轮之间发出（`Manual` 为 true）。手动压缩不是一轮，前后没有 `turn.started` / `turn.finished`。历史被改动就一定有这个事件，压缩从不静默发生。
- `subagent` 只出现在启动它的 `agent` 工具调用的 `tool.requested` 与 `tool.finished` 之间（后台调用则在 `tool.finished` 与 `background.finished` 之间），`CallID` 就是那次调用的 `ID`。内层是子代理自己完整的一轮（`turn.started` … `turn.finished`），同样遵守本节的顺序规则，但不含 `message.delta` / `reasoning.delta`。几个子代理并行时，各自的 `subagent` 事件交错到达，用 `CallID` 区分。

## 4. 字段语义

- **`TurnStarted.Images`**（`UserQueued.Images` 同）：`Data` 是 base64 原始数据。会话记录器落盘后回填 `Path`（相对会话文件的路径），并在自己的副本里清空 `Data`；重放出的事件带 `Path`、没有 `Data`，WebUI 据此经 `/api/files` 显示历史里的图片；记录器会先复制切片再改，不影响其他 Sink 收到的事件。`Source` 是图片在消息正文里对应的原始片段，界面用它把路径显示成 `[文件名]`。
- **增量与完整内容**：`message.delta`、`reasoning.delta` 只用于展示。完整的正文和思维链以 `message.completed` 为准；非流式服务只有 `message.completed`，没有增量。
- **`MessageCompleted.ReasoningTokensEst`**：内核对思维链的 token 估算（`agent.EstimateTokens`），供界面在服务端没报告 `Usage.ReasoningTokens` 时显示。它不落盘，恢复会话时重新计算。
- **`MessageCompleted.Native`**：协议原始内容，比如带签名的 Anthropic 思考块、Responses 的 reasoning 条目、Gemini 的 `thoughtSignature`。只有同一协议、同一模型才能回传（`Native.Usable`），界面不需要它。
- **`ToolFinished`**：`Stdout` / `Stderr` 是未经预览截断的完整输出，但已受工具自身 50KB 上限约束。`Content` 是回给模型的完整文本，会话恢复时原样还原。`Err` 非空表示工具没能产出正常结果（参数无效、进程起不来等）。工具的任何失败都只转成 tool 消息回给模型，不终止这一轮。`Images` 是工具正常结束时结果里附带的图片（如 MCP 工具返回的截图），失败或取消时为空；运行时带 `Data`（base64），记录器落盘后回填 `Path`，重放出的事件带 `Path`、没有 `Data`。
- **`ToolFinished.Change`**：`edit`、`write` 成功时对文件的改动（`event.FileChange`）：绝对路径、是否新建、新增与删除的行数、行级 diff 片段（每段前后带 2 行上下文，`Lines` 每行以 `+` / `-` / 空格开头）。最多保留 200 行 diff（单行超过 400 字节截断），超出时 `Truncated` 为 true，行数仍是全部的。只给界面展示，不进 `Content`、不发给模型；其他工具、失败或取消的调用为 nil。随 `tool` 记录落盘，恢复会话时原样还原。
- **`ToolFinished.TokensEst`**：内核对 `Content` 的 token 估算（`agent.EstimateTokens`），即这次结果交给模型、占进上下文的大致长度，不含图片。界面在工具卡片的状态行显示它。和 `ReasoningTokensEst` 一样不落盘，恢复会话时按记录里的 `content` 重新计算；`background.finished` 的 `Result.TokensEst` 是送进历史的那条消息的估算。
- **`ToolFinished.Background`**：为 true 表示这次调用转入了后台（工具声明了 `tool.Backgroundable`，模型在参数里写了 `run_in_background: true`）。`Content` 是当场回给模型的占位说明，其余结果字段为空，界面应把这次调用显示成“后台运行中”。
- **`BackgroundFinished`**：后台调用结束、结果送进历史时发出。`Result` 是真正的结果，字段含义同 `ToolFinished`（`Background` 为 false，不带图片）；`Message` 是作为一条用户消息写进历史的完整文本（`[后台任务已结束：<工具>，任务编号 <ID>]` 加 `Result.Content`），会话恢复时原样还原。轮内送达后内核继续请求模型；空闲送达的报告留给下一次请求。
- **`Usage`**：`InputTokens` 统一是“全部输入”的口径，包含命中缓存（`CacheReadTokens`）和写入缓存（`CacheWriteTokens`）的部分，各协议在适配器里归一（如 Gemini 的 `candidatesTokenCount` 不含思考 token，适配器把 `thoughtsTokenCount` 加回 `OutputTokens`）。`ReasoningTokens` 是 `OutputTokens` 里用于思维链的部分。provider 不报告的字段为 0。`ContextTokens` 是内核认定的这次请求的输入 token，即判断是否压缩时用的上下文占用：服务端的 `InputTokens` 可信时与它相等；超过纯估算两倍（再加 2000）时内核不采信，这里是估算值（有的网关一轮里中间几次调用不报用量、最后一次报整轮累计）。界面显示上下文占用用它，为 0（旧会话）时退回 `InputTokens`；花费和统计仍按 `InputTokens` 算。
- **`Retrying`**：`Attempt` 从 1 起。`Delay` 是这次重试前的等待时间；默认策略是 1s、2s、4s… 到 64s，共 7 次，服务端给了 `Retry-After` 时以它为准。另有一种不退避的重试：带着原始思考块（`Native`）的请求被 400 拒收时，内核去掉原始内容立即重发一次，此时 `Attempt` 与 `Max` 都是 1、`Delay` 为 0，`Reason` 以“去掉回传的思考块后重试”开头（见 `docs/effort.md` §4）。
- **`Compacted`**：`Mode` 为 `prune`（裁剪旧工具输出）或 `summary`（把更早的对话总结成摘要）。`TokensBefore` / `TokensAfter` 是估算值。`Dropped` 在 summary 模式下是被摘要替代的消息条数，在 prune 模式下是被裁剪的工具输出条数。`Summary` 是压缩后的完整摘要文本。`Err` 非空表示摘要失败，历史没动，本轮照常继续。`PruneVersion` 只在 prune 模式下有值，是这次裁剪用的策略版本（`agent.PruneVersion`，现在是 2：按工具类型决定保留多少），会话恢复时按它重放；0 表示旧会话，按版本 1（统一保留开头 200 字符）处理。手动压缩带 `KeepLast` 时 `Dropped` 小于历史总条数，最近一轮原文留在历史里。`SplitTurn` 为 true 表示自动摘要的切点在一轮中间（最近一轮本身就装不下保留预算，比如一条提问后面跟着几十次工具调用）：切点是这一轮里的一条 assistant 消息，留下的历史前面补了被摘要部分最后一条用户消息的副本，所以历史仍从用户消息开始，工具调用和结果不会被拆开（`agent.CutHistory`）。
- **`Interrupted`**：一轮被取消或中途失败、但已经收到部分输出时发出。这一轮不作废：`Content`（已收到的正文加一句中断说明）和 `Reasoning` 作为一条 assistant 消息留在历史里。`Partial` 为 true 表示正文已经流式显示过，界面只需补一行说明，不必把 `Content` 再显示一遍。半截的 tool call 参数可能不是合法 JSON，整个丢弃。
- **`Error.Retryable`**：只是告诉界面这类错误理论上可重试。自动重试已经在内核里做过，到达 surface 的 `error` 是重试耗尽或不可重试的。
- **`Subagent`**：`agent` 工具派出的子代理发出的事件（见 `docs/subagents.md`）。工具在执行中通过 `tool.Call.Emit`（内核放进 ctx 的调用信息）把它交给内核，由主 goroutine 转发，所以 Sink 仍然不要求线程安全。内层的 `Usage` 要计入花费，但它不是主对话的上下文占用；其余内层事件只用于展示进度，不进主代理的历史。

## 5. 给 surface 的约定

- surface 不得 import 内核以外的 surface 包，只通过事件观察内核（见 `AGENTS.md`「架构边界」）。
- 不要从增量里拼接最终内容去写历史或落盘；以 `message.completed` 和 `interrupted` 为准。
- 恢复会话时，`session.Load` 返回的 `State.Events` 是按同样规则重放出来的事件流，surface 用处理实时事件的同一段代码渲染它。重放的事件流里没有增量，也没有 `retrying`。
