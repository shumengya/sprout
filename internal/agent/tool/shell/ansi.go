package shell

import (
	"bytes"
	"io"
	"regexp"
)

// reANSI 匹配终端控制序列：CSI（颜色、光标）、OSC（标题、超链接，BEL 或 ESC \ 结尾）、
// DCS / SOS / PM / APC（ESC \ 结尾），以及 ESC 加一个字符的短序列。
// 短序列排除了 [ ] P X ^ _：它们是上面几类的开头，未写完的 CSI / OSC 不能被当成短序列吃掉一半。
var reANSI = regexp.MustCompile(`\x1b(?:\[[0-?]*[ -/]*[@-~]|\][^\x07\x1b]*(?:\x07|\x1b\\)|[PX^_][^\x1b]*\x1b\\|[ -/]*[0-OQ-WYZ\\\x60-~])`)

// ansiHold 是末尾最多暂扣多少字节等待序列写完。OSC 超链接带 URL，比颜色序列长得多。
const ansiHold = 256

// ansiFilter 在输出进入缓冲之前去掉控制序列。pwsh 7 在输出被重定向时仍给 Format-Table 表头上色，
// 真实会话里约五分之一的 powershell 结果带转义序列，对模型只是噪声，还占输出上限。
// 序列可能被管道切在两次 Write 之间，所以末尾未写完的部分先扣下，和下一次写入拼起来再处理。
type ansiFilter struct {
	w       io.Writer
	pending []byte
}

func (f *ansiFilter) Write(p []byte) (int, error) {
	data := reANSI.ReplaceAll(append(f.pending, p...), nil)
	keep := len(data)
	if i := bytes.IndexByte(data[max(0, len(data)-ansiHold):], 0x1b); i >= 0 {
		keep = max(0, len(data)-ansiHold) + i
	}
	if _, err := f.w.Write(data[:keep]); err != nil {
		return 0, err
	}
	f.pending = append(f.pending[:0], data[keep:]...)
	return len(p), nil
}

// flush 写出扣下的部分：进程已经结束，没写完的序列不会再写完了，原样保留。
func (f *ansiFilter) flush() {
	if len(f.pending) > 0 {
		f.w.Write(f.pending)
		f.pending = nil
	}
}
