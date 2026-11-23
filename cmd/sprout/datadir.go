package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/shumengya/sprout/internal/agent/config"
	"github.com/shumengya/sprout/internal/cli"
)

// runDataDir 实现 sprout datadir [home|install]：不带参数显示数据目录在哪、从哪来；
// 带参数改程序旁边记下的默认位置。只改位置不搬数据：旧目录里的配置、会话和令牌原样留着，
// 要不要复制由用户决定（令牌、会话多一份副本未必是用户想要的）。
func runDataDir(choice string, current func() (config.DataDirStatus, error), set func(string) (string, error), stdout, stderr io.Writer) int {
	st, err := current()
	if err != nil && choice == "" {
		fmt.Fprintln(stderr, "错误:", err)
		return cli.ExitError
	}
	if choice != "" {
		return switchDataDir(choice, st, err == nil, set, stdout, stderr)
	}
	home := st.Home
	if home == "" {
		home = "（找不到用户主目录）"
	}
	mark := func(c string) string {
		if c == st.Choice {
			return "*"
		}
		return " "
	}
	fmt.Fprintf(stdout, "数据目录: %s\n来源:     %s\n\n可选位置（sprout datadir <位置> 切换，* 为当前选择）:\n", st.Dir, st.Source)
	fmt.Fprintf(stdout, "%s install  %s\n%s home     %s\n", mark(config.ChoiceInstall), st.Install, mark(config.ChoiceHome), home)
	if overridden(st) {
		fmt.Fprintf(stdout, "\n现在由 %s 指定数据目录，这里的选择只在不指定时生效。\n", st.Source)
	}
	return 0
}

// switchDataDir 记下新选择。known 为 false 时（记下的选择写坏了，current 读不出来）照样写，
// 这正是改回来的办法，只是给不出搬数据的提示。
func switchDataDir(choice string, st config.DataDirStatus, known bool, set func(string) (string, error), stdout, stderr io.Writer) int {
	// 要在 set 之前看：set 会先创建目标目录。
	old := st.ChoiceDir(st.Choice)
	carry := known && old != st.ChoiceDir(choice) && !dirEmpty(old) && dirEmpty(st.ChoiceDir(choice))
	target, err := set(choice)
	if err != nil {
		fmt.Fprintln(stderr, "错误:", err)
		return cli.ExitError
	}
	fmt.Fprintf(stdout, "数据目录改为 %s，之后启动的 sprout 都用它；正在运行的不受影响。\n", target)
	if carry {
		fmt.Fprintf(stdout, "提示: 原来的 %s 里的配置、会话和令牌没有搬过来；需要的话先退出 sprout，再手动复制过去。\n", old)
	}
	if known && overridden(st) {
		fmt.Fprintf(stdout, "提示: 现在设置了 %s，它仍优先于这里的选择。\n", st.Source)
	}
	return 0
}

func overridden(st config.DataDirStatus) bool {
	return st.Source == config.SourceFlag || st.Source == config.SourceEnv
}

// dirEmpty 报告目录是否为空；不存在或读不了也算空。
func dirEmpty(dir string) bool {
	entries, err := os.ReadDir(dir)
	return err != nil || len(entries) == 0
}

// projectIsDataDir 报告工作目录的 .sprout 是不是数据目录本身：数据目录选了 ~/.sprout 又在主目录里启动时就是。
// 不区分大小写：Windows 路径本就如此，其他平台同名不同大小写的目录极少见（同 loadInstructions）。
func projectIsDataDir(cwd, dataDir string) bool {
	return strings.EqualFold(filepath.Clean(filepath.Join(cwd, ".sprout")), filepath.Clean(dataDir))
}

// scopeLabel 是面板里标在技能、MCP 服务端后面的范围：配置写在项目的 .sprout 里还是数据目录里。
func scopeLabel(project bool) string {
	if project {
		return "项目"
	}
	return "全局"
}

// projectDir 返回工作目录的项目级 .sprout 目录（技能、子代理、mcp.jsonc 的项目配置都在这里）。
// 没有项目级时返回空串：cwd 不是绝对路径（只在测试里出现），或 .sprout 就是数据目录，
// 那时里面的东西只按全局算一次，不然在面板里会被标成项目级、注册表也会写成两份。
func projectDir(dataDir, cwd string) string {
	if !filepath.IsAbs(cwd) || projectIsDataDir(cwd, dataDir) {
		return ""
	}
	return filepath.Join(cwd, ".sprout")
}
