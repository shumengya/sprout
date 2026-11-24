package agent

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
)

// 摘要每层末尾的文件清单：被压缩掉的那段对话读过、改过哪些文件。从工具调用参数直接取，不经过模型，
// 接手的助手据此知道该重新读哪些文件，而不是凭摘要里的印象。工具名是字面量（agent 包不能 import 文件工具）。
const (
	fileListNote    = "（被压缩的这段对话读过、改过的文件；需要内容时重新读取）"
	maxListedFiles  = 50 // 每类最多列出的文件数，超出时保留最近碰过的
	readFilesTag    = "read-files"
	changedFilesTag = "modified-files"
)

var reFileList = regexp.MustCompile(`(?s)<(` + readFilesTag + `|` + changedFilesTag + `)>\n(.*?)\n</`)

// fileActivity 返回 msgs 里 read 读过的文件和 write / edit / delete 改过的文件，按最后一次碰到的先后排列。
// 改过的文件不再出现在读过的清单里。delete 的 dry_run 没有改动文件，不算。
func fileActivity(msgs []Message) (read, changed []string) {
	for _, m := range msgs {
		for _, c := range m.ToolCalls {
			var args struct {
				Path   string `json:"path"`
				DryRun bool   `json:"dry_run"`
			}
			if json.Unmarshal([]byte(c.Arguments), &args) != nil || strings.TrimSpace(args.Path) == "" {
				continue
			}
			switch c.Name {
			case "read":
				read = touch(read, args.Path)
			case "write", "edit":
				changed = touch(changed, args.Path)
			case "delete":
				if !args.DryRun {
					changed = touch(changed, args.Path)
				}
			}
		}
	}
	return finishLists(read, changed)
}

// mergeFileLists 合并相邻两层的清单，较晚的一层排在后面（更近）。
func mergeFileLists(oldRead, oldChanged, newRead, newChanged []string) (read, changed []string) {
	for _, p := range slices.Concat(oldRead, newRead) {
		read = touch(read, p)
	}
	for _, p := range slices.Concat(oldChanged, newChanged) {
		changed = touch(changed, p)
	}
	return finishLists(read, changed)
}

// touch 把 p 移到 list 末尾（最近）。
func touch(list []string, p string) []string {
	return append(slices.DeleteFunc(list, func(s string) bool { return s == p }), p)
}

func finishLists(read, changed []string) ([]string, []string) {
	read = slices.DeleteFunc(read, func(p string) bool { return slices.Contains(changed, p) })
	return lastN(read, maxListedFiles), lastN(changed, maxListedFiles)
}

func lastN(list []string, n int) []string {
	if len(list) > n {
		return list[len(list)-n:]
	}
	return list
}

// formatFileLists 把清单写成追加在一层摘要末尾的文本；两类都为空时返回空串。
func formatFileLists(read, changed []string) string {
	if len(read) == 0 && len(changed) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n\n" + fileListNote)
	for _, l := range []struct {
		tag   string
		files []string
	}{{readFilesTag, read}, {changedFilesTag, changed}} {
		if len(l.files) > 0 {
			b.WriteString("\n<" + l.tag + ">\n" + strings.Join(l.files, "\n") + "\n</" + l.tag + ">")
		}
	}
	return b.String()
}

// splitFileLists 把一层摘要拆成正文和末尾的清单。没有清单（旧会话的摘要）时正文就是整层。
func splitFileLists(layer string) (text string, read, changed []string) {
	i := strings.LastIndex(layer, fileListNote)
	if i < 0 {
		return layer, nil, nil
	}
	for _, m := range reFileList.FindAllStringSubmatch(layer[i:], -1) {
		files := strings.Split(m[2], "\n")
		if m[1] == readFilesTag {
			read = files
		} else {
			changed = files
		}
	}
	return strings.TrimRight(layer[:i], "\n"), read, changed
}
