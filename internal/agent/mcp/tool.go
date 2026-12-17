package mcp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/shumengya/sprout/internal/agent/tool"
)

// Tool 把一个 MCP 工具适配成 agent 的工具。
type Tool struct {
	client *Client
	// name 由注册方定：通常是清洗后的原始名字（ToolName），重名时是 QualifiedName，或 mcp.jsonc 里改的名字。
	name   string
	remote string // 服务端上的原始工具名
	schema json.RawMessage
	desc   string
}

// NewTool 构造适配器。name 必须已满足模型的工具命名约束。
func NewTool(c *Client, name, remote string, info ToolInfo) *Tool {
	return &Tool{client: c, name: name, remote: remote, schema: info.InputSchema, desc: info.Description}
}

func (t *Tool) Name() string { return t.name }

// Aliases 让子代理定义里的 mcp__<服务端>__* 通配继续能按服务端选工具。
func (t *Tool) Aliases() []string { return []string{LegacyName(t.client.spec.Name, t.remote)} }

func (t *Tool) Description() string {
	d := t.desc
	if strings.TrimSpace(d) == "" {
		d = "MCP 工具 " + t.remote + "（服务端没有提供说明）。"
	}
	return fmt.Sprintf("%s\n（来自 MCP 服务端 %s，工具名 %s）", d, t.client.spec.Name, t.remote)
}

func (t *Tool) Parameters() json.RawMessage {
	if len(t.schema) == 0 || string(t.schema) == "null" {
		return json.RawMessage(`{"type":"object","properties":{}}`)
	}
	return t.schema
}

func (t *Tool) Run(ctx context.Context, raw json.RawMessage) (tool.Result, error) {
	start := time.Now()
	res, err := t.client.Call(ctx, t.remote, raw)
	dur := time.Since(start)
	if err != nil {
		return tool.Result{Command: "mcp " + t.client.spec.Name + "/" + t.remote, Duration: dur}, err
	}

	text, images := renderContent(res.Content, tool.SavePathFrom(ctx))
	var out strings.Builder
	out.WriteString(text)
	// 规范要求返回 structuredContent 的服务端同时在 text 里放一份序列化 JSON，
	// 两份都发给模型等于同一内容占两倍上下文；只在没有 text 时才用它。
	if !hasText(res.Content) && len(res.StructuredContent) > 0 && string(res.StructuredContent) != "null" {
		out.WriteString("\n--- structuredContent ---\n")
		out.Write(res.StructuredContent)
		out.WriteByte('\n')
	}
	stdout, truncated := clip(out.String(), tool.SavePathFrom(ctx))

	exit := 0
	stderr := ""
	if res.IsError {
		exit = 1
		stderr = "工具报告失败（isError: true）"
	}
	return tool.Result{
		Command:   "mcp " + t.client.spec.Name + "/" + t.remote,
		Stdout:    stdout,
		Stderr:    stderr,
		ExitCode:  exit,
		Truncated: truncated,
		Duration:  dur,
		Images:    images,
	}, nil
}

func hasText(content []Content) bool {
	for _, c := range content {
		if c.Type == "text" && strings.TrimSpace(c.Text) != "" {
			return true
		}
	}
	return false
}

// maxOutput 与 shell 工具的输出上限（shell.MaxOutput）一致。搜索、抓取类服务端单条结果可达数十万字符，
// 不设上限时一批并行调用就能吃掉十几万 token。不 import shell，理由同 maxImageBytes。
const maxOutput = 50 * 1024

// clip 超过 maxOutput 时保留头尾各一半、中间换成截断标记，标记格式与 shell 工具相同。
// 切点落在多字节字符中间时向内收，保证结果仍是合法 UTF-8。
// savePath 非空时把完整文本写到 savePath+".txt"，标记里给出路径；写不成就只截断。
func clip(s, savePath string) (string, bool) {
	if len(s) <= maxOutput {
		return s, false
	}
	cut := maxOutput / 2
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	start := len(s) - maxOutput/2
	for start < len(s) && !utf8.RuneStart(s[start]) {
		start++
	}
	where := ""
	if savePath != "" {
		p := savePath + ".txt"
		err := os.MkdirAll(filepath.Dir(p), 0o755)
		if err == nil {
			err = os.WriteFile(p, []byte(s), 0o600)
		}
		if err == nil {
			where = "，完整输出已保存到 " + p
		}
	}
	return fmt.Sprintf("%s\n…[中间已截断 %d 字节%s]…\n%s", s[:cut], start-cut, where, s[start:]), true
}

// renderContent 把结果内容转成给模型的文本和图片；不合格的图片只在文本里说明原因。
func renderContent(content []Content, savePath string) (string, []tool.Image) {
	var out strings.Builder
	var images []tool.Image
	for i, c := range content {
		if c.Type == "resource" && c.Resource != nil {
			r := c.Resource
			if r.URI != "" {
				fmt.Fprintf(&out, "--- %s ---\n", r.URI)
			}
			switch {
			case r.Blob != "":
				c = Content{Type: "blob", Data: r.Blob, MimeType: r.MimeType}
			case r.Text != "":
				c = Content{Type: "text", Text: r.Text}
			default:
				fmt.Fprintf(&out, "[空内容：%s]\n", orUnknown(r.URI))
				continue
			}
		}
		switch c.Type {
		case "text":
			out.WriteString(c.Text)
			if !strings.HasSuffix(c.Text, "\n") {
				out.WriteByte('\n')
			}
		case "image", "blob":
			img, err := toolImage(c)
			if err != nil {
				if c.Type == "blob" {
					writeAttachment(&out, savePath, i+1, c, err)
					continue
				}
				fmt.Fprintf(&out, "[图片内容：%s，未附上：%v]\n", orUnknown(c.MimeType), err)
				continue
			}
			images = append(images, img)
			// 文本里留一行标记：界面的工具输出里看得到有图，模型也知道第几张图对应哪里。
			fmt.Fprintf(&out, "[图片 %d：%s，已附在结果后]\n", len(images), img.MediaType)
		case "audio":
			writeAttachment(&out, savePath, i+1, c, nil)
		case "resource":
			fmt.Fprintf(&out, "[资源：%s]\n", orUnknown(c.URI))
		case "resource_link":
			fmt.Fprintf(&out, "[资源链接：%s", orUnknown(c.URI))
			for _, v := range []string{c.Name, c.Title, c.MimeType, c.Description} {
				if v != "" {
					fmt.Fprintf(&out, "，%s", oneLine(v))
				}
			}
			if c.Size > 0 {
				fmt.Fprintf(&out, "，%d 字节", c.Size)
			}
			out.WriteString("]\n")
		default:
			fmt.Fprintf(&out, "[%s 内容]\n", orUnknown(c.Type))
		}
	}
	return out.String(), images
}

// 文件名只取自会话的调用编号和块序号，不使用服务端传入的路径或扩展名。
func writeAttachment(out *strings.Builder, prefix string, index int, c Content, imageErr error) {
	data, err := base64.StdEncoding.DecodeString(c.Data)
	if err != nil || len(data) == 0 {
		fmt.Fprintf(out, "[附件：%s，base64 无效或数据为空]\n", orUnknown(c.MimeType))
		return
	}
	mt := strings.ToLower(strings.TrimSpace(strings.SplitN(c.MimeType, ";", 2)[0]))
	if strings.HasPrefix(mt, "text/") && utf8.Valid(data) {
		fmt.Fprintln(out, string(data))
		return
	}
	kind := "二进制内容"
	if c.Type == "audio" || strings.HasPrefix(mt, "audio/") {
		kind = "音频"
	}
	fmt.Fprintf(out, "[%s：%s，%d 字节", kind, orUnknown(mt), len(data))
	if prefix == "" {
		if imageErr != nil {
			fmt.Fprintf(out, "，%v", imageErr)
		}
		out.WriteString("，没有会话输出目录，未保存]\n")
		return
	}
	ext := map[string]string{"audio/wav": "wav", "audio/x-wav": "wav", "audio/mpeg": "mp3", "audio/mp3": "mp3", "audio/ogg": "ogg", "audio/flac": "flac", "audio/mp4": "m4a", "audio/webm": "webm", "application/pdf": "pdf"}[mt]
	if ext == "" {
		ext = "bin"
	}
	path := fmt.Sprintf("%s.%d.%s", prefix, index, ext)
	if err = os.MkdirAll(filepath.Dir(path), 0o700); err == nil {
		err = os.WriteFile(path, data, 0o600)
	}
	if err != nil {
		fmt.Fprintf(out, "，保存失败：%v]\n", err)
		return
	}
	fmt.Fprintf(out, "，已保存到 %s]\n", path)
}

// maxImageBytes 与用户输入图片的上限（media.MaxImageBytes）一致：多数服务商限制 base64 后 5MB 左右。
// 不 import media，免得 mcp 包为一个常量多依赖一层。
const maxImageBytes = 3 << 20

// toolImage 校验服务端给的图片：base64 要能解开、不超过上限、内容是四种支持的格式之一。
// 类型以内容嗅探为准，mimeType 只是声明，服务端写错时照样能发对。
func toolImage(c Content) (tool.Image, error) {
	raw, err := base64.StdEncoding.DecodeString(c.Data)
	if err != nil {
		return tool.Image{}, fmt.Errorf("base64 无效")
	}
	if len(raw) == 0 {
		return tool.Image{}, fmt.Errorf("数据为空")
	}
	if len(raw) > maxImageBytes {
		return tool.Image{}, fmt.Errorf("有 %d 字节，超过上限 %d", len(raw), maxImageBytes)
	}
	switch mt := http.DetectContentType(raw); mt {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return tool.Image{MediaType: mt, Data: c.Data}, nil
	}
	return tool.Image{}, fmt.Errorf("不是支持的格式（png / jpeg / gif / webp）")
}

func orUnknown(s string) string {
	if strings.TrimSpace(s) == "" {
		return "未知"
	}
	return s
}
