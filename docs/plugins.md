# Sprout 插件

**轻量插件 `bundle` 已实现，深度插件 `wasm` 仍在规划。** 轻量插件是一个文件夹，按需组合 Hook、MCP、Prompt、Skill 和自定义子代理。无需 SDK、插件市场或额外运行时。

## 1. 直接试用

最小示例 [demo](../examples/plugins/demo) 只有 `plugin.jsonc` 和 `prompts/hello.md`。把 `demo/` 复制到 `<数据目录>/plugins/`，重启或在 `/plugins` 按 `r`，发送 `/demo:hello 树萌芽`，模型就会用一句中文向你打招呼。

要体验多组件组合，把 [code-review 示例](../examples/plugins/code-review) 整个目录复制到以下任一位置：

- 全局：`<数据目录>/plugins/code-review/`（`sprout datadir` 查看数据目录）。
- 项目：`<工作目录>/.sprout/plugins/code-review/`（只认启动目录，不向上查找）。

启动 Sprout 或在 TUI 输入 `/plugins` 按 `r`，然后发送 `/code-review:check 检查当前改动`。示例只用了 Prompt、Skill 和 Agent，无需额外脚本或 MCP 服务。

**默认信任并启用**，包括项目自带的 Hook 和已开启的 MCP 服务。命令使用当前用户的权限和环境。只扫描 `plugins/` 的直接子目录，按清单 ID 识别，与文件夹名字无关。项目同 ID 整包优先，停用项目包时不回退到全局包；同一层 ID 重复时使用目录名排序靠前的一份并提示。项目目录与数据目录重合时只加载一次。

## 2. 目录约定

```text
code-review/
├── plugin.jsonc             # 必需
├── hooks.jsonc
├── mcp.jsonc
├── prompts/check.md
├── skills/checklist/SKILL.md
├── agents/reviewer.md
├── scripts/                 # 脚本，由 Hook 或 MCP 引用
└── assets/                  # 静态资源，不自动执行
```

`plugin.jsonc` 只需要 `id` 和 `kind`。ID 最长 32 字符，首字符为英文字母或数字，其余还可用 `-`、`_`。其余字段用于展示：

```jsonc
{
  "id": "code-review",
  "kind": "bundle",
  "name": "代码审查",
  "version": "1.0.0",
  "description": "检查当前改动",
  "author": "团队名称"
}
```

| 组件 | 加载与调用 |
| --- | --- |
| Prompt | `prompts/*.md` 的文件名去掉扩展名即命令名。`/code-review:check 参数` 将正文中的 `$ARGUMENTS` 替换为参数原文；没有占位符则另起一段追加。仅展开一次，不执行参数。展开后才进入 `UserPromptSubmit` 和会话历史。 |
| [Skill](skills.md) | `skills/` 自动发现并按需读取。模型看到 `code-review:checklist`；TUI 可手动输入 `/code-review:checklist 任务`。同包 Prompt 与 Skill 不可重名。 |
| [Agent](subagents.md) | `agents/*.md` 沿用子代理定义格式。主代理通过 `agent` 工具的 `agent` 参数指定 `code-review:reviewer`，不增加嵌套层数。 |
| [Hook](hooks.md) | 根目录 `hooks.jsonc`。同一事件先执行独立全局、项目配置，再按插件 ID 排序执行插件规则，沿用原有分组、拦截和改写语义。带 `args` 的命令从插件根目录启动；shell 命令仍在项目工作目录运行。 |
| [MCP](mcp.md) | 根目录 `mcp.jsonc` 的 `servers` 配置沿用 `enable` 开关。服务端名为 `插件ID:服务端名`，工具名沿用 MCP 原有规则。支持 `sprout mcp login code-review:git`。stdio 的 `cwd` 默认是插件根目录，相对路径也按此解析。 |

插件 Hook 和本地 MCP 进程额外获得两个环境变量，不改动宿主进程的环境：

- `SPROUT_PLUGIN_ROOT`：插件根目录，放脚本和资源。MCP 的 `args` 可写 `"${SPROUT_PLUGIN_ROOT}/scripts/server.js"`。
- `SPROUT_PLUGIN_DATA`：当前层的 `plugin-data/<插件ID>/`，与 `plugins/` 同级。更新或移除插件文件夹不会清除此处的数据。项目层有本地运行数据时可将 `.sprout/plugin-data/` 加入 `.gitignore`。

## 3. 启停与重载

TUI `/plugins`：`↑↓` 选择、`空格` 启停、`Enter` 展开详情、`r` 重新扫描和加载、`Esc` 关闭。状态栏显示已加载数/发现数，没有插件时显示 `—`。启停和重载保留当前对话；有跨轮子代理运行时等它结束再操作。重载重新连接插件 MCP，不重连独立服务端，不回放已发生的会话事件。

首次改开关时，在对应的 `<数据目录>/plugins.jsonc` 或 `<工作目录>/.sprout/plugins.jsonc` 中记录，例如：

```jsonc
{
  "code-review": false // 停用整个包
}
```

组件只在内存中合并，不复制到独立的 `skills.jsonc`、`hooks.jsonc` 或 `mcp.jsonc`。插件技能和服务端由 `/plugins` 统一启停。修改包内文件后按 `r` 或重启；卸载时移除插件文件夹后同样重载。TUI、CLI、RPC 和 WebUI 共用运行时；管理面板和手动技能触发是 TUI 功能。

## 4. Wasm 插件规划

Wasm 插件用于需要主动调用宿主能力和跨轮维护状态的场景，例如动态拆分审查任务、跟踪多个子代理并合并进度。它将复用轻量包的管理入口和 Hook 事件，不新增常驻 JSON-RPC 插件协议，也不内嵌 JavaScript 或 Lua 解释器。

目标是使用**标准 Go 工具链和 Rust 工具链**各自编译模块，不要求 Go 开发者改用 TinyGo。候选宿主为纯 Go 的 `wazero`，保持 Sprout 单二进制、无 CGO 和 Termux 可编译。先验证 WASI Preview 1 路线（Go `wasip1/wasm`、Rust `wasm32-wasip1`），不预设任意 `.wasm` 文件都能直接加载。

1. **最小接口**：约定模块初始化、事件分发、销毁和宿主调用，明确接口版本、数据编码、内存归属与释放。两种语言各提供一个相同的工具参数改写示例，验证连续调用、状态隔离、超时退出和错误恢复，再固定 ABI。
2. **深度扩展**：先开放工具注册和当次模型上下文构造，再开放会话状态、子代理启动 / 追加消息 / 取消与结果订阅。模型调用、工具调度、费用统计和历史写入仍由内核负责，不直接暴露 Go 结构体或允许插件改写会话文件。
3. **界面反馈**：通过结构化通知、进度和状态栏数据展示工作流；不直接注入终端控制序列、HTML 或前端脚本。没有对应组件的入口退化为文本或事件。

模块只获得宿主显式提供的接口，不默认继承宿主环境变量和整个文件系统。限制实例内存与单次执行时间；实例异常时隔离故障并回收资源。Wasm 模块自身的隔离不代表它请求宿主执行的工具也在沙箱中。
