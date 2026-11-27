package shell

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// capBuffer 收集进程输出，总量有上限：保留开头 headMax 字节和最近 tailMax 字节，
// 中间丢弃并记数。这样 `yes` 这类无限输出的命令也不会撑爆内存。
//
// savePath 非空时，第一次要丢弃内容的那一刻把已收到的全部写进这个文件，之后的输出也一路追加，
// 模型看到的截断标记里写着它的路径，需要时用 read / grep 查看。没超限就不建文件。
type capBuffer struct {
	headMax, tailMax int
	head, tail       []byte
	dropped          int

	savePath string
	file     *os.File
	saved    int  // 已写进文件的字节数
	capped   bool // 文件写到 maxSaved 后不再写
	saveErr  bool // 建文件或写入失败过：不再尝试，标记里也不提文件
}

// maxSaved 是保存完整输出的文件上限。`yes` 跑满超时能写出几个 GB，超过的部分不再写。
const maxSaved = 64 << 20

func newCapBuffer(limit int, savePath string) *capBuffer {
	head := limit / 2
	return &capBuffer{headMax: head, tailMax: limit - head, savePath: savePath}
}

// Write 总是返回 len(p), nil：输出过多不应让子进程因为写管道失败而提前退出。
func (b *capBuffer) Write(p []byte) (int, error) {
	n := len(p)
	switch {
	case b.file != nil:
		b.save(p)
	case b.savePath != "" && !b.saveErr && len(b.head)+len(b.tail)+len(p) > b.headMax+b.tailMax:
		// 还没丢过东西，head + tail 就是到目前为止的全部输出。
		if b.openSave() {
			b.save(b.head)
			b.save(b.tail)
			b.save(p)
		}
	}
	if room := b.headMax - len(b.head); room > 0 {
		take := min(room, len(p))
		b.head = append(b.head, p[:take]...)
		p = p[take:]
	}
	if len(p) == 0 {
		return n, nil
	}
	b.tail = append(b.tail, p...)
	if over := len(b.tail) - b.tailMax; over > 0 {
		b.dropped += over
		// 拷贝到新切片头部，避免底层数组随写入无限增长。
		b.tail = append(b.tail[:0], b.tail[over:]...)
	}
	return n, nil
}

// Truncated 报告是否丢弃过内容。
func (b *capBuffer) Truncated() bool { return b.dropped > 0 }

// openSave 建保存文件，失败时记下、以后不再尝试。
func (b *capBuffer) openSave() bool {
	err := os.MkdirAll(filepath.Dir(b.savePath), 0o755)
	if err == nil {
		b.file, err = os.OpenFile(b.savePath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	}
	if err != nil {
		b.saveErr = true
		return false
	}
	return true
}

func (b *capBuffer) save(p []byte) {
	if b.capped || b.saveErr {
		return
	}
	if room := maxSaved - b.saved; len(p) > room {
		p, b.capped = p[:room], true
	}
	if _, err := b.file.Write(p); err != nil {
		b.saveErr = true
		return
	}
	b.saved += len(p)
}

// close 关掉保存文件。写入失败过的文件内容不完整，删掉，免得模型去读一份残缺的输出。
func (b *capBuffer) close() {
	if b.file == nil {
		return
	}
	b.file.Close()
	if b.saveErr {
		os.Remove(b.savePath)
	}
	b.file = nil
}

// String 返回收集到的文本；发生过丢弃时在头尾之间插入截断标记，保存了完整输出时标记里写上文件路径。
// 要在 close 之后调用。
func (b *capBuffer) String() string {
	var s string
	if b.dropped == 0 {
		s = string(bytes.ToValidUTF8(append(append([]byte(nil), b.head...), b.tail...), []byte("�")))
	} else {
		head := trimIncompleteTail(b.head)
		tail := trimIncompleteHead(b.tail)
		where := ""
		switch {
		case b.saveErr || b.saved == 0:
		case b.capped:
			where = fmt.Sprintf("，前 %dMB 已保存到 %s", maxSaved>>20, b.savePath)
		default:
			where = "，完整输出已保存到 " + b.savePath
		}
		s = fmt.Sprintf("%s\n…[中间已截断 %d 字节%s]…\n%s", head, b.dropped, where, tail)
	}
	return normalizeNewlines(s)
}

// trimIncompleteTail 去掉末尾被切断的多字节字符。
func trimIncompleteTail(p []byte) []byte {
	for i := 0; i < utf8.UTFMax && i < len(p); i++ {
		idx := len(p) - 1 - i
		if utf8.RuneStart(p[idx]) {
			if !utf8.FullRune(p[idx:]) {
				return p[:idx]
			}
			break
		}
	}
	return p
}

// trimIncompleteHead 去掉开头被切断的多字节字符残片（孤立的续字节）。
func trimIncompleteHead(p []byte) []byte {
	for len(p) > 0 && !utf8.RuneStart(p[0]) {
		p = p[1:]
	}
	return p
}

func normalizeNewlines(s string) string {
	return strings.ReplaceAll(s, "\r\n", "\n")
}
