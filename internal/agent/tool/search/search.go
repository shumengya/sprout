// Package search 通过 ripgrep 查找文件和文本，不经过 shell 解析模型参数。
package search

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/shumengya/sprout/internal/agent/tool"
	"github.com/shumengya/sprout/internal/agent/tool/shell"
)

type Tool struct{ name, rg, dir string }

func New(name, rg, dir string) *Tool { return &Tool{name, rg, dir} }
func (t *Tool) Name() string         { return t.name }

func (t *Tool) Description() string {
	if t.name == "glob" {
		return "按 glob 通配符递归查找文件，返回路径。例如 **/*_test.go。用 / 分隔模式中的目录，不要传 shell 命令。默认遵循 ripgrep 忽略规则。"
	}
	return "用 ripgrep 搜索文件内容，返回路径、行号和匹配行。默认正则，原样查找用 literal=true；可用 glob 限定文件。不要加 shell 引号。默认遵循 ripgrep 忽略规则。"
}

func (t *Tool) Parameters() json.RawMessage {
	if t.name == "glob" {
		return json.RawMessage(`{"type":"object","properties":{
            "pattern":{"type":"string","description":"文件通配符，如 *.go 或 src/**/*.ts"},
            "path":{"type":"string","description":"起始目录，默认当前工作目录"}
        },"required":["pattern"]}`)
	}
	return json.RawMessage(`{"type":"object","properties":{
        "pattern":{"type":"string","description":"要搜索的正则或字面文本"},
        "path":{"type":"string","description":"文件或起始目录，默认当前工作目录"},
        "glob":{"type":"string","description":"文件通配符，如 *.go"},
        "literal":{"type":"boolean","description":"按字面文本搜索"},
        "ignore_case":{"type":"boolean","description":"忽略大小写"}
    },"required":["pattern"]}`)
}

func (t *Tool) Run(ctx context.Context, raw json.RawMessage) (tool.Result, error) {
	var a struct {
		Pattern, Path, Glob string
		Literal             bool
		IgnoreCase          bool `json:"ignore_case"`
	}
	if err := json.Unmarshal(raw, &a); err != nil {
		return tool.Result{}, fmt.Errorf("搜索参数无效: %w", err)
	}
	if a.Pattern == "" {
		return tool.Result{}, fmt.Errorf("参数 pattern 不能为空")
	}
	if a.Path == "" {
		a.Path = "."
	}
	args := []string{"--no-config", "--color=never"}
	if t.name == "glob" {
		args = append(args, "--files", "--glob="+a.Pattern)
	} else {
		args = append(args, "--line-number", "--with-filename", "--no-heading")
		if a.Literal {
			args = append(args, "--fixed-strings")
		}
		if a.IgnoreCase {
			args = append(args, "--ignore-case")
		}
		if a.Glob != "" {
			args = append(args, "--glob="+a.Glob)
		}
		args = append(args, "--regexp="+a.Pattern)
	}
	args = append(args, "--", a.Path)
	out, err := shell.Run(ctx, shell.Options{Path: t.rg, Args: args, Dir: t.dir, SavePath: tool.SavePathFrom(ctx)})
	// 只有 rg 自己约定的无匹配才算成功，不推断任意 shell 命令的退出语义。
	if err == nil && out.ExitCode == 1 && out.Stderr == "" && out.Stdout == "" {
		out.ExitCode, out.Stdout = 0, "没有匹配结果。"
	}
	return tool.Result{Command: "rg " + strings.Join(args, " "), Stdout: out.Stdout, Stderr: out.Stderr,
		ExitCode: out.ExitCode, Duration: out.Duration, TimedOut: out.TimedOut, Truncated: out.Truncated}, err
}
