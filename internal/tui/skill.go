package tui

import (
	"encoding/json"
	"strings"
)

// skillFor 判断这次工具调用是不是在加载某个技能（读它的 SKILL.md），返回技能名（不是则返回空串）。
//
// 技能正文约定由模型用 read 工具按 location 读取，但模型也可能用 bash / powershell
// 的 cat、Get-Content 去读，所以不能只看工具名：参数里出现某个技能的 SKILL.md 就算命中。
// 与 codex 一致只认 SKILL.md：技能目录下的 scripts/、references/ 不算，否则用过一次技能后，
// 每条带着它脚本路径的普通命令都会挂上标签，看着像在反复触发技能。
func (m *Model) skillFor(args string) string {
	path := pathInArgs(args)
	if path == "" {
		return ""
	}
	got := normalizePath(path)
	if got == "" {
		return ""
	}
	for _, sk := range m.opts.Info.Skills {
		if sk.Path == "" {
			continue
		}
		if sameFile(got, normalizePath(sk.Path)) {
			return sk.Name
		}
	}
	return ""
}

// pathInArgs 取出工具参数里可能与文件路径有关的字符串：read / write 的 path，
// shell 工具的 command。取不到就返回空串。
//
// 这里不解 JSON 之外的语法，也不追求精确：只用来做个提示标记，宁可漏判也不要错标。
func pathInArgs(args string) string {
	var a struct {
		Path    string `json:"path"`
		Command string `json:"command"`
	}
	if json.Unmarshal([]byte(args), &a) != nil {
		return ""
	}
	if strings.TrimSpace(a.Path) != "" {
		return a.Path
	}
	return a.Command
}

// sameFile 比较两个已归一化的路径是否同一个文件。命令里取出来的是整行命令，
// 所以不要求整串相等：包含即可。
func sameFile(got, want string) bool {
	if got == "" || want == "" {
		return false
	}
	return got == want || strings.Contains(got, want)
}

// normalizePath 统一成小写、正斜杠，并去掉首尾空白与包裹的引号。
// 反斜杠一律换成正斜杠（不用 filepath.ToSlash：它在非 Windows 上不动反斜杠），
// 再把连续的斜杠合并：bash 命令里的 Windows 路径常被写成 C:\\Users\\...。
func normalizePath(s string) string {
	s = strings.TrimSpace(s)
	s = strings.Trim(s, `"'`)
	s = strings.ReplaceAll(s, `\`, "/")
	for strings.Contains(s, "//") {
		s = strings.ReplaceAll(s, "//", "/")
	}
	return strings.ToLower(s)
}
