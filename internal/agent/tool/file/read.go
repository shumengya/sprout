package file

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/shumengya/sprout/internal/agent/tool"
	"github.com/shumengya/sprout/internal/media"
)

const (
	// DefaultReadLines 是一次 read 默认返回的行数。
	DefaultReadLines = 2000
	// maxReadLines 是 limit 的上限，防止一次把整个大日志塞进上下文。
	maxReadLines = 20000
	// maxReadOutput 是返回给模型的字节上限，与 shell 工具一致。
	maxReadOutput = 50 * 1024
)

// Read 按行读取文本文件。
type Read struct {
	dir string
}

func NewRead(dir string) *Read { return &Read{dir: dir} }

func (t *Read) Name() string { return "read" }

func (t *Read) Description() string {
	return "读取一个文本文件，按行号返回。适合看代码、配置和日志，不必起 shell 进程。\n" +
		"也能直接看图片（png / jpeg / gif / webp）：图片附在结果里交给你看，截图、照片、设计稿、图表都用它打开，不需要 OCR 或脚本；" +
		"长边超过 2000 像素或大于 3MB 的会先等比缩小。当前模型不支持图片输入时只会得到一句占位说明。\n" +
		"相对路径相对启动时的工作目录。文本文件超过 10MB 或看起来是二进制（含 NUL 字节）时拒绝读取，请改用 bash / powershell 工具。\n" +
		"默认从第 1 行读 2000 行；文件更长时用 offset / limit 读后续部分。输出超过 50KB 会被截断。"
}

func (t *Read) Parameters() json.RawMessage {
	return json.RawMessage(`{
  "type": "object",
  "properties": {
    "path": {
      "type": "string",
      "description": "要读取的文件路径，可以是绝对路径，或相对工作目录的路径。"
    },
    "offset": {
      "type": "integer",
      "minimum": 1,
      "description": "从第几行开始读（1 起始），默认 1。"
    },
    "limit": {
      "type": "integer",
      "minimum": 1,
      "maximum": 20000,
      "description": "最多读多少行，默认 2000，最大 20000。"
    }
  },
  "required": ["path"]
}`)
}

// readArgs 是 read 的参数。
type readArgs struct {
	Path   string `json:"path"`
	Offset int    `json:"offset"`
	Limit  int    `json:"limit"`
}

func (t *Read) Run(ctx context.Context, raw json.RawMessage) (tool.Result, error) {
	var a readArgs
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &a); err != nil {
			return tool.Result{}, fmt.Errorf("参数不是有效的 JSON 对象: %w", err)
		}
	}
	start := time.Now()
	abs, err := resolve(t.dir, a.Path)
	if err != nil {
		return tool.Result{}, err
	}
	info, err := checkFile(abs)
	if err != nil {
		return tool.Result{}, err
	}
	// 图片要在 10MB 上限之前分流：手机照片、4K 截图常常更大，media 会把它们缩到能发给模型的大小。
	if isImage(abs) {
		return readImage(abs, info, start)
	}
	if info.Size() > MaxReadBytes {
		return tool.Result{}, fmt.Errorf("%s 有 %s，超过 read 的 %s 上限，请用 bash / powershell 工具读取指定部分",
			abs, humanBytes(info.Size()), humanBytes(MaxReadBytes))
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return tool.Result{}, fmt.Errorf("读取 %s 失败: %w", abs, err)
	}
	if isBinary(data) {
		return tool.Result{}, fmt.Errorf("%s 看起来是二进制文件（含 NUL 字节），read 只处理文本；请用 shell 工具处理", abs)
	}

	all := splitLines(string(data))
	offset := max(a.Offset, 1)
	if offset > len(all) && len(all) > 0 {
		return tool.Result{}, fmt.Errorf("%s 只有 %d 行，offset %d 超出范围", abs, len(all), offset)
	}
	limit := a.Limit
	if limit <= 0 {
		limit = DefaultReadLines
	}
	limit = min(limit, maxReadLines)

	// 从 offset 开始取，直到行数或字节数任何一个先到上限。
	var b strings.Builder
	width := len(strconv.Itoa(len(all)))
	last, truncated, longLine := offset-1, false, 0
	for i := offset - 1; i < len(all) && i < offset-1+limit; i++ {
		line := fmt.Sprintf("%*d\t%s\n", width, i+1, all[i])
		if b.Len()+len(line) > maxReadOutput {
			truncated = true
			if i == offset-1 {
				// 第一行本身就超过上限（压缩过的 JS / JSON）：只返回它的开头。
				// 否则什么都没返回，提示却让模型从下一行续读，这一行就永远看不到了。
				cut := maxReadOutput
				for cut > 0 && !utf8.RuneStart(line[cut]) {
					cut--
				}
				b.WriteString(line[:cut] + "\n")
				last, longLine = i, len(all[i])
			}
			break
		}
		b.WriteString(line)
		last = i
	}
	if offset-1 < len(all) && last < offset-1+limit-1 && len(all) > last+1 {
		truncated = true
	}

	var note strings.Builder
	fmt.Fprintf(&note, "%s：共 %d 行，本次返回第 %d–%d 行", abs, len(all), offset, max(last+1, offset))
	switch {
	case longLine > 0 && len(all) > last+1:
		fmt.Fprintf(&note, "（第 %d 行有 %s，超过上限，只返回了开头；这一行的其余部分请用 bash / powershell 工具读取，后面的行用 offset=%d 继续读）",
			last+1, humanBytes(int64(longLine)), last+2)
	case longLine > 0:
		fmt.Fprintf(&note, "（第 %d 行有 %s，超过上限，只返回了开头；其余部分请用 bash / powershell 工具读取）",
			last+1, humanBytes(int64(longLine)))
	case truncated:
		fmt.Fprintf(&note, "（输出达到上限被截断，用 offset=%d 继续读）", last+2)
	}
	return tool.Result{
		Command:   "read " + abs,
		Stdout:    note.String() + "\n" + b.String(),
		Truncated: truncated,
		Duration:  time.Since(start),
	}, nil
}

// isImage 按文件头判断是不是图片，不看扩展名：截图可能被存成 .dat，.png 也可能其实是文本。
// bmp、ico 这类 media 不支持的格式也走图片分支，由它报出支持哪些格式，比笼统的「二进制」更有用。
func isImage(abs string) bool {
	f, err := os.Open(abs)
	if err != nil {
		return false
	}
	defer f.Close()
	head := make([]byte, 512)
	n, _ := io.ReadFull(f, head)
	return strings.HasPrefix(http.DetectContentType(head[:n]), "image/")
}

// readImage 把图片按发给模型的规则整理好，放进结果的 Images；文本部分只说明来源和是否缩小过。
func readImage(abs string, info os.FileInfo, start time.Time) (tool.Result, error) {
	img, _, err := media.LoadImage(abs)
	if err != nil {
		return tool.Result{}, fmt.Errorf("%s: %w", abs, err)
	}
	note := fmt.Sprintf("%s：图片 %s，%s，已附在结果后", abs, img.MediaType, media.Size(int(info.Size())))
	// 原样发送时 base64 长度与原文件严格对应；对不上说明缩放或重新编码过，模型据此知道像素坐标不是原图的。
	if len(img.Data) != base64.StdEncoding.EncodedLen(int(info.Size())) {
		note = fmt.Sprintf("%s：图片 %s，原图超过发送上限（长边 %d 像素或 %s），已等比缩小为 %s 的 %s 后附在结果后",
			abs, media.Size(int(info.Size())), media.MaxImageEdge, media.Size(media.MaxImageBytes),
			media.Size(len(img.Data)*3/4), img.MediaType)
	}
	return tool.Result{
		Command:  "read " + abs,
		Stdout:   note,
		Images:   []tool.Image{{MediaType: img.MediaType, Data: img.Data}},
		Duration: time.Since(start),
	}, nil
}

// splitLines 按 \n 切行，兼容 CRLF；文件末尾的换行不产生空行。
func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	s = strings.TrimSuffix(s, "\n")
	lines := strings.Split(s, "\n")
	for i, ln := range lines {
		lines[i] = strings.TrimSuffix(ln, "\r")
	}
	return lines
}

func humanBytes(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1fMB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1fKB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%dB", n)
}
