# 发布流程

版本号用日期，形如 `2026.11.12`；同一天要再发一版就加后缀，如 `2026.11.12-rc.1`。`sprout --version` 打印的就是这串，和 git 标签一致（标签写 `v2026.11.12`，日期版本号本身不带 `v`）。

## 通过 GitHub Actions 发布（推荐）

1. 写好 `docs/releases/<版本号>.md`，随代码提交到 `main`。先确认 CI 的 Windows、Linux、macOS、WebUI 和打包检查通过。
2. 在要发布的提交上打注释标签并推送。以下为示例，替换成新版本号：

   ```bash
   git tag -a v2026.12.20 -m "Sprout 2026.12.20"
   git push origin v2026.12.20
   ```

3. 在 GitHub 的 **Actions → Release** 查看进度。工作流取标签对应的源码，在 Ubuntu 上运行下方的完整打包流程，校验全部压缩包并试运行 Linux x64 版。构建任务只有读取权限；独立的发布任务把所有平台包和 `SHA256SUMS.txt` 上传到草稿，与 GitHub 返回的附件名称和摘要逐项核对后才公开。

带后缀的标签（如 `v2026.12.20-rc.1`）发布为预发布版，不参与 `sprout update`；补发较早的正式版不会主动替换 Latest。普通的 `main` 推送和 PR 只执行 CI，不会发布。

如需补发已推送的标签，在 **Actions → Release → Run workflow** 选择 `main`，输入完整标签；或运行：

```bash
gh workflow run release.yml --ref main -f tag=v2026.12.20
```

手动触发仍然构建指定标签，不是 `main` 的最新代码。同一标签的任务不会同时发布；重跑会替换未发布草稿中的同名附件，不会覆盖已公开版本。若标签内缺少发布说明或仍含「待补充」，需要补全后用新标签发布。

## 本地打包（不上传）

```bash
# Windows
release.cmd

# Linux / macOS
go run ./tools/release
```

默认版本号是当天日期。指定版本号：

```bash
release.cmd 2026.11.12
release.cmd 2026.11.12-rc.1
```

工具会依次做：

1. 构建 WebUI 前端：`pnpm --dir web install --frozen-lockfile`、`pnpm --dir web test`、`pnpm --dir web build`，产物在 `internal/webui/dist/`，随后经 `go:embed` 进程序。找不到 pnpm 时报错停下；明确不要前端时加 `-web=false`（发出的程序打开 WebUI 只有占位页）。
2. `go build ./...`、`go vet ./...`、`go test ./...`，任何一步失败就停下，不会产出半成品。（`-check=false` 可跳过，只在你已经单独验证过时用。）
3. 交叉编译八个目标，`CGO_ENABLED=0`、`-trimpath`、`-ldflags "-s -w -X main.version=<版本号>"`。Termux 目标用 `GOOS=android`，不能拿 `linux/arm64` 的产物代替（原因见下方「Termux 必须单独编译」）。
4. 每个目标打一个包：Windows 用 `.zip`，其余用 `.tar.gz`；包里是顶层目录 `<包名>/`，装着可执行文件、`README.md` 和 `LICENSE`。
5. 写 `SHA256SUMS.txt` 和 `RELEASE.md`。

产物在仓库根的 `release/<版本号>/`，已进 `.gitignore`，不随仓库提交。

## 目标平台

| 平台 | 文件 |
| --- | --- |
| Windows x64 | `sprout_<版本>_windows_amd64.zip` |
| Windows ARM64 | `sprout_<版本>_windows_arm64.zip` |
| Linux x64 | `sprout_<版本>_linux_amd64.tar.gz` |
| Linux ARM64 | `sprout_<版本>_linux_arm64.tar.gz` |
| Android Termux（ARM64） | `sprout_<版本>_termux_arm64.tar.gz` |
| Linux ARMv7 | `sprout_<版本>_linux_armv7.tar.gz` |
| macOS Intel | `sprout_<版本>_darwin_amd64.tar.gz` |
| macOS Apple 芯片 | `sprout_<版本>_darwin_arm64.tar.gz` |

- **在 target 列表里增删平台**：改 `tools/release/main.go` 的 `targets()`；发布说明里的下载表由它生成，不会出现「写了但没打这个包」。

### Termux 必须单独编译

Termux 包必须是 `GOOS=android GOARCH=arm64`，**不能**用 `GOOS=linux` 的 arm64 产物代替。曾经这样发过一版，在真机上启动即崩：

```text
SIGSYS: bad system call
PC=0x23690 m=0 sigcode=1
syscall.Syscall6(0x1b7, ...)   ← 0x1b7 = 439 = faccessat2
internal/syscall/unix.Eaccess
os/exec.findExecutable
github.com/atotto/clipboard.init.0
```

Android 的 seccomp 策略禁止 `faccessat2` 系统调用。Go 的 `syscall.Faccessat` 在 `flags != 0` 时会**先试** `faccessat2`，期望拿到 `ENOSYS` 再回退；但被 seccomp 拦下时进程直接收到 `SIGSYS`，没有回退的机会。Go 源码里的处理是「`runtime.GOOS != "android"` 才尝试」，所以 android 版 runtime 根本不会发这个调用，`internal/syscall/unix.Eaccess` 也直接返回 `ENOSYS` 让调用方按权限位判断。

这个崩溃发生在任何 `exec.LookPath` 上，`atotto/clipboard` 的 `init` 只是最早的调用者——换掉这个库只会把崩溃推迟。`CGO_ENABLED=0` 下 android 目标产物是不依赖 bionic 的静态 ELF，Termux 里可以直接跑。`tools/release` 里有测试钉住这条约束（`TestTermuxTargetUsesAndroidGOOS`）。

## 发布说明

正文来自 `docs/releases/<版本号>.md`，这个文件随仓库提交。`RELEASE.md` = 它 + 自动生成的下载表（附一行校验和与 Termux 的说明）。

写法参照 fzf、uv、opencode 这类项目的 Release：

- 按「新增 / 改进 / 修复」分组，每条一句话说清用户能感知到的变化，必要时带一个命令或配置示例。没有内容的分组就不写。
- 不写开场白、不写版本回顾、不写实现细节（内部包名、事件名、测试情况）。这些在提交记录和 `docs/` 里。
- 只在用户会踩坑时写「注意」：升级要做什么、行为上的限制。不要把 `TODOS.md` 里的未验证清单搬过来。
- 安装、校验、源码构建、许可证在 README 里，发布页不重复。

本地打包时，文件不存在则工具会生成一份草稿再继续跑完，所以不会卡住；但草稿里的「待补充」必须补齐再发。看控制台有没有这行提示：

```text
提示: 发布说明还不存在，已生成草稿 docs/releases/2026.11.12.md，请补充后重新运行
```

改完重新跑一遍即可，压缩包内容不变（除时间戳），所以重复执行是安全的。

## 发布前检查

- [ ] `docs/releases/<版本号>.md` 已补全：没有「待补充」，会让用户踩坑的限制写进「注意」。
- [ ] 发布前试运行候选包：`sprout --version` 显示正确版本，TUI 能起、能对话。
- [ ] 确认压缩包里只有可执行文件、`README.md` 和 `LICENSE`，没有数据目录或凭证。
- [ ] 标签推送后确认 Release 工作流成功，发布页包含八个平台包和 `SHA256SUMS.txt`。

## 已知不足

- **macOS 包未签名、未公证**。用户首次运行需要右键 →「打开」，或执行 `xattr -d com.apple.quarantine sprout`。要彻底解决需要 Apple 开发者账号。
- **`sprout update` 依赖发布附件齐全**。它读 GitHub Releases 的最新发布（tag 与 `sprout --version` 同一串，可带 `v`），有新版本时下载本平台压缩包和 `SHA256SUMS.txt`，校验、解压、用 `--version` 试运行后替换当前程序（`--check` 只报告）。所以：tag 与产物文件名必须和 `tools/release` 生成的一致，否则本地版本永远对不上；`SHA256SUMS.txt` 必须一起上传，缺了它自动更新会直接拒绝；压缩包顶层目录里的程序名必须是 `sprout` / `sprout.exe`。
- **跨平台运行验证有限**：工作流只试运行 Linux x64 发布包，其余目标的交叉编译通过不等于已在真机验证。
