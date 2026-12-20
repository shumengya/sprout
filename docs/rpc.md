# JSON-RPC（`sprout serve`）

`sprout serve` 在 stdin / stdout 上提供 JSON-RPC 2.0 服务，供编辑器插件、脚本等程序驱动 Sprout。
实现在 `internal/rpc`，与 TUI、`sprout run` 共用同一套装配、会话记录和工具。

```
sprout serve [--data-dir DIR] [-c | --resume ID] [--effort 档位]
```

## 前台协议与后台管理

不带子命令的 `sprout serve` 仍是独立的 stdio 会话。`sprout serve start` 则启动当前数据目录的统一后台进程。CLI 和 TUI 使用 `serve.json` 中的回环端口和管理令牌建立本机连接，鉴权后按行收发 JSON-RPC。`serve/status` 返回 PID 和托管模块摘要，`serve/stop` 取消全部模块并等待退出；`web/start`、`web/restart`、`web/stop` 只控制后台 WebUI。管理方法不对 stdio 或网页的对话接口开放，管理端口也不接收对话。`cron/*` 由各入口转发至同一调度器。

`cmd/sprout/services.go` 的 `serviceHost` 统一登记模块，负责取消、等待退出和汇总状态。新模块只需在常驻进程内完成自身装配并提供运行函数，复用 `daemon.go` 的进程锁、启动握手、鉴权和 `callDaemon`，不用另建后台进程或控制端口。

## 传输

- 一行一条消息（UTF-8 JSON，以 `\n` 结尾），不用 `Content-Length` 头。
- stdout 只输出协议消息；日志写数据目录的 `logs/`，启动失败（配置错误、`--resume` 找不到会话）写 stderr 并以退出码 1 结束。
- 不支持批量请求（数组），返回 `-32600`。
- 不带 `id` 的是通知，服务端不回响应。客户端发来的响应（只有 `result` / `error`）按 `id` 对应到服务端发出的请求
  （见「服务端请求」）；对不上的（没问过、已取消、重复回答、数字 id）直接忽略。
- stdin 结束或收到 `shutdown` 时，取消进行中的一轮，最多等 5 秒让它收尾后退出，退出码 0；Ctrl+C 退出码 130。
- 字段名一律 camelCase，时长单位毫秒（字段名带 `Ms`）。

## 方法

| 方法 | 参数 | 结果 |
| --- | --- | --- |
| `initialize` | `{capabilities?: {elicitation?, elicitationUrl?, sampling?}}` | 见下 |
| `turn/start` | `{text, invokeSkill?, images?: [{path} \| {data, name?}]}` | `{turn}`：本轮编号，从 1 递增 |
| `turn/queue` | 同 `turn/start` | 一轮进行中：`{queued}`，排进队列后队列里共有几条；空闲时等同 `turn/start`，结果是 `{turn}` |
| `turn/unqueue` | 无 | `{removed}`：清空排队、还没交给模型的输入 |
| `subagent/list` | 无 | `{tasks: [{id, description, background}], types: [{name, description, source, scope, model}]}`：`tasks` 为仍可接收消息的任务；`types` 为合并同名覆盖后的类型，包括插件。`source` 为内置、用户、项目或插件，`scope` 为全局或项目，空模型表示跟随主模型。不含角色提示词。 |
| `subagent/send` | `{id, text}` | `{}`：将非空文本排入指定子代理，不打断当前工具 |
| `subagent/cancel` | `{id}` | `{}`：请求取消指定后台子代理；结果仍发 `background.finished` |
| `turn/cancel` | 无 | `{cancelled}`：有一轮在进行时为 true |
| `workspace/pick` | 无 | `{supported, path?}`：本机 Windows WebUI 弹出原生文件夹选择器，初始位置取当前工作区。选定返回路径，取消时 `path` 为空串；局域网远端、其他平台和 stdio 返回 `supported: false`。只选择，不切换会话。 |
| `workspace/list` | `{path?}` | 不传路径返回 `{roots, home}`（服务端盘符或根目录、用户主目录）；指定绝对路径返回 `{trail, folders}`，分别是从根到当前目录的路径链和直属子目录，元素为 `{name, path}`。只浏览，不切换项目或加载配置。 |
| `session/new` | `{cwd?}` | 开始空白会话，保留旧会话文件。省略目录返回 `{}`，指定目录返回 `{info}`（新工作区的运行时信息） |
| `session/archive` / `session/unarchive` | `{path}` | `{}`：移入归档区或移回，连同图片、子代理记录和完整输出一起移动。当前会话不能归档 |
| `session/title` | `{all?}` | `{notice, names, failed}`：给当前会话起标题；`all: true` 补齐当前目录未命名且有对话的会话，`names` 按路径给出新标题 |
| `session/tidy` | 无 | `{notice, archived, failed}`：模型检查当前目录未命名、不超过三轮的非当前会话，将判定无用的会话归档 |
| `session/list` | `{all?, archived?}` | `{sessions: [...]}`：当前工作目录的会话（`all` 为 true 时是全部目录），最近使用的在前 |
| `session/resume` | `{selector}` | `{id, path, notice, turns, events}`：恢复会话，`events` 是重放出的历史事件 |
| `session/current` | 无 | 同 `session/resume`：按会话文件重放当前会话，只读；还没有任何记录落盘时 `events` 为空数组，`id`、`path` 为空串 |
| `session/tree` | 无 | `{current, nodes: [{turn, parent, prompt, reply, images, time}]}`：当前会话的轮次树，所有分支都在同一个会话文件里 |
| `session/navigate` | `{turn}` | `{id, path, notice, turns, events}`：把当前会话的位置移到第 `turn` 轮之后（0 为会话开头），之后的提问从那里开出新分支 |
| `session/rename` | `{path, name}` | `{}`：`name` 为空表示清除名字 |
| `session/delete` | `{path}` | `{}`：不能删除当前会话 |
| `session/compact` | `{focus?, keepLast?}` | `{tokensBefore, tokensAfter, dropped, summary}`：把历史总结成摘要；`keepLast` 为 true 时保留最近一轮原文 |
| `model/list` | 无 | `{providers, revision, default, fastModel, models: [{ref, provider, model, protocol, contextWindow, maxOutput, tools, vision, current}]}`，`providers` 包含空渠道商的名称，模型按 `ref` 排序；`contextWindow` 是实际使用的值（已受 TUI 里 `/context` 设的全局上限约束） |
| `model/provider` | `{name}` | `{name, protocol, baseUrl, hasKey, usesEnv, revision, models, locked}`，指定供应商的原始参数和不可移除的模型，不返回密钥 |
| `model/discover` | `{name, protocol, baseUrl, apiKey?, revision?}` | `{models}`，异步拉取供应商模型和参数，不写配置、不切换模型 |
| `model/save` | `{name, protocol, baseUrl, apiKey?, revision?, models}` | `{notice}`，应用该供应商的选择并重新加载模型，忙碌时拒绝 |
| `model/delete` | `{kind, name, model?, revision, replacement?}` | `{notice}`，删除渠道商或单个模型并重新加载，忙碌时拒绝 |
| `model/switch` | `{ref}` | `{model, effort, notice}`：切换模型，对话历史带过去 |
| `effort/list` | 无 | `{current, levels: [{name, detail}], unsupported?}` |
| `effort/set` | `{name}` | `{effort, notice}`：下一次请求生效 |
| `settings/list` | 无 | 当前运行时的 `{mcp, skills, tools, plugins, hooks, instructions}`，不重新扫描磁盘 |
| `instructions/list` | 无 | `{files: [{scope, path, text, readOnly?}]}`：按加载顺序读取磁盘上的 AGENTS.md，`readOnly` 是只读原因 |
| `instructions/save` | `{path, before, text}` | `{}`：空闲时校对原文并原子保存，更新当前会话的系统提示词 |
| `settings/reload` | `{kind}` | `{notice}`：重新连接 `mcp`、重扫 `skills` 或重载 `plugins` |
| `context/get` | 无 | 当前窗口 `window`、模型上限 `modelWindow`、全局上限 `limit`、压缩线 `budget`、当前占用 `current`、估算 `estimated`、分类 `parts` 和最大工具定义 `tools` |
| `context/set` | `{limit}` | `{notice}`：与 `/context` 同样接受 `256k`、`1m`、数字字符串和 `off` |
| `memory/list` | 无 | `{scopes: [{scope, dir, enabled, auto, files}]}`：记忆层和文件名，不读正文 |
| `memory/read` | `{scope, name}` | `{text}`，未创建的 `MEMORY.md` 为空文本 |
| `memory/save` | `{scope, name, before, text}` | `{}`，与读出的原文 `before` 不一致则拒绝覆盖 |
| `memory/delete` | `{scope, name}` | `{}`，仅删除指定文件 |
| `memory/set` | `{scope, enabled}` 或 `{scope, auto}` | `{}`，更新记忆开关或启动 TUI 时自动整理的开关 |
| `memory/organize` | `{scope}` | 整理一批历史会话，完成返回 `{notice}`，可用 `turn/cancel` 中止 |
| `settings/set` | `{kind, name, enabled, tool?}` | `{notice}`：修改 MCP 服务端、工具、插件或技能开关，保留原文件注释与会话历史 |
| `shutdown` | 无 | `{}`，随后退出 |
| `workflow/start` | `{kind, text?}` | 启动 `goal`、`loop` 或进入 `plan`；有提问时返回 `{turn}`，仅进入计划模式返回 `{}` |
| `workflow/status` | 无 | `{workflow}`，无任务时为 `null` |
| `workflow/stop` | `{kind}` | `{}`，只停止指定类型的当前任务；类型不匹配返回 `-32602` |
| `plan/read` | 无 | `{id, path, text}`：当前计划文件快照，展示给用户确认 |
| `plan/execute` | `{id, text}` | 明确确认后提交刚展示的完整原文；返回 `{turn}` |
| `cron/parse` | `{text}` | 解析 `/cron` 后的参数，返回 `{method, params}`，不执行；客户端确认删除后再调用 `cron/delete` |
| `cron/create` | `{schedule, prompt, timezone?}` | 新建定时任务，工作目录取当前服务端的目录 |
| `cron/list` | 无 | 列出同一数据目录的任务 |
| `cron/pause` / `cron/resume` | `{id}` | 暂停或恢复后续执行 |
| `cron/delete` | `{id}` | 删除任务，不删除历史；正在运行时拒绝 |
| `cron/run` | `{id}` | 立即异步执行一次；已运行时拒绝，不改变日历安排 |
| `cron/logs` | `{id}` | 最近 20 次执行记录，按时间从早到晚 |

`cron/*` 复用同一数据目录下用 `sprout serve start` 启动的常驻服务。管理操作不占用当前对话轮次；`shutdown` 只结束当前连接对应的 stdio 服务，不停止调度。创建示例：

```json
{"jsonrpc":"2.0","id":1,"method":"cron/create","params":{"schedule":"daily 08:00","prompt":"搜索今日 AI 新闻","timezone":"Asia/Shanghai"}}
```

`schedule` 也可直接传 `0 8 * * 1-5` 等五段表达式，语法见 [定时任务](cron.md)。所有方法返回 `{jobs, id?, logs?}`。任务编号 `id` 为正整数，不是 JSON-RPC 请求编号。每项任务含 `id`、`schedule`、`prompt`、`cwd`、`enable`、`running`，有指定时区时带 `timezone`，有下次执行时间时带 `next`。`logs` 非空时每项含 `started`、`finished`，有会话文件时带 `session` 路径，失败时带 `error`。时间为带偏移的 RFC 3339 格式。

`initialize` 的结果：

```json
{
  "protocolVersion": 1, "version": "2026.11.16", "model": "deepseek/deepseek-flash",
  "provider": "deepseek", "cwd": "D:\\work", "dataDir": "D:\\sprout\\data\\.sprout",
  "tools": ["bash", "read"], "vision": false, "effort": "high",
  "available": true, "disabled": "", "notices": []
}
```

`available` 为 false 时（缺 API Key 等）服务照常运行，`disabled` 是原因；此时 `turn/start` 与 `session/new` 返回 `-32002`。
`initialize` 不要求先调用，可以随时调用以刷新信息。`capabilities` 声明客户端愿意回答哪几类服务端请求（见「服务端请求」），
每次 `initialize` 都以最新一次为准，不带或格式不对都当作什么都不支持，不会让 `initialize` 失败。

`session/new` 的 `cwd` 是服务端已有目录的绝对路径。空闲且没有排队输入时才能新建；不指定或与当前目录相同则沿用运行时。跨目录时保留模型和思考档位，重新加载项目指令、记忆、技能、工具、插件、Hooks 与 MCP，不改变进程工作目录。装配失败时原会话和工作区不变。切换成功后，新任务以所选目录为准，已有定时任务的目录不变。

`session/list` 传 `archived: true` 时只列归档区，使用归档列表返回的 `path` 调 `session/unarchive`。归档、移回、生成标题和整理会话均在空闲时启动。`session/title`、`session/tidy` 和 `memory/organize` 完成后才返回响应；运行期间可用 `turn/cancel` 中止，已完成的更改不回滚。`failed` 为单项失败说明列表，无失败时可为 `null`。

`subagent/*` 在生成中和空闲时都能用。`id` 是启动子代理的工具调用编号。任务不存在、已结束、发送空消息或单独取消前台任务返回 `-32602`。取消主轮只影响该轮派出的任务。切换会话或分支会终止原会话的任务。

`initialize` 可带 `skills`（已启用的技能名）和 `workflow`（当前交互任务，含 `kind`、`label`，按类型附带 `task`、`next` 或 `path`）。只查询任务可以用 `workflow/status`。

**交互任务**（与 [TUI 命令](slash-commands.md) 同一套规则）：

- `workflow/start` 示例：`{"kind":"goal","text":"修好失败的测试并验证"}`、`{"kind":"loop","text":"5m 查看构建状态"}`。目标最多 10 轮，循环间隔至少 1 秒，从上一轮结束起算，不积压；用户队列优先。服务端负责调度，自动续轮直接发送事件。切换会话、分支或关闭该 RPC 服务都会停止自动任务；恢复不会重启循环。`workflow/stop` 不打断等待期间另开的普通对话。
- `{"kind":"plan"}` 可附 `text` 发起首轮讨论。计划与自动任务互斥。后续普通输入保持只读；讨论中 `turn/queue` 返回 `-32001`，`turn/cancel` 仅取消本轮。退出用 `workflow/stop`。恢复会话时根据最后一轮重新关联计划，不自动执行。
- 先 `plan/read`，用户确认后调用 `plan/execute`。服务端重新读取文件，标识或正文不一致返回 `-32602`，需重新查看确认；确认成功才恢复普通工具并执行。没有可读文档时返回 `-32003`。

`turn/start`：

- `invokeSkill: true` 时按 `/技能名 任务` 展开单行输入。未知名称、多行文本保持原样；已停用或读取失败的技能返回 `-32602`。默认不展开，`turn/queue` 同样适用。

- `text` 与 `images` 不能都为空。图片每一项二选一：`path` 是本地路径（相对路径以服务进程的工作目录为准）；`data` 是 base64（不含 `data:` 前缀），给拿不到本地路径的客户端（如浏览器）用，`name` 只用于展示。
  两者都按内容嗅探类型，超过 3 MB 或长边超过 2000 像素时自动缩放压缩（规则见 `docs/m2-vision.md` §6.1）；读不了、两者都给或都没给时整个请求返回 `-32602`，不会开始这一轮。文本里写的图片路径**不会**自动附加（与 TUI / `run` 不同），程序调用方应显式放进 `images`。
- 响应先于本轮的任何事件写出。一轮进行中再调用返回 `-32001`；要排队用 `turn/queue`。
- 一轮结束以 `turn.finished` 事件为准；收到它之后服务端已经空闲，可以立刻开始下一轮。

`turn/queue`（排队；TUI 新开一轮时合并连续普通文字的行为不适用于 RPC）：

- 一轮进行中（或 `session/compact` 进行中）排进队列。内核在当前这批工具执行完后、或等待后台任务时取走全部排队输入，每条推一个 `user.queued` 事件，属于当前这一轮。
- 模型给出最终答案时还没被取走的，在这一轮的 `turn.finished` 之后由服务端按顺序作为新的一轮自动开始，各自有新的轮号和 `turn.started`。客户端恰好在这之前 `turn/start` 了新的一轮时，剩下的由那一轮取走或在它之后再开始。
- `turn/cancel` 不清空队列：取消的是这一轮的回答，不是这些提问。要丢掉排队内容用 `turn/unqueue`。
- 队列每次变化推一个 `queue` 通知（见「通知」）。

会话方法：

- `session/list` 的每一项是 `{id, path, prompt, name, cwd, provider, model, updated, turns, current}`。`prompt` 是第一条提问，
  `name` 是起过的名字（没有为空），`updated` 是 RFC 3339 时间，`current` 表示正在写的会话。没有会话时是空数组。
- 重命名和删除用 `path` 定位，取 `session/list` 里的值；路径必须在数据目录的 `sessions/` 下。
- `session/resume` 的 `selector`：空串或 `latest` 是最近使用的，1～3 位数字是 `session/list`（`all` 为 false）里的序号（从 1 起），
  以 `.jsonl` 结尾的是会话文件路径（用来恢复别的目录的会话），其余按 ID 前缀匹配。
  `events` 的元素和 `event` 通知的 `params` 相同，但**不带 `turn`**：`turn` 是本进程 `turn/start` 的编号，历史轮次没有对应编号；按 `turn.started` 分轮即可。
  `notice` 说明恢复情况（换了模型时丢弃了旧的思维链、会话属于别的目录等）。
- `session/compact` 要调一次模型，**结束后**才写响应；期间算作忙碌（`turn/start`、`session/resume` 等返回 `-32001`），
  可用 `turn/cancel` 取消，取消后返回 `-32005`。压缩不是一轮对话，不推送 `event`。`focus` 是希望摘要侧重的内容。
  `keepLast` 为 true 时只摘要最近一轮之前的对话，最近一轮（最后一条用户消息及之后）原样留在历史里，`dropped` 是被摘要替代的条数；只有一轮对话时返回 `-32006`。
- `session/tree` 的 `nodes` 按 `turn` 升序；`parent` 为 0 表示接在会话开头，`current` 是下一次提问接在第几轮之后。`reply` 是该轮最后一段文字回复，压成一行并截断；`prompt` 是原文。当前会话还没有提问时返回 `-32003`。规则见 `docs/session-format.md`「分支与会话树」。
- `session/navigate` 的 `turn` 必须显式给出（0 是合法值），缺少或为负数时返回 `-32602`；轮次不存在、当前会话还没有提问时返回 `-32003`。结果格式与 `session/resume` 相同，`events` 是新位置上重放出的历史。切换只在会话文件里追加一条 `branch` 记录，原来的分支仍可切回。要“改问”某一轮，切到它的 `parent` 再用新内容 `turn/start`。
- `session/resume`、`session/navigate`、`session/compact` 在忙碌时返回 `-32001`，`session/tree` 随时可调；这几个方法在不可用时都返回 `-32002`；`session/list`、`rename`、`delete` 随时可调。

模型与思考程度（与 TUI 的 `/model`、`/effort` 是同一套实现，切换结果会记住，下次启动沿用）：

- 管理已有供应商时先 `model/provider`，拉取和保存都传回 `revision`。配置文件已变化时重新读取；新增供应商不传版本，名称不能重名。`baseUrl` 是带协议版本前缀的服务根地址，不含鉴权信息、查询串或 `/models`。留空的 `apiKey` 只在原地址使用已保存的密钥，环境变量优先。新供应商必须提供密钥。拉取不跟随重定向，超时 20 秒，失败不返回供应商响应体。
- `models` 为模型 ID 到 `{contextWindow?, maxOutput?, tools?, vision?, maxTokensParam?}` 的对象。`model/discover` 用供应商返回的参数优先，缺的用本地 models.dev 目录补全，未知字段省略。`model/save` 接受所选模型的完整集合（允许 `{}`，不可省略）；未选择的从该供应商移除。`locked` 是模型 ID 到锁定原因的对象，当前、默认和 `fastModel` 引用的模型不能通过取消勾选移除。已有 `effort` 等面板外字段保留。保存不改变可用的当前模型；若启动时没有密钥，保存非空集合后启用当前模型或新供应商按 ID 排序的首个模型。
- `model/delete` 使用 `model/list` 返回的 `revision`，不需要渠道密钥。`kind: "model"` 必须提供该渠道下的完整 `model` ID，删除最后一个模型后保留渠道；`kind: "provider"` 不带模型 ID，移除该渠道及其全部模型。不能删除当前模型或所在渠道。若涉及 `default` 或 `fastModel`，需明确传入 `replacement`（当前模型的完整 `ref`），只更新受影响的引用。配置版本过期或替代模型已切换时拒绝删除。
- `model/switch` 的 `ref` 是 `provider/model`，取 `model/list` 里的值。会重建 agent，所以忙碌时返回 `-32001`。
  模型不存在返回 `-32004`；其他失败（如新模型缺 API Key）返回 `-32603`，仍用原模型。切到当前模型算成功，`notice` 说明已经在用。
  对话历史原样带过去，但丢弃旧模型的思维链；会话仍写进同一个文件。新模型有同名档位就沿用，否则用它的默认档位，结果在 `effort` 里。
- `effort`（`initialize`、`model/switch`、`effort/list` 的 `current`）在模型没有在 `models.jsonc` 声明 effort 时为空，
  此时 `effort/list` 的 `levels` 为空数组，`unsupported` 说明怎么配置。`detail` 用该协议的真实字段名描述这一档会发送什么。
- `effort/set` 的 `name` 不区分大小写。只改思考参数、不重建 agent，所以**一轮进行中也能调**，从下一次模型请求起生效。
  档位不存在或模型不支持 effort 返回 `-32004`。
- `model/list`、`effort/list` 随时可调；`model/switch`、`effort/set` 不可用时返回 `-32002`。

### 扩展设置

`initialize.contextWindow` 是实际生效的上下文窗口。`initialize.cost` 为会话费用估算（美元），无单价为 `—`，部分缺价为 `≥`。和 TUI 一样，主模型按各轮当时的价格累计，重放时按当前价格估算；子代理优先使用派出时的价格快照。

`memory/*` 只接受 `memory/list` 返回的 `scope` 和文件名，不接受任意路径。修改、整理、`context/get` 和运行时重载须在空闲时进行，冲突返回 `-32001`。`context/set` 在生成中也可用，下次请求生效。

`instructions/save` 只接受 `instructions/list` 列出的可编辑路径。仅列出数据目录和当前工作目录的 AGENTS.md，缺失时可新建；不列出或编辑父目录的文件。符号链接和超过 32 KiB 的预览不可写；原文有变化或新内容超过 32 KiB 时拒绝保存。保存空白内容会让该文件退出提示词，不删除文件。

`settings/list` 返回六个数组。`scope` 标记来源（全局、项目或插件）。插件提供的 `mcp`、`skills` 和 `hooks` 条目保留 `scope: "插件"`，另用 `pluginScope` 标明所属插件的作用域（全局或项目），供界面分组。

- `mcp`：`{name, scope, enabled, transport, version, status, tools: [{name, enabled}]}`。状态为 `connecting`、`connected`、`disconnected`、`disabled`、`failed` 或 `unsupported`。不返回 URL、认证信息或启动命令。
- `skills`：`{name, scope, enabled, description, path, broken}`。`broken` 非空时表示注册后加载失败。
- `hooks`：`{event, name, scope, dir, matcher, async, sequential, timeoutMs}`。只列已生效的命令处理器，不返回命令内容或参数。
- `instructions`：`{scope, path, text}`，按系统提示词的拼接顺序列出当前实际加载的 AGENTS.md，遵循相同的截断规则。

- `tools` 提供内置和外部工具名、类型、是否启用及是否已接入，不返回外部命令。
- `plugins` 提供插件 ID、来源、版本、描述、开关、组件名与加载错误。

`settings/set` 通过 `kind: "tool"` 按工具名切换、`kind: "plugin"` 按插件 ID 切换。`enabled` 必须显式传布尔值。`kind: "skill"` 按注册名开关技能；`kind: "mcp"` 按服务端名开关服务，附带 `tool` 则只修改对应的原始工具名。写回条目所属的全局或项目配置，插件提供的 MCP 和技能不能独立切换。对话或压缩期间返回 `-32001`；后台子代理未结束时不修改 MCP。启用服务端时即使连接失败，开关也可能已写回，可再调用 `settings/list` 查看状态。

## 通知

`chore` 通知 `{name}` 标记生成标题、会话整理或记忆整理的开始和结束（结束时名字为空），进行中 `initialize.chore` 同步返回任务名。批量会话任务另发 `chore/progress` 通知 `{done, total}`。这些任务不生成虚构的对话轮次。

**`event`**：内核事件，`params` 是 `{turn, kind, ...字段}`。`kind` 与各字段语义见 `docs/events.md`，线上字段如下：

| kind | 字段 |
| --- | --- |
| `turn.started` | 自动任务实时轮次附带 `automatic: true`；`prompt`、`images: [{name, mediaType, bytes, path?, source?}]`（不含 base64） |
| `user.queued` | 同 `turn.started`。`turn/queue` 排进去的输入被内核取走时推送；[Stop Hook](hooks.md) 要求继续时也会推送带 `[Stop Hook]` 前缀的反馈；`session/resume` 重放排队过的会话时也会有 |
| `message.delta` / `reasoning.delta` | `text` |
| `message.completed` | `content`、`reasoning`、`toolCalls: [{id, name, arguments}]`、`stopReason`、`reasoningTokensEst` |
| `tool.requested` | `id`、`name`、`arguments`（JSON 字符串；[Hook](hooks.md) 改写时显示改写后的参数，`message.completed` 仍是模型原始调用） |
| `tool.finished` | `id`、`name`、`command`、`stdout`、`stderr`、`exitCode`、`truncated`、`timedOut`、`cancelled`、`durationMs`、`content`、`error`、`images: [{name, mediaType, bytes, path?}]`（不含 base64；`path` 相对会话目录）、`tokensEst`：内核对 `content` 的 token 估算（这次结果占进上下文的大致长度）、`change?`：只在 `edit`、`write` 成功时出现，`{path, created, added, removed, hunks: [{oldStart, newStart, lines}], truncated}`，`lines` 每行以 `+` / `-` / 空格开头（删除行按原文行号计，其余按新文件）、`background`：为 true 表示调用转入了后台，`content` 是占位说明，结果之后以同一 `id` 的 `background.finished` 推送 |
| `background.finished` | 字段同 `tool.finished`（没有 `background`，`images` 总为空），另有 `message`：作为用户消息写进历史的完整文本。后台子代理可能在发起轮结束后才送达；按 `id` 匹配，不能仅按轮号匹配 |
| `usage` | `inputTokens`、`outputTokens`、`totalTokens`、`reasoningTokens`、`cacheReadTokens`、`cacheWriteTokens`、`contextTokens`（内核认定的上下文占用，见 `docs/events.md`；旧会话为 0） |
| `retrying` | `attempt`、`max`、`delayMs`、`reason` |
| `compacted` | `mode`、`tokensBefore`、`tokensAfter`、`dropped`、`summary`、`error`、`manual`、`splitTurn` |
| `interrupted` | `reason`、`content`、`reasoning`、`partial` |
| `error` | `message`、`retryable` |
| `turn.finished` | `reason`：`stop` / `cancelled` / `error` / `max_steps` / `length` |
| `subagent` | `id`（启动它的 `agent` 调用的 id；后台调用的子代理事件在 `tool.finished` 与 `background.finished` 之间到达）、`agent`（子代理类型）、`model`（provider/model）、`price`（仅用量事件，字段见会话格式；旧记录可能缺失）、`event`：子代理的一个事件，字段同本表，有 `kind` 但没有 `turn`。不推送增量；`session/resume` 重放出的只有内层为 `usage` 的这一种（见 `docs/subagents.md`） |

两轮之间收到的子代理进度和结果用 `turn: 0`，不会额外发 `turn.started` 或 `turn.finished`。若在后续轮次中转发，轮号为接收时的轮次。报告只进入一次历史。

**`request/cancelled`**：`{id}`，关闭对应的服务端请求。后台子代理可能仍在等待输入，不能在主轮结束时关闭全部表单。

**`notice`**：`{message, tone?}`。回合准备时的 MCP 连接或工具接入失败带 `tone: "warn"`，表示不阻断对话的警告；省略时为普通提示。

**`queue`**：`{items: [{text, images: [{name, mediaType, bytes}]}]}`，排队内容的完整列表（不含 base64），每次变化（排入、被取走、自动开始、清空）都推一次。

## 服务端请求

MCP 服务端可以在工具调用中途向用户要输入（elicitation）或请求借用模型（sampling）。TUI 里这是一个表单或确认框；
`sprout serve` 把它们作为 **JSON-RPC 请求从服务端发给客户端**，客户端回响应后工具调用才继续。

- 客户端必须在 `initialize` 的 `capabilities` 里声明对应能力（`{"elicitation": true}`、`{"sampling": true}`）。
  没声明就不会发请求：对应的 MCP 调用直接失败并把原因返回给模型，不会等待。
  MCP 服务端那边也只会在 sprout 声明了能力后才发这类请求。
- 请求的 `id` 是字符串 `srv-N`，与客户端自己的数字 `id` 不会冲突。客户端用同一个 `id` 回 `result` 或 `error`。
  收到客户端回的 `error`、连接结束（stdin 关闭或 `shutdown`），都会让等待中的请求立刻结束，不会把进行中的一轮挂住。
- 服务端请求可以与 `event` 通知交错出现，也可能同时有多个未答的请求，按 `id` 对应即可。
- 同样的请求在 `sprout run` 里不发起：那里没有人可问，服务端拿到的是“客户端不支持”。

**`mcp/elicit`**：填表。

```
← {"jsonrpc":"2.0","id":"srv-1","method":"mcp/elicit","params":{"server":"fs","message":"请填写部署参数",
    "fields":[{"name":"env","title":"环境","kind":"enum","choices":["dev","prod"],"labels":["开发","生产"],"required":true},
              {"name":"count","kind":"integer","default":3}]}}
→ {"jsonrpc":"2.0","id":"srv-1","result":{"action":"accept","values":{"env":"prod","count":3}}}
```

- `fields` 按服务端声明的顺序给出。字段 `kind` 是 `string`、`number`、`integer`、`boolean`、`enum`；
  `enum` 带 `choices`（取值）与可选的 `labels`（展示名，与 `choices` 对应）。`title`、`description`、`default` 可缺省。
  嵌套对象、数组类型的 schema 不支持，服务端会收到参数错误；URL 模式（`mode: "url"`）同样不支持。
- `action` 取 `accept`、`decline`（明确拒绝）或 `cancel`（没有表态就放弃）。只有 `accept` 带 `values`，其他情况的 `values` 被忽略。
- `accept` 时 sprout 会校验 `values`：必填字段必须有值，类型要对（`integer` 必须是整数，`enum` 必须是 `choices` 之一），
  不能出现表单里没有的字段。校验不通过当作这次请求失败，值不会交给 MCP 服务端。非必填字段可以不填。

**`mcp/elicitUrl`**：仅发给声明 `elicitationUrl: true` 的客户端。参数 `{server, message, url, elicitationId?}`。客户端先展示来源和目标 URL，明确同意后在客户端打开，返回 `{action: "accept"}`、`{action: "decline"}` 或 `{action: "cancel"}`。不回传网页内容或凭证，不复用表单能力。

**`mcp/sample`**：MCP 服务端请求用当前模型生成一段回复。

```
← {"jsonrpc":"2.0","id":"srv-2","method":"mcp/sample","params":{"server":"fs","message":"服务端要借用当前模型生成一段回复（最多 512 token）。\nuser：总结一下"}}
→ {"jsonrpc":"2.0","id":"srv-2","result":{"action":"accept"}}
```

- `message` 是请求内容的摘要（最大 token 数、系统提示与各条消息的首行），给用户确认用。`action` 为 `accept` 时 sprout 用当前模型（不带工具）完成请求，
  其余取值都算拒绝，MCP 服务端收到拒绝的错误。客户端应当让用户确认，不要自动同意。

## 错误码

| 码 | 含义 |
| --- | --- |
| `-32700` | 不是合法 JSON（`id` 为 null） |
| `-32600` | 不是合法请求：缺 `jsonrpc: "2.0"` 或 `method`、`id` 类型不对、批量请求 |
| `-32601` | 未知方法 |
| `-32602` | 参数无效 |
| `-32603` | 内部错误 |
| `-32001` | 已有一轮对话或压缩在进行 |
| `-32002` | 当前不能对话，`message` 是原因 |
| `-32003` | 会话操作失败：找不到、选择器有歧义、不能删除当前会话、路径不在 `sessions/` 下等 |
| `-32004` | 要切换的模型或思考档位不存在 |
| `-32005` | 操作被 `turn/cancel` 取消（目前只有 `session/compact`） |
| `-32006` | 压缩失败：没有可压缩的对话（含 `keepLast` 时只有一轮），或生成摘要失败；历史保持原样 |
| `-32007` | 定时任务操作失败：常驻服务未运行、时间无效、编号不存在或任务状态不允许等 |
| `-32008` | 修改扩展设置失败，例如配置写入失败、插件托管的条目、MCP 连接失败 |

## 会话与 MCP

- 一个进程同一时刻只有一个活动会话，和 TUI 一样记录到 `sessions/` 下（格式见 `docs/session-format.md`）。
  启动时 `-c` / `--resume` 恢复会话，运行中用 `session/resume` 切换。
- MCP 在后台连接，不阻塞启动。连好之前的提问只用内置工具；连好（或服务端通知工具列表变了）之后，
  在下一次 `initialize` 或 `turn/start` 时接入，连接失败的提示放进 `initialize` 的 `notices` 或作为 `notice` 通知推送。

## 示例

```
→ {"jsonrpc":"2.0","id":1,"method":"turn/start","params":{"text":"你好"}}
← {"jsonrpc":"2.0","id":1,"result":{"turn":1}}
← {"jsonrpc":"2.0","method":"event","params":{"turn":1,"kind":"turn.started","prompt":"你好","images":[]}}
← {"jsonrpc":"2.0","method":"event","params":{"turn":1,"kind":"message.delta","text":"你好！"}}
← ...
← {"jsonrpc":"2.0","method":"event","params":{"turn":1,"kind":"turn.finished","reason":"stop"}}
```
