# CLI 命令

在 shell 里调用 `sprout` 时的子命令与选项。`--data-dir`、`-c`、`--resume` 写在 `run` 前后都可以；`--resume` 优先于 `-c`。

## 命令一览

| 命令 | 参数 | 作用 | 备注 |
| --- | --- | --- | --- |
| `sprout` | 无 | 启动 TUI | 默认入口 |
| `sprout tui` / `sprout cli` | `[--data-dir DIR] [-c \| --resume ID] [--effort 档位]` | 启动同一个全屏终端界面 | 与 `sprout` 等价，选项可写在子命令前后。逐行对话用 `sprout run -i` |
| `sprout` | `--data-dir DIR` | 指定数据目录 | 也可 `--data-dir=DIR`。优先级：该选项 > `SPROUT_DATA_DIR` > `sprout datadir` 的选择 > `<程序目录>/data/.sprout`。`go run` 须显式指定 |
| `sprout` / `sprout run` | `--effort 档位` | 指定启动时的思考程度，覆盖上次 `/effort` 记下的档位（`settings.jsonc`）和 `models.jsonc` 里的 `effort.default`；本次指定的值不会被记住 | 档位不存在、或当前模型没声明 `effort` 时报错退出（退出码 1），不静默忽略 |
| `sprout` | `-c`、`--continue` | 恢复当前目录最近会话后启动 TUI | 等价 `--resume latest`。失败则提示并新开会话 |
| `sprout` | `--resume ID` | 恢复指定会话后启动 TUI | `latest`、列表序号、或 ID 前缀。失败则提示并新开会话 |
| `sprout run` | 提问 | 单次运行后退出 | 多个词拼成一句。答案写 stdout，进度与错误写 stderr |
| `sprout run` | 不写提问 | 从 stdin 读提问：`cat 问题.txt \| sprout run` | 只在既没有提问文字也没有 `--image` 时读；stdin 是终端或空设备（`/dev/null`、`NUL`）时是用法错误。上限 8 MB |
| `sprout run` | 提问 `-` | 把 stdin 的内容接在提问后面：`git diff \| sprout run 审一下这个改动 -` | 单独的 `-` 可以写在任意位置；提问和 stdin 之间空一行。有提问又没写 `-` 时不读 stdin：Git Bash（mintty）里 stdin 即使没重定向也是管道，去读会一直卡住 |
| `sprout run` | `-i`、`--interactive` `[第一个提问]` | 交互模式：不进全屏界面，一行一问，同一个会话里连续对话 | 选项与 `run` 相同（`--image`、`-c`、`--resume`、`--effort`）。提示符 `> ` 和进度写 stderr，答案写 stdout。行尾写 `\` 续行；`/exit`、`/quit` 或 Ctrl+D（Windows 是 Ctrl+Z 回车）退出；生成中 Ctrl+C 只取消当前回答，在提示符下 Ctrl+C 退出（退出码 130）。某一轮失败不退出。正文里的图片路径同样自动附加。不能和 `-` 一起用 |
| `sprout run` | 同上三个选项 | 单次运行并指定数据目录或恢复会话 | 恢复失败则退出，不新开会话 |
| `sprout serve` | `[--data-dir DIR] [-c \| --resume ID] [--effort 档位]` | 在 stdin / stdout 上提供 JSON-RPC 2.0 服务，供其他程序驱动 | 协议见 `docs/rpc.md`。stdout 只走协议消息；恢复会话失败则退出（退出码 1）；stdin 结束或 `shutdown` 后退出 |
| `sprout serve start` | `[--data-dir DIR]` | 启动或复用统一后台进程，默认运行 Cron，不自动开放 Web 端口 | 每个数据目录一个进程，关闭终端不影响它。Windows 登录自启见 [定时任务](cron.md) |
| `sprout serve status` | `[--data-dir DIR]` | 查看 PID 和当前托管的模块 | 不启动服务，不输出登录令牌 |
| `sprout serve stop` | `[--data-dir DIR]` | 停止全部托管模块，取消进行中的定时任务并关闭后台 WebUI | 保留任务表和已写入的记录，不影响独立的前台 WebUI、TUI 和 stdio 客户端 |
| `sprout web` | `[--data-dir DIR] [-c \| --resume ID] [--effort 档位] [--addr HOST:PORT] [--open=false]` | 启动 WebUI，用浏览器对话 | 默认监听 `0.0.0.0:3939`，自动打开本机浏览器；可信局域网用终端打印的带令牌链接登录。仅本机用 `--addr 127.0.0.1:3939`。命令行优先于数据目录的 `webui.jsonc`（首次运行生成）。端口被占用时报错退出（退出码 1）。设计见 `docs/m4-webui.md` |
| `sprout web start` | 同 `sprout web` | 当前项目在后台启动 WebUI，常驻服务未运行时自动启动 | 每个数据目录只托管一个 WebUI。仅限本机示例：`sprout web start --addr 127.0.0.1:3939 --open=false` |
| `sprout web status` | `[--data-dir DIR]` | 查看后台 WebUI 的 PID、监听地址和工作目录 | 不显示令牌，不启动服务 |
| `sprout web restart` | `[--data-dir DIR]` | 停止并重新装配已运行的后台 WebUI | 沿用原工作目录及启动参数，重读配置并生成新登录链接。要更换项目或参数，先 `web stop` 再 `web start` |
| `sprout web stop` | `[--data-dir DIR]` | 只停止后台 WebUI | 常驻进程和 Cron 继续运行 |
| `sprout models update` | `[--data-dir DIR]` | 从 models.dev 下载模型目录，写入数据目录的 `models.dev.json` | 只在执行时联网；启动时不联网。报告本次配置里哪些模型对得上。重启后生效 |
| `sprout sessions clean` | `--older-than 时长 [--dry-run] [--data-dir DIR]` | 删除超过这么久没用过的会话（JSONL 连同 `.images/`、`.agents/`），“没用过”按会话文件的修改时间算 | 时长写 `30d`（或 `30`）、`12h`、`90m`；必须写，没有默认值。`--dry-run` 只列出不删。列表和结果写 stdout。没有提问的空会话也会清掉。也可以在 `settings.jsonc` 里设 `cleanupPeriodDays`，启动时自动清理（默认 0，不自动删） |
| `sprout mcp login` | `<服务端> [--data-dir DIR]` | 对 `mcp.jsonc` 里配了 `oauth` 的远程服务端做 OAuth 登录：打开浏览器授权，令牌存进数据目录的 `mcp-auth.json` | 浏览器打不开时打印地址让用户手动复制；等 5 分钟，Ctrl+C 取消。服务端名不存在、是 stdio 服务端或没配 `oauth` 时报错（退出码 1）。正在运行的 sprout 在 `/mcp` 面板按 `r` 重连生效。见 `docs/mcp.md`「OAuth」 |
| `sprout mcp logout` | `<服务端> [--data-dir DIR]` | 删掉该服务端保存的令牌与客户端注册信息 | 没有登录过时只提示，退出码仍为 0 |
| `sprout update` | `[--repo OWNER/NAME] [--check]` | 查询 GitHub Releases 的最新版本；有新版本时下载本平台产物，校验 `SHA256SUMS.txt`、试运行后替换当前程序，重启生效 | 默认源是 `github.com/shumengya/sprout`，`--repo` 可指向 fork。`--check` 只报告、不下载。程序目录不可写（如 Program Files）时报错，不动原程序。开发构建（`dev`）只报告最新发布，不判版本高低 |
| `sprout datadir` | `[home \| install]` | 不带参数：显示数据目录、来源和两个可选位置。`home`：之后默认用 `~/.sprout`；`install`：改回 `<程序目录>/data/.sprout` | 选择写在 `<程序目录>/data/datadir`，`--data-dir`、`SPROUT_DATA_DIR` 仍优先。只改位置不搬数据：旧目录有内容而新目录为空时提示手动复制。目标目录建不了或不可写时报错，不改选择。`go run` 下不可用。数据目录是 `~/.sprout` 时在主目录启动，`~/.sprout/skills`、`agents/` 按全局算，不算项目级 |
| `sprout` | `--version` | 打印版本 | — |
| `sprout` | `-h`、`--help` | 打印用法 | — |

## 退出码

| 码 | 含义 |
| --- | --- |
| 0 | 成功（含 `--help`、`--version`、TUI 正常退出、`run` 完成） |
| 1 | 启动失败、配置错误、`run` 失败、`run` 恢复会话失败、TUI 异常退出、`models update` 拉取失败或配置读不出来、`update` 查询失败（网络、限流、仓库没有发布）、`mcp login` 失败或服务端不适用、`mcp logout` 写令牌文件失败 |
| 2 | 用法错误（未知子命令或选项、缺少参数、`sessions clean` 没写 `--older-than` 或时长无效、`run` 没有提问且 stdin 没有重定向或为空、写了 `-` 但 stdin 没有重定向、`run -i` 又写了 `-`、`mcp` 后不是 `login` / `logout` 加一个服务端名） |
| 130 | `sprout run` / `sprout serve` / `sprout web` 被 Ctrl+C 中断；`sprout run -i` 在提示符下按 Ctrl+C 退出 |
