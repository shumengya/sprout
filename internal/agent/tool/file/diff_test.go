package file

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// applyOps 按操作序列从 a 重建 b，并返回编辑次数。
func applyOps(t *testing.T, a, b []string, ops []byte) int {
	t.Helper()
	var out []string
	i, j, edits := 0, 0, 0
	for _, op := range ops {
		switch op {
		case '=':
			if a[i] != b[j] {
				t.Fatalf("'=' 两边不同：%q vs %q", a[i], b[j])
			}
			out = append(out, a[i])
			i, j = i+1, j+1
		case '-':
			i, edits = i+1, edits+1
		case '+':
			out = append(out, b[j])
			j, edits = j+1, edits+1
		}
	}
	if i != len(a) || strings.Join(out, "\n") != strings.Join(b, "\n") {
		t.Fatalf("重建失败：a=%q b=%q ops=%s", a, b, ops)
	}
	return edits
}

// lcs 用动态规划求最长公共子序列长度，作为最短编辑距离的对照。
func lcs(a, b []string) int {
	dp := make([][]int, len(a)+1)
	for i := range dp {
		dp[i] = make([]int, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				dp[i][j] = dp[i+1][j+1] + 1
			} else {
				dp[i][j] = max(dp[i+1][j], dp[i][j+1])
			}
		}
	}
	return dp[0][0]
}

// 随机比较：操作序列必须能从 a 重建出 b，且编辑次数是最少的。
func TestDiffOpsMinimal(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	gen := func() []string {
		s := make([]string, r.IntN(12))
		for i := range s {
			s[i] = string(rune('a' + r.IntN(4)))
		}
		return s
	}
	for n := 0; n < 2000; n++ {
		a, b := gen(), gen()
		edits := applyOps(t, a, b, diffOps(a, b))
		if want := len(a) + len(b) - 2*lcs(a, b); edits != want {
			t.Fatalf("a=%q b=%q：编辑 %d 次，最少应为 %d", a, b, edits, want)
		}
	}
}

// 编辑距离超过上限时退回整体替换，结果仍然正确。
func TestDiffOpsFallsBackOnHugeRewrite(t *testing.T) {
	a, b := make([]string, maxDiffEdits), make([]string, maxDiffEdits)
	for i := range a {
		a[i], b[i] = fmt.Sprint("old", i), fmt.Sprint("new", i)
	}
	applyOps(t, a, b, diffOps(a, b))
}

func TestFileChangeHunks(t *testing.T) {
	var before []string
	for i := 1; i <= 20; i++ {
		before = append(before, fmt.Sprint("line", i))
	}
	after := append([]string(nil), before...)
	after[4] = "changed5"                                                      // 第 5 行
	after = append(after[:15], append([]string{"inserted"}, after[15:]...)...) // 第 15 行之后插入一行

	c := fileChange("/x/a.txt", strings.Join(before, "\n")+"\n", strings.Join(after, "\n")+"\n", false)
	if c.Added != 2 || c.Removed != 1 || c.Created || c.Truncated || len(c.Hunks) != 2 {
		t.Fatalf("change = %+v", c)
	}
	h := c.Hunks[0]
	want := []string{" line3", " line4", "-line5", "+changed5", " line6", " line7"}
	if h.OldStart != 3 || h.NewStart != 3 || strings.Join(h.Lines, "|") != strings.Join(want, "|") {
		t.Errorf("第一段 = %+v", h)
	}
	h = c.Hunks[1]
	want = []string{" line14", " line15", "+inserted", " line16", " line17"}
	if h.OldStart != 14 || h.NewStart != 14 || strings.Join(h.Lines, "|") != strings.Join(want, "|") {
		t.Errorf("第二段 = %+v", h)
	}

	// 相隔不远的两处改动合成一段，上下文不重复。
	after = append([]string(nil), before...)
	after[4], after[8] = "x5", "x9"
	c = fileChange("/x/a.txt", strings.Join(before, "\n"), strings.Join(after, "\n"), false)
	if len(c.Hunks) != 1 || len(c.Hunks[0].Lines) != 2+2+3+2+2 {
		t.Errorf("相近的改动应合成一段：%+v", c.Hunks)
	}
}

// 新建大文件：行数照实统计，diff 只留前 maxDiffLines 行，单行过长时截断。
func TestFileChangeTruncates(t *testing.T) {
	content := strings.Repeat("x\n", maxDiffLines+50) + strings.Repeat("长", maxDiffLine) + "\n"
	c := fileChange("/x/big.txt", "", content, true)
	if !c.Created || c.Added != maxDiffLines+51 || c.Removed != 0 || !c.Truncated {
		t.Fatalf("change = %+v", c)
	}
	if n := len(c.Hunks[0].Lines); n != maxDiffLines {
		t.Errorf("保留了 %d 行", n)
	}
	if got := clipLine(strings.Repeat("长", maxDiffLine)); len(got) > maxDiffLine+len("…") || !strings.HasSuffix(got, "…") {
		t.Errorf("clipLine = %d 字节", len(got))
	}
}

// edit 与 write 成功后带上改动，工具结果里也写明增删行数。
func TestEditAndWriteReportChange(t *testing.T) {
	p := writeTemp(t, "a.go", "package a\r\n\r\nfunc Foo() {}\r\n")
	dir := filepath.Dir(p)
	res, err := NewEdit(dir).Run(context.Background(), json.RawMessage(`{"path":"a.go","old_string":"func Foo() {}","new_string":"func Foo() int {\n\treturn 1\n}"}`))
	if err != nil {
		t.Fatal(err)
	}
	c := res.Change
	if c == nil || c.Path != p || c.Added != 3 || c.Removed != 1 || !strings.Contains(res.Stdout, "新增 3 行、删除 1 行") {
		t.Fatalf("edit change = %+v stdout=%q", c, res.Stdout)
	}
	if strings.Contains(strings.Join(c.Hunks[0].Lines, ""), "\r") {
		t.Error("diff 里不应带 \\r")
	}

	res, err = NewWrite(dir).Run(context.Background(), json.RawMessage(`{"path":"a.go","content":"package a\n"}`))
	if err != nil {
		t.Fatal(err)
	}
	if c := res.Change; c == nil || c.Created || c.Added != 0 || c.Removed != 4 || !strings.Contains(res.Stdout, "已覆盖") {
		t.Fatalf("write 覆盖 change = %+v stdout=%q", c, res.Stdout)
	}

	res, err = NewWrite(dir).Run(context.Background(), json.RawMessage(`{"path":"new/b.txt","content":"1\n2\n"}`))
	if err != nil {
		t.Fatal(err)
	}
	if c := res.Change; c == nil || !c.Created || c.Added != 2 || strings.Join(c.Hunks[0].Lines, "|") != "+1|+2" {
		t.Fatalf("write 新建 change = %+v", c)
	}

	// 原文是二进制时照常写入，只是没有 diff。
	bin := filepath.Join(dir, "bin.dat")
	if err := os.WriteFile(bin, []byte{0, 1, 2}, 0o644); err != nil {
		t.Fatal(err)
	}
	res, err = NewWrite(dir).Run(context.Background(), json.RawMessage(`{"path":"bin.dat","content":"text\n"}`))
	if err != nil || res.Change != nil {
		t.Fatalf("二进制原文：change=%+v err=%v", res.Change, err)
	}
}
