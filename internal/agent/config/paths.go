package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// DataDirEnv 是覆盖数据目录的环境变量。
const DataDirEnv = "SPROUT_DATA_DIR"

// sprout datadir 可选的两个默认位置。
const (
	ChoiceInstall = "install" // <程序目录>/data/.sprout，没选过时的默认
	ChoiceHome    = "home"    // ~/.sprout
)

// 数据目录的来源，sprout datadir 显示用。
const (
	SourceFlag   = "--data-dir"
	SourceEnv    = "环境变量 " + DataDirEnv
	SourceChoice = "sprout datadir"
	SourceUnset  = "默认"
)

// ResolveDataDir 解析并准备数据目录。优先级：flagValue > SPROUT_DATA_DIR > sprout datadir 的选择 > <exeDir>/data/.sprout。
//
// 目录不可写时报错并提示 --data-dir，不会静默回退到别处。
func ResolveDataDir(flagValue string) (string, error) {
	return newLocator(flagValue).resolve()
}

// DataDirStatus 是 sprout datadir 要显示的内容。
type DataDirStatus struct {
	Dir     string // 实际生效的数据目录
	Source  string // Dir 的来源，Source* 之一
	Choice  string // 程序旁边记下的选择；没选过时是 ChoiceInstall
	Install string // <程序目录>/data/.sprout
	Home    string // ~/.sprout；拿不到用户主目录时为空
}

// ChoiceDir 返回某个选择对应的目录；Home 为空时选 home 会得到空串。
func (s DataDirStatus) ChoiceDir(choice string) string {
	if choice == ChoiceHome {
		return s.Home
	}
	return s.Install
}

// CurrentDataDir 报告数据目录现在落在哪、从哪来，不创建任何目录。
func CurrentDataDir(flagValue string) (DataDirStatus, error) {
	return newLocator(flagValue).status()
}

// SetDataDirChoice 把默认位置记到程序旁边，返回该位置的目录。目标目录要先能创建、可写才记，
// 免得下次启动才报错。只改选择，不搬数据。
func SetDataDirChoice(choice string) (string, error) {
	return newLocator("").setChoice(choice)
}

// locator 收拢解析数据目录要用的外部输入，测试里替换。
type locator struct {
	flag, env  string
	executable func() (string, error)
	home       func() (string, error)
}

func newLocator(flagValue string) locator {
	return locator{flag: flagValue, env: os.Getenv(DataDirEnv), executable: os.Executable, home: os.UserHomeDir}
}

func (l locator) resolve() (string, error) {
	dir, _, err := l.locate()
	if err != nil {
		return "", err
	}
	if err := ensureWritableDir(dir); err != nil {
		return "", err
	}
	return dir, nil
}

// locate 按优先级找出数据目录（绝对路径）和来源，不碰文件系统里的数据目录本身。
func (l locator) locate() (dir, source string, err error) {
	switch {
	case l.flag != "":
		dir, source = l.flag, SourceFlag
	case l.env != "":
		dir, source = l.env, SourceEnv
	default:
		exeDir, err := l.exeDir()
		if err != nil {
			return "", "", err
		}
		choice, chosen, err := readChoice(exeDir)
		if err != nil {
			return "", "", err
		}
		if dir, err = l.choiceDir(choice, exeDir); err != nil {
			return "", "", err
		}
		source = SourceUnset
		if chosen {
			source = SourceChoice + " " + choice
		}
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", "", fmt.Errorf("数据目录路径无效 %q: %w", dir, err)
	}
	return abs, source, nil
}

func (l locator) status() (DataDirStatus, error) {
	exeDir, err := l.exeDir()
	if err != nil {
		return DataDirStatus{}, err
	}
	choice, _, err := readChoice(exeDir)
	if err != nil {
		return DataDirStatus{}, err
	}
	st := DataDirStatus{Choice: choice, Install: installDir(exeDir)}
	if h, err := l.home(); err == nil && h != "" {
		st.Home = filepath.Join(h, ".sprout")
	}
	if st.Dir, st.Source, err = l.locate(); err != nil {
		return DataDirStatus{}, err
	}
	return st, nil
}

func (l locator) setChoice(choice string) (string, error) {
	if choice != ChoiceInstall && choice != ChoiceHome {
		return "", fmt.Errorf("未知的位置 %q，可选 %s 或 %s", choice, ChoiceInstall, ChoiceHome)
	}
	exeDir, err := l.exeDir()
	if err != nil {
		return "", err
	}
	dir, err := l.choiceDir(choice, exeDir)
	if err != nil {
		return "", err
	}
	if err := ensureWritableDir(dir); err != nil {
		return "", err
	}
	path := choiceFile(exeDir)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", fmt.Errorf("无法创建 %s: %w", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(choice+"\n"), 0o644); err != nil {
		return "", fmt.Errorf("写入 %s 失败: %w", path, err)
	}
	return dir, nil
}

// exeDir 返回程序所在目录（解开符号链接）。go run 的二进制在临时目录，那里的默认位置和选择都没有意义。
func (l locator) exeDir() (string, error) {
	exe, err := l.executable()
	if err != nil {
		return "", fmt.Errorf("无法定位可执行文件，请用 --data-dir 或 %s 指定数据目录: %w", DataDirEnv, err)
	}
	if isGoBuildPath(exe) {
		return "", fmt.Errorf("检测到通过 go run 启动（二进制在临时目录 %s），默认数据目录会落在临时目录里；"+
			"请显式指定：--data-dir ./data/.sprout（或设置 %s）", filepath.Dir(exe), DataDirEnv)
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	return filepath.Dir(exe), nil
}

func (l locator) choiceDir(choice, exeDir string) (string, error) {
	if choice != ChoiceHome {
		return installDir(exeDir), nil
	}
	h, err := l.home()
	if err != nil || h == "" {
		return "", fmt.Errorf("找不到用户主目录，用不了 ~/.sprout（%s 里选的是 home）；"+
			"请用 sprout datadir install 改回程序目录，或用 --data-dir 指定", choiceFile(exeDir))
	}
	return filepath.Join(h, ".sprout"), nil
}

func installDir(exeDir string) string { return filepath.Join(exeDir, "data", ".sprout") }

// choiceFile 记录 sprout datadir 的选择。它放在程序旁边的 data/ 下而不是数据目录里：
// 选择要在找到数据目录之前读到；sprout update 只替换程序文件，不会动它。
func choiceFile(exeDir string) string { return filepath.Join(exeDir, "data", "datadir") }

// readChoice 读取记下的选择；文件不存在时是 install，chosen 为 false。
// 内容无效时报错而不是回退：静默换到另一个目录，用户会以为配置和会话丢了。
func readChoice(exeDir string) (choice string, chosen bool, err error) {
	path := choiceFile(exeDir)
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return ChoiceInstall, false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("读取 %s 失败: %w", path, err)
	}
	// 用户可能用记事本手改过，去掉 BOM。
	c := strings.TrimSpace(strings.TrimPrefix(string(b), "\ufeff"))
	if c != ChoiceInstall && c != ChoiceHome {
		return "", false, fmt.Errorf("%s 的内容 %q 无效，应为 %s 或 %s；可用 sprout datadir %s 重新选择",
			path, c, ChoiceInstall, ChoiceHome, ChoiceInstall)
	}
	return c, true, nil
}

// isGoBuildPath 判断路径是否位于 go run 生成的临时构建目录（go-build*）下。
// 两种分隔符都认：在 Unix 上调用时也可能拿到 Windows 风格的路径（跨平台测试、日志里的历史路径），
// filepath.ToSlash 只转当前平台的分隔符，反斜杠得自己先换掉。
func isGoBuildPath(p string) bool {
	for part := range strings.SplitSeq(strings.ReplaceAll(filepath.ToSlash(p), `\`, "/"), "/") {
		if strings.HasPrefix(part, "go-build") {
			return true
		}
	}
	return false
}

func ensureWritableDir(dir string) error {
	hint := "请用 --data-dir 或 " + DataDirEnv + " 指定一个可写的目录"
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("无法创建数据目录 %s: %w；%s", dir, err, hint)
	}
	f, err := os.CreateTemp(dir, ".write-test-*")
	if err != nil {
		return fmt.Errorf("数据目录 %s 不可写: %w；%s", dir, err, hint)
	}
	name := f.Name()
	f.Close()
	os.Remove(name)
	return nil
}

// ModelsPath 是 models.jsonc 的路径。
func ModelsPath(dataDir string) string { return filepath.Join(dataDir, "models.jsonc") }

// MCPVersionsPath 是 MCP 协商版本缓存的路径：记住每个服务端上次谈成的协议版本，
// 下次启动可以跳过 server/discover 的试探，少一次 HTTPS 往返。
func MCPVersionsPath(dataDir string) string { return joinDataDir(dataDir, "mcp-versions.json") }

// MCPToolsPath 是 MCP 工具列表缓存的路径：有效期内启动时直接用，省掉一次 tools/list。
func MCPToolsPath(dataDir string) string { return joinDataDir(dataDir, "mcp-tools.json") }

// MCPAuthPath 是 MCP OAuth 令牌的存储路径（权限 0600）。令牌只放这里，不进其他缓存。
func MCPAuthPath(dataDir string) string { return joinDataDir(dataDir, "mcp-auth.json") }

// joinDataDir 是数据目录下文件的统一拼接入口；单独抽出来方便测试替换，也避免各处手拼分隔符。
func joinDataDir(dataDir, name string) string { return filepath.Join(dataDir, name) }

// SessionsDir 是会话根目录。
func SessionsDir(dataDir string) string { return filepath.Join(dataDir, "sessions") }

// ArchiveDir 是会话归档区，结构与 SessionsDir 相同；自动清理不碰它。
func ArchiveDir(dataDir string) string { return filepath.Join(dataDir, "sessions-archive") }

// LogsDir 是日志目录。
func LogsDir(dataDir string) string { return filepath.Join(dataDir, "logs") }

// SystemPromptPath 是系统提示词模板 SYSTEMPROMPT.md 的路径。
func SystemPromptPath(dataDir string) string { return joinDataDir(dataDir, "SYSTEMPROMPT.md") }

// AgentsFileName 是用户写给 agent 的说明文件名：数据目录里的一份是全局说明，工作目录及其上级里的是项目说明。
const AgentsFileName = "AGENTS.md"

// AgentsPath 是数据目录里全局 AGENTS.md 的路径。
func AgentsPath(dataDir string) string { return joinDataDir(dataDir, AgentsFileName) }

// SubagentsDir 是数据目录里存放自定义子代理定义（*.md）的目录。
func SubagentsDir(dataDir string) string { return joinDataDir(dataDir, "agents") }

// ProjectSubagentsDir 是工作目录里存放项目级子代理定义的目录。
func ProjectSubagentsDir(cwd string) string { return filepath.Join(cwd, ".sprout", "agents") }
