package shell

import (
	"bytes"
	"testing"
)

func TestANSIFilterStripsSequences(t *testing.T) {
	cases := map[string]string{
		"pwsh 表头": "\x1b[32;1m   Id\x1b[0m\x1b[32;1m Name\x1b[0m\n",
		"OSC 超链接": "\x1b]8;;https://example.com\x1b\\   Id Name\x1b]8;;\x1b\\\n",
		"OSC 标题":  "\x1b]0;title\x07   Id Name\n",
		"光标与字符集":  "\x1b[?25l\x1b(B   Id Name\x1b[K\n",
	}
	for name, in := range cases {
		var out bytes.Buffer
		f := &ansiFilter{w: &out}
		f.Write([]byte(in))
		f.flush()
		if got := out.String(); got != "   Id Name\n" {
			t.Errorf("%s: got %q", name, got)
		}
	}
}

func TestANSIFilterSplitAcrossWrites(t *testing.T) {
	in := "red \x1b[31mtext\x1b[0m and \x1b]8;;https://example.com/a/b\x1b\\link\x1b]8;;\x1b\\ end\n"
	// 每个切分点都试一遍：序列被管道切开时也不能漏出半截。
	for cut := 1; cut < len(in); cut++ {
		var out bytes.Buffer
		f := &ansiFilter{w: &out}
		f.Write([]byte(in[:cut]))
		f.Write([]byte(in[cut:]))
		f.flush()
		if got := out.String(); got != "red text and link end\n" {
			t.Fatalf("在 %d 处切开: got %q", cut, got)
		}
	}
}

func TestANSIFilterKeepsLoneEscape(t *testing.T) {
	var out bytes.Buffer
	f := &ansiFilter{w: &out}
	f.Write([]byte("a\x1b"))
	f.flush()
	if got := out.String(); got != "a\x1b" {
		t.Fatalf("没写完的序列在结束时应原样保留: %q", got)
	}
}
