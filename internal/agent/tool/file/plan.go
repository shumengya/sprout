package file

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/shumengya/sprout/internal/agent/tool"
)

// 计划模式沿用 read 的开关和文件读取行为，不通过 shell 列目录或搜索代码。
type planRead struct{ *Read }

func NewPlanRead(dir string) tool.Tool { return planRead{NewRead(dir)} }

func (planRead) Description() string {
	return "只读调研。path 是文件时按行读取，是目录时列出直接子项（当前目录用 .）。提供 query 时在文件或目录树内按字面搜索文本，返回路径和行号。"
}

func (planRead) Parameters() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{
		"path":{"type":"string"},"query":{"type":"string","description":"可选，区分大小写的字面文本"},
		"offset":{"type":"integer","minimum":1},"limit":{"type":"integer","minimum":1}},"required":["path"]}`)
}

func (r planRead) Run(ctx context.Context, raw json.RawMessage) (tool.Result, error) {
	var a struct {
		readArgs
		Query string `json:"query"`
	}
	if err := json.Unmarshal(raw, &a); err != nil {
		return tool.Result{}, err
	}
	root, err := resolve(r.dir, a.Path)
	if err != nil {
		return tool.Result{}, err
	}
	info, err := os.Stat(root)
	if err != nil {
		return tool.Result{}, err
	}
	if a.Query == "" && !info.IsDir() {
		return r.Read.Run(ctx, raw)
	}
	var out strings.Builder
	result := tool.Result{Command: "read " + root}
	if a.Query != "" {
		result.Command += " · 搜索 " + a.Query
	}
	limit := a.Limit
	if limit <= 0 {
		limit = 200
	}
	n := 0
	add := func(line string) error {
		n++
		if n < a.Offset {
			return nil
		}
		if limit == 0 || out.Len()+len(line)+1 > maxReadOutput {
			result.Truncated = true
			fmt.Fprintf(&out, "结果已截断，可用 offset=%d 继续。", n)
			return fs.SkipAll
		}
		limit--
		out.WriteString(line + "\n")
		return nil
	}
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			return err
		}
		if a.Query == "" {
			if path == root {
				return nil
			}
			if d.IsDir() {
				if err := add("[目录] " + d.Name()); err != nil {
					return err
				}
				return fs.SkipDir
			}
			return add(d.Name())
		}
		if d.IsDir() {
			if path != root && (d.Name() == ".git" || d.Name() == "node_modules") {
				return fs.SkipDir
			}
			return nil
		}
		info, err := d.Info()
		if err != nil || !info.Mode().IsRegular() || info.Size() > MaxReadBytes {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil || isBinary(data) || !utf8.Valid(data) {
			return nil
		}
		lineNo := 0
		for line := range strings.SplitSeq(string(data), "\n") {
			lineNo++
			if strings.Contains(line, a.Query) {
				if len(line) > 1024 {
					line = strings.ToValidUTF8(line[:1024], "") + "…"
				}
				if err := add(fmt.Sprintf("%s:%d: %s", path, lineNo, line)); err != nil {
					return err
				}
			}
		}
		return nil
	})
	result.Stdout = out.String()
	return result, err
}
