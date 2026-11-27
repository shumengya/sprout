package session

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// 归档区与会话目录结构相同（<根>/--<工作目录 slug>--/<文件>.jsonl），只是根目录不同：
// 归档的会话不出现在 /resume 的默认列表里，也不参与 latest、-c 与按天数自动清理，
// 文件原样保留，随时可以移回来。图片、子代理记录和截断前的完整工具输出（同名的 .images、.agents、.outputs）
// 跟着会话一起移动。图片和子代理记录的引用是相对会话文件的，移动后不用改写；历史里写的完整输出路径是绝对路径，
// 归档期间失效，移回原位后又能读到。

// Archive 把会话从 sessionsDir 移进 archiveDir，返回归档后的路径。active 是当前正在写的会话文件，
// 移走它会让之后的记录写进一个不在列表里的文件，所以拒绝。
func Archive(sessionsDir, archiveDir, path, active string) (string, error) {
	p, err := inSessions(sessionsDir, path)
	if err != nil {
		return "", err
	}
	if active != "" {
		if a, err := filepath.Abs(active); err == nil && a == p {
			return "", errors.New("这是当前正在使用的会话，不能归档；先 /new 开一个新会话")
		}
	}
	return move(sessionsDir, archiveDir, p)
}

// Unarchive 把归档区里的会话移回 sessionsDir，返回移回后的路径。
func Unarchive(archiveDir, sessionsDir, path string) (string, error) {
	p, err := inSessions(archiveDir, path)
	if err != nil {
		return "", err
	}
	return move(archiveDir, sessionsDir, p)
}

// move 把 src 根目录下的会话 p 连同附属目录移到 dst 根目录的同一相对位置。
// 先移附属目录、最后移会话文件，任何一步失败都把已经移过去的移回来，不留下拆散的会话。
func move(src, dst, p string) (string, error) {
	rel, err := filepath.Rel(src, p)
	if err != nil {
		return "", err
	}
	to := filepath.Join(dst, rel)
	if _, err := os.Stat(to); err == nil {
		return "", fmt.Errorf("目标位置已经有同名会话：%s", to)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return "", fmt.Errorf("创建目录失败: %w", err)
	}

	from := strings.TrimSuffix(p, ".jsonl")
	base := strings.TrimSuffix(to, ".jsonl")
	type pair struct{ from, to string }
	var moved []pair
	rollback := func() {
		for i := len(moved) - 1; i >= 0; i-- {
			_ = os.Rename(moved[i].to, moved[i].from)
		}
	}
	for _, ext := range []string{".images", ".agents", ".outputs", ".jsonl"} {
		if ext != ".jsonl" {
			if _, err := os.Stat(from + ext); errors.Is(err, fs.ErrNotExist) {
				continue
			}
		}
		if err := os.Rename(from+ext, base+ext); err != nil {
			rollback()
			return "", fmt.Errorf("移动 %s 失败（已撤回）: %w", filepath.Base(from+ext), err)
		}
		moved = append(moved, pair{from + ext, base + ext})
	}
	return to, nil
}
