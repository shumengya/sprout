package main

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/shumengya/sprout/internal/agent"
	"github.com/shumengya/sprout/internal/agent/config"
	"github.com/shumengya/sprout/internal/agent/tool/file"
	"github.com/shumengya/sprout/internal/rpc"
)

// 编辑器读取磁盘原文，不拿启动快照或截断后的预览作为可写原稿。
func (b *rpcBackend) InstructionFiles() []rpc.Instruction {
	a := b.a
	var files []rpc.Instruction
	for _, src := range instructionPaths(a.dataDir, a.cwd) {
		doc := rpc.Instruction{Scope: src.Scope, Path: src.Path}
		st, err := os.Lstat(src.Path)
		switch {
		case errors.Is(err, os.ErrNotExist):
			if src.Scope != "全局" && src.Path != config.AgentsPath(a.cwd) {
				continue
			}
		case err != nil:
			doc.ReadOnly = err.Error()
		case !st.Mode().IsRegular() && st.Mode()&os.ModeSymlink == 0:
			doc.ReadOnly = "不是普通文件"
		default:
			doc.Text, err = readInstruction(src.Path)
			switch {
			case err != nil:
				doc.ReadOnly = err.Error()
			case !st.Mode().IsRegular():
				doc.ReadOnly = "符号链接仅供查看"
			case st.Size() > maxInstructionBytes:
				doc.ReadOnly = "超过 32 KiB，仅显示开头，请用外部编辑器修改"
			case !utf8.ValidString(doc.Text):
				doc.ReadOnly = "不是 UTF-8 文本"
			}
		}
		files = append(files, doc)
	}
	return files
}

func (b *rpcBackend) SaveInstruction(path, before, text string) error {
	if len(text) > maxInstructionBytes {
		return fmt.Errorf("AGENTS.md 不能超过 32 KiB")
	}
	files := b.InstructionFiles()
	i := slices.IndexFunc(files, func(doc rpc.Instruction) bool { return doc.Path == path })
	if i < 0 {
		return fmt.Errorf("不属于当前工作区的 AGENTS.md")
	}
	if files[i].ReadOnly != "" {
		return errors.New(files[i].ReadOnly)
	}
	if files[i].Text != before {
		return fmt.Errorf("文件已变化，请保留草稿并刷新后重新编辑")
	}
	files[i].Text = text
	var docs []agent.Instruction
	for _, doc := range files {
		if strings.TrimSpace(doc.Text) != "" {
			docs = append(docs, agent.Instruction{Scope: doc.Scope, Path: doc.Path, Text: doc.Text})
		}
	}
	// 先渲染，写盘成功后才切换运行时；不重建会话、工具或后台任务。
	a := b.a
	var system string
	if a.ag != nil {
		_, _, rendered, err := a.systemParts(a.sel, a.reg, a.env, docs)
		if err != nil {
			return err
		}
		system = rendered
	}
	if before != text {
		mode := os.FileMode(0600)
		if st, err := os.Lstat(path); err == nil {
			mode = st.Mode().Perm()
		}
		if err := file.WriteAtomic(path, text, mode); err != nil {
			return err
		}
	}
	a.instr = docs
	if a.ag != nil {
		a.ag.SetSystemPrompt(system)
	}
	return nil
}
