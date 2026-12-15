package file

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unicode/utf8"
)

// writeTemp 在临时目录里造一个文件，内容原样写入。
func writeTemp(t *testing.T, name, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPlanRead(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"src", ".git", "node_modules"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name, "demo.go"), []byte("first\n搜索abc\n搜索def"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	r := NewPlanRead(dir)
	for args, want := range map[string]string{
		`{"path":"."}`:   "[目录] src",
		`{"path":"src"}`: "demo.go",
		`{"path":"src/demo.go","offset":2,"limit":1}`: "2\t搜索abc",
		`{"path":".","query":"搜索","offset":2}`:        "demo.go:3: 搜索def",
	} {
		res, err := r.Run(t.Context(), json.RawMessage(args))
		if err != nil || !strings.Contains(res.Stdout, want) || strings.Count(res.Stdout, "搜索") > 1 {
			t.Errorf("%s：%s %v", args, res.Stdout, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := r.Run(ctx, json.RawMessage(`{"path":".","query":"搜索"}`)); err != context.Canceled {
		t.Fatal(err)
	}
}

func TestReadReturnsNumberedLines(t *testing.T) {
	p := writeTemp(t, "a.txt", "第一行\nsecond\n第三行\n")
	r := NewRead(filepath.Dir(p))
	res, err := r.Run(context.Background(), json.RawMessage(`{"path":"a.txt"}`))
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 0 {
		t.Errorf("ExitCode = %d", res.ExitCode)
	}
	want := "1\t第一行\n2\tsecond\n3\t第三行\n"
	if !strings.HasSuffix(res.Stdout, want) {
		t.Errorf("Stdout = %q，应以 %q 结尾", res.Stdout, want)
	}
	if !strings.Contains(res.Stdout, "共 3 行") {
		t.Errorf("缺少行数摘要: %q", res.Stdout)
	}
}

func TestReadOffsetAndLimit(t *testing.T) {
	var b strings.Builder
	for i := 1; i <= 10; i++ {
		b.WriteString(strings.Repeat("x", i))
		b.WriteByte('\n')
	}
	p := writeTemp(t, "lines.txt", b.String())
	r := NewRead(filepath.Dir(p))

	res, err := r.Run(context.Background(), json.RawMessage(`{"path":"lines.txt","offset":3,"limit":2}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Stdout, "第 3–4 行") {
		t.Errorf("摘要不对: %q", res.Stdout)
	}
	body := res.Stdout[strings.Index(res.Stdout, "\n")+1:]
	if !strings.HasPrefix(body, " 3\txxx\n 4\txxxx\n") {
		t.Errorf("正文 = %q", body)
	}
	if strings.Contains(body, " 5\t") {
		t.Error("limit=2 不应返回第 5 行")
	}
}

func TestReadOffsetOutOfRange(t *testing.T) {
	p := writeTemp(t, "short.txt", "one\n")
	r := NewRead(filepath.Dir(p))
	if _, err := r.Run(context.Background(), json.RawMessage(`{"path":"short.txt","offset":5}`)); err == nil {
		t.Fatal("offset 超出应报错")
	}
}

func TestReadRejectsBinaryAndDirectories(t *testing.T) {
	dir := t.TempDir()
	binPath := filepath.Join(dir, "x.bin")
	if err := os.WriteFile(binPath, []byte{'a', 0, 'b'}, 0o644); err != nil {
		t.Fatal(err)
	}
	r := NewRead(dir)
	if _, err := r.Run(context.Background(), json.RawMessage(`{"path":"x.bin"}`)); err == nil || !strings.Contains(err.Error(), "二进制") {
		t.Errorf("二进制文件应被拒绝，得到 %v", err)
	}
	if _, err := r.Run(context.Background(), json.RawMessage(`{"path":"."}`)); err == nil || !strings.Contains(err.Error(), "目录") {
		t.Errorf("目录应被拒绝，得到 %v", err)
	}
}

func TestReadAbsolutePathAndHome(t *testing.T) {
	p := writeTemp(t, "abs.txt", "hello\n")
	r := NewRead(t.TempDir())
	raw, _ := json.Marshal(map[string]string{"path": p})
	if _, err := r.Run(context.Background(), raw); err != nil {
		t.Errorf("绝对路径应可读: %v", err)
	}
	if _, err := r.Run(context.Background(), json.RawMessage(`{"path":"~/x.txt"}`)); err == nil {
		t.Error("~ 开头应被拒绝并提示用 shell 工具")
	}
}

func TestReadTruncatesByBytes(t *testing.T) {
	line := strings.Repeat("y", 1000) + "\n"
	p := writeTemp(t, "big.txt", strings.Repeat(line, 100)) // 100KB
	r := NewRead(filepath.Dir(p))
	res, err := r.Run(context.Background(), json.RawMessage(`{"path":"big.txt"}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Stdout) > maxReadOutput+len(line)+200 {
		t.Errorf("输出 %d 字节，超过上限", len(res.Stdout))
	}
	if !strings.Contains(res.Stdout, "被截断") || !strings.Contains(res.Stdout, "offset=") {
		t.Errorf("应提示截断与续读方法: %q", res.Stdout[:120])
	}
	if !res.Truncated {
		t.Error("截断时 Truncated 应为 true，否则结果头部会写 truncated: false")
	}
}

func TestReadLongSingleLine(t *testing.T) {
	// 第 2 行是 80KB 的单行（压缩过的 JSON 之类），第 3 行正常。
	long := strings.Repeat("中", 80*1024/3)
	p := writeTemp(t, "min.json", "head\n"+long+"\ntail\n")
	r := NewRead(filepath.Dir(p))

	res, err := r.Run(context.Background(), json.RawMessage(`{"path":"min.json"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Stdout, "第 1–1 行") || !strings.Contains(res.Stdout, "offset=2") {
		t.Fatalf("长行之前的部分应正常返回，并提示从第 2 行续读: %q", res.Stdout[:200])
	}

	res, err = r.Run(context.Background(), json.RawMessage(`{"path":"min.json","offset":2}`))
	if err != nil {
		t.Fatal(err)
	}
	if !res.Truncated || !utf8.ValidString(res.Stdout) {
		t.Fatal("超长行应标记截断，且按字符边界截断")
	}
	if len(res.Stdout) > maxReadOutput+500 || !strings.Contains(res.Stdout, "中中中") {
		t.Fatalf("应返回长行的开头且不超过上限，实际 %d 字节", len(res.Stdout))
	}
	if !strings.Contains(res.Stdout, "第 2 行有") || !strings.Contains(res.Stdout, "offset=3") {
		t.Fatalf("应说明第 2 行只返回了开头，并提示从第 3 行续读: %q", res.Stdout[:300])
	}
}

func TestWriteCreatesFileAndParents(t *testing.T) {
	dir := t.TempDir()
	w := NewWrite(dir)
	res, err := w.Run(context.Background(), json.RawMessage(`{"path":"a/b/c.txt","content":"你好\nworld\n"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Stdout, "新建") {
		t.Errorf("Stdout = %q", res.Stdout)
	}
	got, err := os.ReadFile(filepath.Join(dir, "a", "b", "c.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "你好\nworld\n" {
		t.Errorf("内容 = %q", got)
	}
}

func TestWriteOverwritesAndKeepsMode(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "keep.txt")
	if err := os.WriteFile(p, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	w := NewWrite(dir)
	res, err := w.Run(context.Background(), json.RawMessage(`{"path":"keep.txt","content":"new"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Stdout, "覆盖") {
		t.Errorf("Stdout = %q", res.Stdout)
	}
	got, _ := os.ReadFile(p)
	if string(got) != "new" {
		t.Errorf("内容 = %q", got)
	}
	info, _ := os.Stat(p)
	// Windows 只有只读位，chmod 0600 会读回 0666；权限沿用的语义只在 Unix 上可验证。
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("权限应沿用 0600，实际 %o", info.Mode().Perm())
	}
}

func TestWriteRejectsDirectoryAndEmptyPath(t *testing.T) {
	dir := t.TempDir()
	w := NewWrite(dir)
	if _, err := w.Run(context.Background(), json.RawMessage(`{"path":".","content":"x"}`)); err == nil {
		t.Error("目标是目录应失败")
	}
	if _, err := w.Run(context.Background(), json.RawMessage(`{"path":"","content":"x"}`)); err == nil {
		t.Error("空路径应失败")
	}
}

func TestMissingContentDoesNotDeleteText(t *testing.T) {
	p := writeTemp(t, "keep.txt", "keep me")
	dir := filepath.Dir(p)
	for _, value := range []string{"", `,"content":null`} {
		_, err := NewWrite(dir).Run(context.Background(), json.RawMessage(`{"path":"keep.txt"`+value+`}`))
		if err == nil || !strings.Contains(err.Error(), "content") {
			t.Errorf("漏填 content 应拒绝写入，得到 %v", err)
		}
	}
	for _, value := range []string{"", `,"new_string":null`} {
		_, err := NewEdit(dir).Run(context.Background(), json.RawMessage(`{"path":"keep.txt","old_string":"keep"`+value+`}`))
		if err == nil || !strings.Contains(err.Error(), "new_string") {
			t.Errorf("漏填 new_string 应拒绝编辑，得到 %v", err)
		}
	}
	if got, err := os.ReadFile(p); err != nil || string(got) != "keep me" {
		t.Fatalf("漏填参数后原文改变: %q, %v", got, err)
	}
	_, err := NewEdit(dir).Run(context.Background(), json.RawMessage(`{"path":"keep.txt","old_string":" me","new_string":""}`))
	if got, readErr := os.ReadFile(p); err != nil || readErr != nil || string(got) != "keep" {
		t.Fatalf("显式空串应能删除片段: %q, %v, %v", got, err, readErr)
	}
	_, err = NewWrite(dir).Run(context.Background(), json.RawMessage(`{"path":"keep.txt","content":""}`))
	if got, readErr := os.ReadFile(p); err != nil || readErr != nil || len(got) != 0 {
		t.Fatalf("显式空串应能清空文件: %q, %v, %v", got, err, readErr)
	}
}

func TestWriteLeavesNoTempFileOnSuccess(t *testing.T) {
	dir := t.TempDir()
	w := NewWrite(dir)
	if _, err := w.Run(context.Background(), json.RawMessage(`{"path":"f.txt","content":"x"}`)); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".sprout-write-") {
			t.Errorf("遗留临时文件 %s", e.Name())
		}
	}
}

func TestToolsImplementToolContract(t *testing.T) {
	for _, tl := range []interface {
		Name() string
		Description() string
		Parameters() json.RawMessage
	}{NewRead("."), NewWrite("."), NewEdit(".")} {
		if tl.Name() == "" || tl.Description() == "" {
			t.Errorf("工具 %T 的描述不完整", tl)
		}
		var schema map[string]any
		if err := json.Unmarshal(tl.Parameters(), &schema); err != nil {
			t.Errorf("%s 的参数不是合法 JSON Schema: %v", tl.Name(), err)
		}
		if schema["type"] != "object" {
			t.Errorf("%s 的 schema type = %v", tl.Name(), schema["type"])
		}
	}
}

func TestEditReplacesSingleMatch(t *testing.T) {
	p := writeTemp(t, "a.go", "package a\n\nfunc Foo() {}\n")
	e := NewEdit(filepath.Dir(p))
	res, err := e.Run(context.Background(), json.RawMessage(`{"path":"a.go","old_string":"func Foo() {}","new_string":"func Foo() int { return 1 }"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Stdout, "替换 1 处") || !strings.Contains(res.Stdout, "第 3 行") {
		t.Errorf("Stdout = %q", res.Stdout)
	}
	got, _ := os.ReadFile(p)
	if string(got) != "package a\n\nfunc Foo() int { return 1 }\n" {
		t.Errorf("内容 = %q", got)
	}
}

func TestEditRejectsAmbiguousMatchUnlessReplaceAll(t *testing.T) {
	p := writeTemp(t, "dup.txt", "x = 1\ny = 2\nx = 1\n")
	e := NewEdit(filepath.Dir(p))
	raw := json.RawMessage(`{"path":"dup.txt","old_string":"x = 1","new_string":"x = 9"}`)
	_, err := e.Run(context.Background(), raw)
	if err == nil || !strings.Contains(err.Error(), "出现了 2 处") {
		t.Fatalf("重复匹配应报错并说明处数，得到 %v", err)
	}
	got, _ := os.ReadFile(p)
	if strings.Contains(string(got), "x = 9") {
		t.Error("报错时不应改动文件")
	}

	res, err := e.Run(context.Background(), json.RawMessage(`{"path":"dup.txt","old_string":"x = 1","new_string":"x = 9","replace_all":true}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Stdout, "替换 2 处") {
		t.Errorf("Stdout = %q", res.Stdout)
	}
	got, _ = os.ReadFile(p)
	if string(got) != "x = 9\ny = 2\nx = 9\n" {
		t.Errorf("内容 = %q", got)
	}
}

func TestEditReportsMissingMatch(t *testing.T) {
	p := writeTemp(t, "a.txt", "hello\n")
	e := NewEdit(filepath.Dir(p))
	_, err := e.Run(context.Background(), json.RawMessage(`{"path":"a.txt","old_string":"nope","new_string":"x"}`))
	if err == nil || !strings.Contains(err.Error(), "找不到 old_string") {
		t.Fatalf("应提示找不到原文，得到 %v", err)
	}
}

func TestEditRejectsBadArguments(t *testing.T) {
	p := writeTemp(t, "a.txt", "hello\n")
	e := NewEdit(filepath.Dir(p))
	cases := map[string]string{
		`{"path":"a.txt","old_string":"","new_string":"x"}`:          "不能为空",
		`{"path":"a.txt","old_string":"hello","new_string":"hello"}`: "没有要改的内容",
		`{"path":"missing.txt","old_string":"a","new_string":"b"}`:   "无法访问",
		`{"path":".","old_string":"a","new_string":"b"}`:             "目录",
	}
	for raw, want := range cases {
		if _, err := e.Run(context.Background(), json.RawMessage(raw)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s 应报错含 %q，得到 %v", raw, want, err)
		}
	}
}

func TestEditKeepsCRLF(t *testing.T) {
	p := writeTemp(t, "win.txt", "first\r\nsecond\r\n")
	e := NewEdit(filepath.Dir(p))
	// 模型从 read 的输出里抄片段时拿不到 \r，这里按 LF 提交也要能匹配上。
	_, err := e.Run(context.Background(), json.RawMessage(`{"path":"win.txt","old_string":"first\nsecond","new_string":"first\nchanged\nsecond"}`))
	if err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(p)
	if string(got) != "first\r\nchanged\r\nsecond\r\n" {
		t.Errorf("内容 = %q，换行风格应保持 CRLF", got)
	}
}

func TestEditRejectsBinary(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "x.bin"), []byte{'a', 0, 'b'}, 0o644); err != nil {
		t.Fatal(err)
	}
	e := NewEdit(dir)
	if _, err := e.Run(context.Background(), json.RawMessage(`{"path":"x.bin","old_string":"a","new_string":"c"}`)); err == nil || !strings.Contains(err.Error(), "二进制") {
		t.Errorf("二进制文件应被拒绝，得到 %v", err)
	}
}

func TestEditAppliesBatchAgainstOriginal(t *testing.T) {
	p := writeTemp(t, "b.go", "package b\n\nfunc A() {}\n\nfunc B() {}\n\nvar x = 1\nvar y = 1\n")
	e := NewEdit(filepath.Dir(p))
	// 每条都按修改前的原文定位，所以不必按文件里的先后排列；行号报的也是原文行号。
	raw := `{"path":"b.go","edits":[
		{"old_string":"func B() {}","new_string":"func B() int { return 2 }"},
		{"old_string":"func A() {}","new_string":"func A() {}\n\nfunc B2() {}"},
		{"old_string":"= 1","new_string":"= 0","replace_all":true}
	]}`
	res, err := e.Run(context.Background(), json.RawMessage(raw))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Stdout, "应用 3 条修改，共替换 4 处") || !strings.Contains(res.Stdout, "第 3、5、7、8 行") {
		t.Errorf("Stdout = %q", res.Stdout)
	}
	got, _ := os.ReadFile(p)
	want := "package b\n\nfunc A() {}\n\nfunc B2() {}\n\nfunc B() int { return 2 }\n\nvar x = 0\nvar y = 0\n"
	if string(got) != want {
		t.Errorf("内容 = %q", got)
	}
}

func TestEditBatchFailsAtomically(t *testing.T) {
	const orig = "one\ntwo\nthree\n"
	cases := map[string]string{
		`[{"old_string":"one","new_string":"1"},{"old_string":"four","new_string":"4"}]`:     "找不到 edits 第 2 条的 old_string，整批 2 条修改都没有写入",
		`[{"old_string":"one\ntwo","new_string":"x"},{"old_string":"two","new_string":"2"}]`: "第 1 条和第 2 条的 old_string 有重叠（第 2 行）",
		`[{"old_string":"one","new_string":"1"},{"old_string":"two","new_string":"two"}]`:    "edits 第 2 条的 old_string 与 new_string 相同",
		`[{"old_string":"one","new_string":"1"},{"old_string":"","new_string":"x"}]`:         "edits 第 2 条的 old_string 不能为空",
		`[{"old_string":"one","new_string":"1"},{"old_string":"one","new_string":"uno"}]`:    "有重叠",
		`[{"old_string":"one","new_string":"1"},{"old_string":"two"}]`:                       "第 2 条的 new_string",
		`[{"old_string":"one","new_string":"1"},{"old_string":"two","new_string":null}]`:     "第 2 条的 new_string",
		`[null]`: "第 1 条是 null",
		`[{"old_string":"one","new_string":"1"},null]`: "第 2 条是 null",
		`"[{bad]"`:             "不要把数组编码成字符串",
		`{"old_string":"one"}`: "必须是",
	}
	for edits, want := range cases {
		p := writeTemp(t, "c.txt", orig)
		_, err := NewEdit(filepath.Dir(p)).Run(context.Background(), json.RawMessage(`{"path":"c.txt","edits":`+edits+`}`))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("edits=%s 应报错含 %q，得到 %v", edits, want, err)
		}
		if got, _ := os.ReadFile(p); string(got) != orig {
			t.Errorf("edits=%s 失败时不应改动文件，内容 = %q", edits, got)
		}
	}
}

func TestEditBatchArgumentForms(t *testing.T) {
	p := writeTemp(t, "d.txt", "a\nb\n")
	e := NewEdit(filepath.Dir(p))
	// 两种写法混用时不猜哪个是对的，直接报错。
	_, err := e.Run(context.Background(), json.RawMessage(`{"path":"d.txt","old_string":"a","new_string":"x","edits":[{"old_string":"b","new_string":"y"}]}`))
	if err == nil || !strings.Contains(err.Error(), "只能用一种") {
		t.Fatalf("混用两种写法应报错，得到 %v", err)
	}
	// edits 被模型编码成字符串时也能用。
	_, err = e.Run(context.Background(), json.RawMessage(`{"path":"d.txt","edits":"[{\"old_string\":\"a\",\"new_string\":\"x\"},{\"old_string\":\"b\",\"new_string\":\"y\"}]"}`))
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(p); string(got) != "x\ny\n" {
		t.Errorf("内容 = %q", got)
	}
}

func TestEditBatchKeepsCRLF(t *testing.T) {
	p := writeTemp(t, "w.txt", "a\r\nb\r\nc\r\n")
	_, err := NewEdit(filepath.Dir(p)).Run(context.Background(), json.RawMessage(`{"path":"w.txt","edits":[{"old_string":"a\nb","new_string":"A\nB"},{"old_string":"c","new_string":"C\nD"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(p); string(got) != "A\r\nB\r\nC\r\nD\r\n" {
		t.Errorf("内容 = %q，换行风格应保持 CRLF", got)
	}
}

func TestEditHintsReadLineNumbers(t *testing.T) {
	p := writeTemp(t, "n.go", "func a() {\n\treturn\n}\n")
	_, err := NewEdit(filepath.Dir(p)).Run(context.Background(), json.RawMessage(`{"path":"n.go","old_string":"1\tfunc a() {\n2\t\treturn","new_string":"x"}`))
	if err == nil || !strings.Contains(err.Error(), "行号前缀") {
		t.Errorf("抄进行号时应提示去掉行号，得到 %v", err)
	}
}

func runDelete(t *testing.T, dir, raw string) (string, error) {
	t.Helper()
	res, err := NewDelete(dir).Run(context.Background(), json.RawMessage(raw))
	return res.Stdout, err
}

func TestDeleteFileAndMissingPath(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := runDelete(t, dir, `{"path":"a.txt"}`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "已删除这个文件") || !strings.Contains(out, "1 个文件") {
		t.Errorf("Stdout = %q", out)
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Error("文件应已删除")
	}

	// 路径写错时必须报错：静默成功会让模型以为删掉了。
	if _, err := runDelete(t, dir, `{"path":"nope.txt"}`); err == nil || !strings.Contains(err.Error(), "不存在") {
		t.Errorf("不存在的路径应报错，得到 %v", err)
	}
}

func TestDeleteEmptyDirWithoutRecursive(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "empty")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := runDelete(t, dir, `{"path":"empty"}`); err != nil {
		t.Fatalf("空目录不需要 recursive: %v", err)
	}
	if _, err := os.Stat(sub); !os.IsNotExist(err) {
		t.Error("空目录应已删除")
	}
}

func TestDeleteNonEmptyDirNeedsRecursive(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "tree")
	if err := os.MkdirAll(filepath.Join(sub, "inner"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "inner", "x.txt"), []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := runDelete(t, dir, `{"path":"tree"}`)
	if err == nil {
		t.Fatal("非空目录未开 recursive 应报错")
	}
	// 报错里要带影响范围，模型才能直接判断要不要继续。
	for _, want := range []string{"不是空目录", "1 个文件", "1 个目录", "recursive: true"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("报错缺少 %q: %v", want, err)
		}
	}
	if _, statErr := os.Stat(sub); statErr != nil {
		t.Fatal("报错时不应删除任何东西")
	}

	out, err := runDelete(t, dir, `{"path":"tree","recursive":true}`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "已删除这个目录及其内容") || !strings.Contains(out, "inner") {
		t.Errorf("Stdout = %q", out)
	}
	if _, statErr := os.Stat(sub); !os.IsNotExist(statErr) {
		t.Error("目录应已删除")
	}
}

func TestDeleteDryRunChangesNothing(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "tree")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "a.txt"), []byte("12345"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := runDelete(t, dir, `{"path":"tree","dry_run":true}`)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"dry_run", "1 个文件", "5B", "a.txt"} {
		if !strings.Contains(out, want) {
			t.Errorf("Stdout 缺少 %q: %q", want, out)
		}
	}
	if _, err := os.Stat(filepath.Join(sub, "a.txt")); err != nil {
		t.Error("dry_run 不应删除任何内容")
	}
}

func TestDeleteSymlinkKeepsTarget(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target.txt")
	if err := os.WriteFile(target, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.txt")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("本机不支持创建符号链接: %v", err)
	}
	out, err := runDelete(t, dir, `{"path":"link.txt"}`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "符号链接") {
		t.Errorf("Stdout = %q", out)
	}
	if _, err := os.Lstat(link); !os.IsNotExist(err) {
		t.Error("链接应已删除")
	}
	if b, err := os.ReadFile(target); err != nil || string(b) != "keep" {
		t.Errorf("链接目标不应受影响: %q, %v", b, err)
	}
}

func TestDeleteRefusesDangerousPaths(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "work", "proj")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	d := NewDelete(sub)
	for _, p := range []string{".", "..", sub} {
		raw, _ := json.Marshal(map[string]any{"path": p, "recursive": true})
		if _, err := d.Run(context.Background(), raw); err == nil || !strings.Contains(err.Error(), "拒绝删除") {
			t.Errorf("工作目录及其上级 %q 应被拒绝，得到 %v", p, err)
		}
	}
	if _, err := os.Stat(sub); err != nil {
		t.Error("被拒绝时目录必须还在")
	}
}

func TestGuardDeleteRejectsVolumeRootAndHome(t *testing.T) {
	root := "/"
	if runtime.GOOS == "windows" {
		root = `C:\`
	}
	if err := guardDelete(root, `C:\work`); err == nil || !strings.Contains(err.Error(), "磁盘根目录") {
		t.Errorf("盘符根应被拒绝，得到 %v", err)
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		t.Skip("本机取不到用户主目录")
	}
	// 主目录的上级同时也是工作目录的上级，具体命中哪条守卫取决于传入的 cwd；只要拒绝即可。
	if tmp := t.TempDir(); guardDelete(filepath.Dir(home), tmp) == nil {
		t.Errorf("主目录的上级 %q 应被拒绝", filepath.Dir(home))
	}
	if err := guardDelete(t.TempDir(), t.TempDir()); err != nil {
		t.Errorf("普通临时目录不应被拒绝: %v", err)
	}
}

func TestDeleteReadOnlyFileOnWindows(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "ro.txt")
	if err := os.WriteFile(p, []byte("x"), 0o444); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if _, err := runDelete(t, dir, `{"path":"ro.txt"}`); err != nil {
			t.Fatalf("只读文件在 Unix 上删除只取决于目录权限: %v", err)
		}
		return
	}
	if _, err := runDelete(t, dir, `{"path":"ro.txt"}`); err != nil {
		t.Fatalf("Windows 只读文件应先去掉只读位再删: %v", err)
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Error("只读文件应已删除")
	}
}

func TestDeleteReportCapsNames(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "many")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < maxReportNames+5; i++ {
		if err := os.WriteFile(filepath.Join(sub, fmt.Sprintf("f%02d.txt", i)), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	out, err := runDelete(t, dir, `{"path":"many","recursive":true}`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "…还有 5 项没列出") {
		t.Errorf("超出上限应折叠: %q", out)
	}
}
