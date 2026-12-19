package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/shumengya/sprout/internal/agent"
	"github.com/shumengya/sprout/internal/agent/config"
)

// maxInstructionBytes 是单份 AGENTS.md 进入系统提示词的上限。说明文件每次请求都要发送，
// 过大的文件（误放的日志、生成的文档）会长期挤占上下文。
const maxInstructionBytes = 32 * 1024

// 读取失败只提示，不阻止启动；缺失或空白文件不注入提示词。
func loadInstructions(dataDir, cwd string) (docs []agent.Instruction, problems []string) {
	for _, doc := range instructionPaths(dataDir, cwd) {
		text, err := readInstruction(doc.Path)
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil:
			problems = append(problems, fmt.Sprintf("读取 %s 失败，已跳过：%v", doc.Path, err))
		case strings.TrimSpace(text) != "":
			doc.Text = text
			docs = append(docs, doc)
		}
	}
	return docs, problems
}

// 启动加载与设置页共用同一范围，不向父目录查找项目说明。
func instructionPaths(dataDir, cwd string) []agent.Instruction {
	global, project := config.AgentsPath(dataDir), config.AgentsPath(cwd)
	paths := []agent.Instruction{{Path: global, Scope: "全局"}}
	if filepath.IsAbs(cwd) && !strings.EqualFold(global, project) {
		paths = append(paths, agent.Instruction{Path: project, Scope: "项目"})
	}
	return paths
}

// readInstruction 读取一份说明文件，超过上限时按字符边界截断并注明。
func readInstruction(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if info.IsDir() {
		return "", fmt.Errorf("是目录")
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	b := make([]byte, maxInstructionBytes+1)
	n, err := f.Read(b)
	if err != nil && n == 0 && info.Size() > 0 {
		return "", err
	}
	b = b[:n]
	if len(b) <= maxInstructionBytes {
		return string(b), nil
	}
	b = b[:maxInstructionBytes]
	for len(b) > 0 && !utf8.Valid(b) {
		b = b[:len(b)-1]
	}
	return string(b) + fmt.Sprintf("\n\n[文件超过 %d KB，后面的内容已省略]", maxInstructionBytes/1024), nil
}
