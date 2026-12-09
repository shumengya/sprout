package file

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/shumengya/sprout/internal/agent/event"
)

// 改动展示用的行级 diff：edit、write 成功后算一份放进 Result.Change，只给界面看，不进模型的上下文。

const (
	diffContext = 2 // 每段改动前后带的上下文行数
	// maxDiffLines 是一次改动最多保留的 diff 行数（含上下文）。它会随工具结果写进会话文件，
	// 新建大文件时全文都是新增行，不设上限会把整份内容再存一遍。
	maxDiffLines = 200
	maxDiffLine  = 400 // 单行最多保留的字节数，压缩过的 JS 一行就能有几百 KB
	// maxDiffEdits 是 Myers 搜索的最大编辑距离。回溯要留每一步的状态，内存随它平方增长；
	// 超过时把去掉公共首尾后剩下的部分整体算作删掉再新增，行数会偏多，但只在大面积重写时发生。
	maxDiffEdits = 1000
)

// fileChange 比较改动前后的全文，生成给界面展示的 FileChange。created 表示文件原来不存在。
func fileChange(path, before, after string, created bool) *event.FileChange {
	a, b := splitLines(before), splitLines(after)
	ops := diffOps(a, b)
	c := &event.FileChange{Path: path, Created: created}

	// rows[i] 是第 i 个操作及它对应的原文、新文下标。
	type row struct {
		op     byte
		ai, bi int
	}
	rows := make([]row, len(ops))
	ai, bi := 0, 0
	for i, op := range ops {
		rows[i] = row{op, ai, bi}
		switch op {
		case '=':
			ai, bi = ai+1, bi+1
		case '-':
			ai++
			c.Removed++
		case '+':
			bi++
			c.Added++
		}
	}

	kept, prevEnd := 0, 0
	for i := 0; i < len(rows) && !c.Truncated; {
		if rows[i].op == '=' {
			i++
			continue
		}
		// 一段改动：往前带上下文（不和上一段重叠），往后一直延伸，直到两处改动之间隔得比两份上下文还远。
		start, end := max(i-diffContext, prevEnd), i
		for end < len(rows) {
			if rows[end].op != '=' {
				end++
				continue
			}
			j := end
			for j < len(rows) && rows[j].op == '=' {
				j++
			}
			if j == len(rows) || j-end > 2*diffContext {
				end = min(end+diffContext, len(rows))
				break
			}
			end = j
		}
		h := event.DiffHunk{OldStart: rows[start].ai + 1, NewStart: rows[start].bi + 1}
		for _, r := range rows[start:end] {
			if kept == maxDiffLines {
				c.Truncated = true
				break
			}
			var text string
			switch r.op {
			case '+':
				text = "+" + clipLine(b[r.bi])
			case '-':
				text = "-" + clipLine(a[r.ai])
			default:
				text = " " + clipLine(a[r.ai])
			}
			h.Lines = append(h.Lines, text)
			kept++
		}
		if len(h.Lines) > 0 {
			c.Hunks = append(c.Hunks, h)
		}
		prevEnd, i = end, end
	}
	return c
}

// changeSummary 是写进工具结果的一句增删统计，模型据此也能核对改动规模。
func changeSummary(c *event.FileChange) string {
	return fmt.Sprintf("新增 %d 行、删除 %d 行", c.Added, c.Removed)
}

// clipLine 截断过长的一行，不切开多字节字符。
func clipLine(s string) string {
	if len(s) <= maxDiffLine {
		return s
	}
	cut := maxDiffLine
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

// diffOps 返回把 a 变成 b 的逐行操作：'=' 两边相同，'-' 删掉 a 的一行，'+' 插入 b 的一行。
func diffOps(a, b []string) []byte {
	// 先去掉相同的首尾：多数改动只动中间几行，Myers 只需要在剩下的部分上跑。
	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}
	suf := 0
	for suf < len(a)-pre && suf < len(b)-pre && a[len(a)-1-suf] == b[len(b)-1-suf] {
		suf++
	}
	ops := make([]byte, 0, len(a)+len(b))
	ops = append(ops, strings.Repeat("=", pre)...)
	ops = append(ops, myers(a[pre:len(a)-suf], b[pre:len(b)-suf])...)
	return append(ops, strings.Repeat("=", suf)...)
}

// myers 是 Myers 的 O(ND) 差分算法：按编辑距离 d 逐层扩展，trace 记下每层开始前的状态供回溯。
func myers(a, b []string) []byte {
	n, m := len(a), len(b)
	if n == 0 || m == 0 {
		return []byte(strings.Repeat("-", n) + strings.Repeat("+", m))
	}
	limit := min(n+m, maxDiffEdits)
	off := limit + 1
	v := make([]int, 2*limit+3) // v[off+k] 是对角线 k 上走得最远的 x
	var trace [][]int           // trace[d] 是第 d 层开始前 v 在 [-d-1, d+1] 上的值
	for d := 0; d <= limit; d++ {
		trace = append(trace, append([]int(nil), v[off-d-1:off+d+2]...))
		for k := -d; k <= d; k += 2 {
			var x int
			if k == -d || (k != d && v[off+k-1] < v[off+k+1]) {
				x = v[off+k+1] // 从 k+1 往下走一步：插入 b 的一行
			} else {
				x = v[off+k-1] + 1 // 从 k-1 往右走一步：删掉 a 的一行
			}
			y := x - k
			for x < n && y < m && a[x] == b[y] {
				x, y = x+1, y+1
			}
			v[off+k] = x
			if x >= n && y >= m {
				return backtrack(trace, n, m)
			}
		}
	}
	return []byte(strings.Repeat("-", n) + strings.Repeat("+", m))
}

// backtrack 从终点沿 trace 倒推出操作序列。
func backtrack(trace [][]int, n, m int) []byte {
	var rev []byte
	x, y := n, m
	for d := len(trace) - 1; d > 0; d-- {
		snap := trace[d]
		at := func(k int) int { return snap[k+d+1] }
		k := x - y
		prevK := k - 1
		if k == -d || (k != d && at(k-1) < at(k+1)) {
			prevK = k + 1
		}
		prevX := at(prevK)
		prevY := prevX - prevK
		for x > prevX && y > prevY {
			rev = append(rev, '=')
			x, y = x-1, y-1
		}
		if x == prevX {
			rev = append(rev, '+')
			y--
		} else {
			rev = append(rev, '-')
			x--
		}
	}
	for ; x > 0 && y > 0; x, y = x-1, y-1 {
		rev = append(rev, '=')
	}
	for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
		rev[i], rev[j] = rev[j], rev[i]
	}
	return rev
}
