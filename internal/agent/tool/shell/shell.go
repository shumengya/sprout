// Package shell 是 bash / powershell 两个工具共用的进程执行器：
// 超时、输出上限、进程树终止、退出码提取都在这里，工具子包只负责组装命令行。
package shell

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/shumengya/sprout/internal/agent/platform"
)

const (
	DefaultTimeout = 120 * time.Second
	MaxTimeout     = 600 * time.Second
	// MaxOutput 是 stdout 与 stderr 合计保留的字节上限（50KB）。
	MaxOutput = 50 * 1024
	// 进程被杀后等待输出管道关闭的最长时间；孙进程继承了管道时 Wait 否则会一直卡住。
	waitDelay = 2 * time.Second
)

// Options 描述一次进程执行。
type Options struct {
	Path    string   // 可执行文件
	Args    []string // 不含 Path
	Dir     string   // 工作目录
	Timeout time.Duration
	// MaxOutput 为 0 时取 MaxOutput 常量。
	MaxOutput int
	// Stdin 非空时写给进程的标准输入；为空时子进程读到 EOF。
	Stdin string
	// Env 是追加在继承环境之后的 KEY=VALUE，同名时后面的生效。
	Env []string
	// SavePath 非空时，被截断的 stdout 完整写到 SavePath+".txt"、stderr 写到 SavePath+".stderr.txt"，
	// 截断标记里给出路径；没被截断的那一路不建文件。通常取自 tool.Call.SavePath。
	SavePath string
}

// Output 是进程执行的原始结果。
type Output struct {
	Stdout    string
	Stderr    string
	ExitCode  int
	Truncated bool
	TimedOut  bool
	Duration  time.Duration
}

// Hint 只对明确的错误特征给出建议，不能从复合命令的退出码判断哪一步失败。
func (o Output) Hint() string {
	if o.TimedOut {
		return "命令已被限时终止，先检查是否已有部分结果，缩小范围或拆分任务；不要直接重复有副作用的操作。"
	}
	if o.ExitCode <= 0 {
		return ""
	}
	s := strings.ToLower(o.Stderr)
	switch {
	case strings.Contains(s, "syntaxerror: unexpected character after line continuation character"):
		return "Python 可能收到了多余的转义符。用 uv run python -X utf8 -，把源码放进 stdin 参数，不要再拼进 -c。"
	case strings.Contains(s, "parsererror:"), strings.Contains(s, "parsererror,"):
		return "PowerShell 解析出错。检查引号、括号和变量后的冒号（${name}:），不要使用 Bash 的 <<EOF。"
	case strings.Contains(s, "syntax error near unexpected token"), strings.Contains(s, "unexpected eof while looking for matching"):
		return "检查脚本中的引号和括号是否配对。多行脚本可让解释器直接读取 stdin 参数。"
	case strings.Contains(s, ": command not found"), strings.Contains(s, "commandnotfoundexception"), strings.Contains(s, "is not recognized as a name of a cmdlet"):
		return "未找到命令，先用 command -v 或 Get-Command 核对程序名和 PATH。"
	case strings.Contains(s, "connection refused"), strings.Contains(s, "connection reset by"), strings.Contains(s, "connection timed out"), strings.Contains(s, "could not resolve host"):
		return "连接或地址解析失败，先核对目标地址和服务状态；断连不代表远端操作未执行。"
	}
	return ""
}

// Run 执行一次进程并等它结束。
//
//   - 非零退出码、超时：正常返回 Output，err 为 nil。
//   - ctx 被取消：返回已收集的部分 Output 和 ctx.Err()。
//   - 进程起不来：返回 error。
//
// 不接管 sprout 自己的 stdin：子进程只读到 Options.Stdin（默认为空，即 EOF），所以交互式命令会直接失败而不是挂住。
func Run(ctx context.Context, o Options) (Output, error) {
	timeout := o.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	limit := o.MaxOutput
	if limit <= 0 {
		limit = MaxOutput
	}

	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(runCtx, o.Path, o.Args...)
	cmd.Dir = o.Dir
	if o.Stdin != "" {
		cmd.Stdin = strings.NewReader(o.Stdin)
	}
	if len(o.Env) > 0 {
		cmd.Env = append(os.Environ(), o.Env...)
	}
	platform.ConfigureCmd(cmd)
	cmd.WaitDelay = waitDelay

	// stdout 占 80%，stderr 占 20%，合计不超过 limit。
	stderrLimit := limit / 5
	var outSave, errSave string
	if o.SavePath != "" {
		outSave, errSave = o.SavePath+".txt", o.SavePath+".stderr.txt"
	}
	stdout, stderr := newCapBuffer(limit-stderrLimit, outSave), newCapBuffer(stderrLimit, errSave)
	outF, errF := &ansiFilter{w: stdout}, &ansiFilter{w: stderr}
	cmd.Stdout, cmd.Stderr = outF, errF

	start := time.Now()
	err := cmd.Run()
	outF.flush()
	errF.flush()
	stdout.close()
	stderr.close()
	out := Output{
		Stdout:    stdout.String(),
		Stderr:    stderr.String(),
		Truncated: stdout.Truncated() || stderr.Truncated(),
		Duration:  time.Since(start),
	}

	switch {
	case err == nil:
		return out, nil
	case ctx.Err() != nil:
		out.ExitCode = -1
		return out, ctx.Err()
	case errors.Is(runCtx.Err(), context.DeadlineExceeded):
		out.ExitCode, out.TimedOut = -1, true
		return out, nil
	}

	var exitErr *exec.ExitError
	switch {
	case errors.As(err, &exitErr):
		out.ExitCode = exitErr.ExitCode()
		return out, nil
	case errors.Is(err, exec.ErrWaitDelay):
		// 进程本身正常退出，只是遗留的后台孙进程还握着输出管道；结果可用。
		return out, nil
	}
	return out, fmt.Errorf("无法启动 %s: %w", o.Path, err)
}
