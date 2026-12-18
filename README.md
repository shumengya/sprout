# Sprout（萌芽）

跨平台、通用型、可嵌入的 Go Agent Runtime。内核是一个 ReAct（Reason + Act）循环，TUI / WebUI / CLI / JSON-RPC 只是它的外壳。

## 是什么

现有 agent 大多把「内核」和「界面」焊死在一起：终端版不能给网页用，SDK 版又缺交互能力。Sprout 把两者拆开：

- **内核**：ReAct 循环、LLM 调用、工具执行、会话状态。
- **外壳**：TUI、WebUI、CLI、JSON-RPC 四种入口，共用同一套内核、工具和会话。

同一个会话可以在终端里开始，在网页里继续，也可以被其他程序通过 JSON-RPC 调起。内核不假设自己在跟人还是跟程序打交道。

## 设计目标

- **通用**：不绑定编码场景。编码只是内置工具集与提示词的一种组合。
- **模块化**：core / provider / tool / surface 之间只通过接口和事件通信。
- **跨平台**：Windows 优先开发，目标覆盖 macOS、Linux、Android Termux；单二进制，不依赖 CGO。
- **可审计**：完整事件流落盘，会话可重放；权限模块后续作为独立模块加入。
- **自研**：参考现有 agent 的公开设计，不 fork、不复制代码。

## 四种入口

| 入口 | 场景 | 形态 |
| --- | --- | --- |
| TUI | 日常交互（主入口） | 全屏终端界面，流式输出与工具调用可视化 |
| WebUI | 远程 / 图形化操作 | 独立模块，浏览器访问同一内核 |
| CLI | 脚本组合 | 非交互，stdin/stdout，适合管道与自动化 |
| API | 被其他程序调用 | 默认 JSON-RPC，可作为 SDK 后端 |

## 技术选型

| 主题 | 选择 | 理由 |
| --- | --- | --- |
| TUI | Bubble Tea v2 + lipgloss + bubbles（Markdown 用 goldmark 解析、自己画成终端文本，代码高亮用 chroma，不依赖 glamour） | v2 于 2026-02 稳定；Crush 同栈；纯 Go，Termux 可编译 |
| LLM 协议 | OpenAI Chat Completions → OpenAI Responses → Anthropic Messages → Google Gemini | 先覆盖最广的兼容协议，再补新协议与原生协议 |
| 模型配置 | `models.jsonc`（JSONC，可写注释） | 供应商、模型、能力、默认参数集中配置；用户配置统一 JSONC |
| 内部状态 | JSON / JSONL | 用户很少直接编辑，保持严格、好解析 |
| 会话 | JSONL 追加写，按工作目录分组 | 无 CGO、可恢复、可重放；目录形如 `<exeDir>/data/.sprout/sessions/--<工作目录 slug>--/<时间戳>_<id>.jsonl` |
| 数据目录 | `<exeDir>/data/.sprout`（安装级/系统级） | 默认跟随二进制；`sprout datadir home` 可改用 `~/.sprout`，`--data-dir` / `SPROUT_DATA_DIR` 可覆盖 |
| 工具 | `bash`、`powershell`、`read`、`write`、`edit`、`delete` | 六个内置工具地位相同，都由数据目录的 `tools.jsonc` 显式启用（`"enable": true`）才会交给模型；只有 `bash` / `powershell` 额外要求本机装有可用的 shell，见 `docs/tools.md` |
| 系统提示词 | 数据目录的 `SYSTEMPROMPT.md`（Go `text/template` 模板） | 缺失或为空时写入内置模板；环境、工具、识图等动态内容用 `{{.Cwd}}`、`{{if .Has "bash"}}` 等占位，见 `docs/system-prompt.md` |
| 用户说明 | 数据目录与工作目录各级的 `AGENTS.md` | 全局说明 + 从上到下的项目说明，追加在系统提示词末尾，见 `docs/system-prompt.md` |
| [长期记忆](docs/memory.md) | 数据目录和工作目录 `.sprout/` 下各自的 `memory/MEMORY.md` | 每轮加载索引，按需读取主题文件；`/memory` 查看、编辑、删除和启停，`/context` 单列占用 |
| 权限 | 暂不实现 | 默认完全权限；后续做成独立模块，不混进内核 |

## 项目结构

```text
cmd/sprout/              主入口：解析参数、装配组件、启动入口
internal/
  agent/                 ReAct 内核
    event/               事件与命令协议
    session/             JSONL 会话
    config/              models.jsonc 与运行配置
    platform/            shell / 路径 / 终端差异
    tool/                工具接口与注册表
      shell/             bash / powershell 共用的进程执行器
      bash/
      powershell/
      file/              read / write / edit / delete 文件工具
      external/          tools.jsonc 里用 exec 声明的外部命令工具
    skills/              Agent Skills 发现、frontmatter 解析与目录渲染
    hook/                Agent Hook 命令与决策协议（hooks.jsonc）
    mcp/                 MCP 客户端（stdio / Streamable HTTP）与工具适配
  provider/              模型渠道商
    openai/              Chat Completions + Responses
    anthropic/           Messages
    google/              Gemini
    transport/           四种协议共用的 HTTP / SSE 传输层
  media/                 图片读取、类型嗅探与大小限制
  tui/                   Bubble Tea v2 终端界面
  cli/                   非交互 CLI
  workflow/              TUI 和 RPC 共用的目标、循环、计划与技能触发规则
  webui/                 WebUI 后端（sprout web：鉴权、JSON-RPC 转发、SSE、嵌入前端）
  rpc/                   JSON-RPC 服务（sprout serve，stdio）
web/                     WebUI 前端（原生 DOM + TypeScript + CSS Modules；pnpm / Vite 构建，产物嵌进程序）
docs/                    设计文档
examples/                数据目录各配置文件的模板（与内置模板逐字一致，测试保证）
tools/release/           发布打包工具
```

小模块（事件、会话、配置、平台、工具、skills、MCP）挂在内核 `agent/` 下；`provider`、`media`、`tui`、`cli`、`webui`、`rpc` 是平级的大组件。所有组件在同一个 Go module 内，靠包边界隔离，暂不拆成多个 module。对外 API 稳定前统一放在 `internal/`，需要对外嵌出时再加 `pkg/sprout` 门面。

## 架构

```text
┌─────────────┬─────────────┬─────────────┬─────────────┐
│     TUI     │    WebUI    │     CLI     │  JSON-RPC   │
└──────┬──────┴──────┬──────┴──────┬──────┴──────┬──────┘
       │             │             │             │
       └─────────────┴──────┬──────┴─────────────┘
                            │  Event ↑   Command ↓
                    ┌───────┴────────┐
                    │  Agent Runtime │  ReAct 循环
                    └───┬────────┬───┘
                        │        │
              ┌─────────┴──┐  ┌──┴─────────┐
              │  Provider  │  │    Tool    │
              │ (LLM API)  │  │  Registry  │
              └────────────┘  └──┬─────────┘
                                 │
                    ┌────────────┴────────────┐
                    │ Session / Config /      │
                    │ Platform                │
                    └─────────────────────────┘
```

关键约束：

1. 内核不 import 任何 surface 包。
2. surface 只通过「事件流 + 命令」与内核交互，不直接调用工具或 provider。
3. provider、tool、会话存储都可替换。
4. 平台差异（shell、路径、终端）收敛在 `internal/agent/platform`。
5. WebUI 作为独立模块，优先通过 RPC 接入内核，避免与内核进程耦合。

## 交互协议（初版）

内核与所有 surface 共用一套类型化协议，定义在 `internal/agent/event`：

- **Command**（界面 → 内核）：`prompt`、`cancel`、`resume`。
- **Event**（内核 → 界面）：`turn.started`、`message.delta`、`reasoning.delta`、`message.completed`、`tool.requested`、`tool.finished`、`usage`、`retrying`、`compacted`、`turn.finished`、`error`。

TUI、WebUI、CLI、JSON-RPC 都只是这套协议的适配器。

## 当前状态

**M1（最小可用闭环）、M2（识图）与 M5 中的 MCP、skills、子代理已实现。** 终端界面、单次运行、OpenAI Chat / Responses、Anthropic Messages、Gemini 四种协议、`bash` / `powershell` / `read` / `write` / `edit` / `delete` 与外部命令工具、图片输入、JSONL 会话与恢复、自动重试、上下文压缩、MCP 工具接入（`docs/mcp.md`）、Agent Skills（`docs/skills.md`，含 `skills.jsonc` 注册表、`/skills` 面板与 `/技能名` 手动触发）、子代理（`agent` 工具，内置 general / explore，可用 `agents/*.md` 自定义，支持跨轮后台执行、`/agents` 追加消息与单独取消、按子模型计费，见 [子代理](docs/subagents.md)）、`/mcp` 面板、会话归档（`/resume` 里 Ctrl+A，`/tidy` 让模型挑出没用的会话自动归档）与 `/title` 让模型起会话标题、`sprout update` 自动更新（校验后替换程序，TUI 里是 `/update`）、可配置的底部状态栏（数据目录的 `statusline.jsonc`）均可用；M3 JSON-RPC 已实现：`sprout serve` 提供对话、取消、会话管理（新建、列出、恢复、重命名、删除、压缩）与模型、思考程度切换（`docs/rpc.md`）；M4 WebUI 已实现：`sprout web` 在本机起服务，浏览器里对话、看工具与子代理进度、管理会话与分支、切换模型与思考程度（`docs/m4-webui.md`）。已实现与未实现的逐项清单见 `TODOS.md`；真实模型服务和真实终端的手工验证状态见 `docs/m1-implementation.md` §12、§15 与 `TODOS.md` 第二节。

## 路线图

- **M0 设计**：README、AGENTS.md、M1 详细计划（`docs/m1-minimal.md`）。
- **M1 内核 + TUI + CLI**（已完成）：ReAct 循环、OpenAI Chat Completions + Responses、`bash` / `powershell`、Bubble Tea v2 TUI、单次 CLI、JSONL 会话。
- **M2 识图**（已完成）：四种协议的图片输入、会话保存图片、不支持视觉的模型自动降级，见 `docs/m2-vision.md`。
- **M3 JSON-RPC**（已完成）：会话管理、流式事件、取消，见 `docs/rpc.md`。
- **M4 WebUI**（已完成）：前端经 JSON-RPC 接入同一个内核，见 `docs/m4-webui.md`。
- **M5 扩展**：[轻量插件](docs/plugins.md)（`/plugins` 管理全局与项目插件，见 [代码审查示例](examples/plugins/code-review)）、[Agent Hook](docs/hooks.md)（全局 `hooks.jsonc` + 项目 `.sprout/hooks.jsonc`，同一事件先全局、后项目，支持分组命令、会话与子代理事件、用户输入拦截、工具改写、模型和压缩通知、结束前检查）、MCP、skills、子代理（均已实现，见 `docs/mcp.md`、`docs/skills.md`、`docs/subagents.md`）、搜索与 web 等更多工具。

M1 与 M2 之间还陆续补入了 Anthropic Messages、Gemini、`read` / `write` / `edit` / `delete`、外部命令工具、会话恢复与上下文压缩，它们不单独占里程碑编号。

## 快速开始

```bash
go build -o bin/sprout.exe ./cmd/sprout

sprout                 # 全屏终端界面，也可用 sprout tui 或 sprout cli
sprout web             # 前台启动 WebUI，Ctrl+C 退出
sprout web start       # 后台启动 WebUI，自动启动或复用当前数据目录的常驻服务
sprout web status      # 查看后台 WebUI 的地址和工作目录
sprout web restart     # 用原工作目录和启动参数重启后台 WebUI，生成新登录链接
sprout web stop        # 只停止后台 WebUI，不影响 Cron
sprout serve status    # 查看后台进程和托管的服务
sprout serve stop      # 停止后台进程及其托管的全部服务
sprout run "..."       # 单次非交互，答案写 stdout，进度写 stderr
git diff | sprout run 审一下 -   # 单独的 - 把 stdin 接在提问后面；不写提问时整段从 stdin 读
sprout run -i          # 交互模式：不进全屏界面，一行一问
sprout -c              # 恢复当前目录最近的会话（也可 sprout run -c "..."；TUI 里用 /resume 选择）
sprout --effort high   # 指定思考程度（TUI 里用 /effort 切换），档位由 models.jsonc 按模型声明
sprout models update   # 从 models.dev 更新模型窗口、输出上限和价格的本地缓存（启动时不联网）
sprout update          # 更新到 GitHub Releases 上的最新版本（校验后替换程序；--check 只检查）
```

在 TUI 里输入 `/install-sprout` 可以把当前程序注册成全局 `sprout` 命令（Windows 改用户 PATH，Linux / macOS 在 `~/.local/bin` 建符号链接），`/uninstall-sprout` 卸载。注册是原地调用，配置和会话仍在程序所在目录。

首次运行会在 `<程序所在目录>/data/.sprout/models.jsonc` 生成带注释的配置，填入 API Key（或设置对应环境变量，如 `DEEPSEEK_API_KEY`）后重启即可。想把全局配置放在 `~/.sprout` 时运行 `sprout datadir home`（`sprout datadir install` 改回，只改位置不搬数据）。也可用 `--data-dir` 或 `SPROUT_DATA_DIR` 指定数据目录；用 `go run` 开发时必须显式指定，例如 `go run ./cmd/sprout --data-dir ./data/.sprout`。

后台服务按数据目录共用一个进程。`sprout serve start` 启动定时调度，不自动开放 Web 端口；需要时在项目目录执行 `sprout web start`。不带子命令的 `sprout serve` 仍供其他程序通过 stdin / stdout 上的 JSON-RPC 2.0 驱动 Sprout，协议见 `docs/rpc.md`。

TUI 与 WebUI 都可以用 `/goal 目标`、`/loop 5m 任务`、`/技能名 任务`，也可以用 `/cron` 管理同一数据目录的定时任务。自动任务属于当前会话，关闭浏览器不会停止服务端的循环；用 `/loop stop` 主动结束。

想先讨论方案再改代码，在 TUI 或 WebUI 输入 `/plan 任务`。Sprout 只读调研，把方案存到 `<数据目录>/plans/` 下的 Markdown 文档。可以直接在对话里提修改意见，也可以用编辑器改同一份文件；用 `/plan run` 查看并确认后才执行。见 [计划模式](docs/slash-commands.md#计划模式)。

需要定时执行任务时，在 TUI 输入 `/serve start`（或在终端运行 `sprout serve start`），再输入 `/cron daily 08:00 搜索今天的 AI 新闻`。关闭 TUI 后仍会按时执行，每次生成独立会话。`/cron` 打开管理面板；`/serve` 查看状态，`/serve stop` 停止服务。Windows 下用 `/autostart` 切换登录自启，也可以用 `/autostart on` 开启、`/autostart off` 关闭。见 [定时任务](docs/cron.md)。

`sprout web` 默认监听 `0.0.0.0:3939` 并自动打开本机浏览器。同一局域网的设备使用终端打印的「局域网」链接登录，令牌每次启动都会更新。**HTTP 不加密，仅在可信网络使用，不要分享链接。** 仅限本机时用 `sprout web --addr 127.0.0.1:3939`。已有的 `webui.jsonc` 不会被覆盖，升级后可在数据目录中修改 `addr` 和 `openBrowser`。

从源码构建时要先构建前端（需要 pnpm），否则页面只有一张占位说明：

```bash
pnpm --dir web install && pnpm --dir web build
go build -o bin/sprout.exe ./cmd/sprout
```

## 非目标

- 不做 Claude Code / Codex 的协议兼容层。
- v1 不追求多 agent 编排。
- M1 不做权限审批与沙箱。
- 不引入需要 CGO 的依赖。

## 参考

设计上参考了 Crush、Codex、Claude Code、pi、opencode 等项目的公开实现与文档，只借鉴模式，不复制代码。

TUI 选型依据：[Charm v2 公告](https://charm.land/blog/v2/)、[GitLab CLI 从 tview 迁移到 Bubble Tea](https://gitlab.com/groups/gitlab-org/-/epics/19748)、[Console 对 Bubble Tea v2 的评测](https://console.dev/tools/bubble-tea-v2)。

## 发布与下载

版本号用日期，如 `2026.11.12`。每个版本提供 Windows（x64 / ARM64）、Linux（x64 / ARM64 / ARMv7）、macOS（Intel / Apple 芯片）、Android Termux（ARM64）八个平台的压缩包，单二进制、无 CGO。Termux 包与 Linux ARM64 包内容相同，单独取名只是方便直接找到。

发布说明见 `docs/releases/<版本号>.md`；打包流程、校验方法与发布前检查见 `docs/release.md`。

## License

[Apache License 2.0](LICENSE)。使用时请保留 `LICENSE` 与版权声明；本项目不对适用性作任何担保。

Copyright 2026 shumengya
