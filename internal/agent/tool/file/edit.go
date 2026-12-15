package file

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/shumengya/sprout/internal/agent/tool"
)

// Edit 按原文片段替换文件里的一处或多处内容。
//
// 和 write 的区别：write 要模型先把整份文件复述一遍，长文件既费 token 又容易抄错；
// edit 只提交被改的那一段，改不到、改到多处都会明确报错，不会悄悄改错地方。
// 同一文件的多处改动可以放进 edits 一次提交，省掉一处一个调用的往返。
type Edit struct {
	dir string
}

func NewEdit(dir string) *Edit { return &Edit{dir: dir} }

func (t *Edit) Name() string { return "edit" }

// Parallel 返回 false：edit 是读出、替换、写回，两个调用并发改同一个文件时后写的会覆盖先写的。
func (t *Edit) Parallel() bool { return false }

func (t *Edit) Description() string {
	return "按原文片段修改一个已有文件。单处传 path、old_string、new_string；多处只传 path 和 edits。每处都要给出不同的原文和新内容，删除片段时显式传空字符串作为 new_string。\n" +
		"同一文件要改多处时，把它们全部放进 edits 数组一次提交，不要一处调用一次。每条都对照修改前的原文匹配（不是上一条改完的结果），彼此不能重叠；任何一条失败整批都不写入，报错会指出是第几条。\n" +
		"相隔只有几行的改动合成一条：old_string 覆盖整片区域，new_string 给出改好后的整片，比逐行拆开更少出错。\n" +
		"old_string 必须和文件内容逐字相同（含缩进），不要带上 read 输出里的行号；默认还必须在文件里唯一，不唯一时扩大上下文，或按需设 replace_all 替换全部。\n" +
		"要先 read 一遍再改，照抄原文里真实存在的片段，不要凭记忆写。文件不存在时不会新建，改用 write；大半个文件都要改时也直接用 write 整份重写。\n" +
		"改动先写临时文件再原子替换，不会留下半截文件；保留原文件的换行符风格（CRLF 或 LF）与权限。"
}

func (t *Edit) Parameters() json.RawMessage {
	return json.RawMessage(`{
  "type": "object",
  "properties": {
    "path": {
      "type": "string",
      "description": "要修改的文件路径，可以是绝对路径，或相对工作目录的路径。"
    },
    "old_string": {
      "type": "string",
      "description": "只改一处时用：要被替换的原片段，必须与文件内容逐字一致（含缩进和空行）。用了 edits 就不要再填。"
    },
    "new_string": {
      "type": "string",
      "description": "只改一处时必填：替换成的新内容。删除片段传空字符串，不可省略或传 null。"
    },
    "replace_all": {
      "type": "boolean",
      "description": "为 true 时替换 old_string 的全部匹配；默认 false，要求 old_string 在文件里唯一。"
    },
    "edits": {
      "type": "array",
      "description": "直接传对象数组，不要传字符串或 null 元素。每条都对照原文匹配，彼此不能重叠，省去没有变化的条目。",
      "items": {
        "type": "object",
        "properties": {
          "old_string": { "type": "string", "description": "要被替换的原片段，与文件内容逐字一致。" },
          "new_string": { "type": "string", "description": "替换成的新内容。" },
          "replace_all": { "type": "boolean", "description": "为 true 时替换这条 old_string 的全部匹配。" }
        },
        "required": ["old_string", "new_string"]
      }
    }
  },
  "required": ["path"]
}`)
}

type editOp struct {
	OldString  string  `json:"old_string"`
	NewString  *string `json:"new_string"`
	ReplaceAll bool    `json:"replace_all"`
}

type editArgs struct {
	Path string `json:"path"`
	editOp
	Edits json.RawMessage `json:"edits"`
}

// ops 把两种写法统一成一组修改。
func (a editArgs) ops() ([]*editOp, error) {
	raw := a.Edits
	// 一些模型会把嵌套数组再编码成一个 JSON 字符串传过来，这里拆一层，免得它退回一处一调。
	if len(raw) > 0 && raw[0] == '"' {
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return nil, fmt.Errorf("参数 edits 不是数组: %w", err)
		}
		raw = json.RawMessage(s)
	}
	var edits []*editOp
	if len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &edits); err != nil {
			return nil, fmt.Errorf("参数 edits 必须是对象数组，不要把数组编码成字符串。示例：[{\"old_string\":\"原文\",\"new_string\":\"新内容\"}]：%w", err)
		}
	}
	if len(edits) == 0 {
		return []*editOp{&a.editOp}, nil
	}
	if a.OldString != "" || a.NewString != nil {
		return nil, fmt.Errorf("old_string / new_string 与 edits 只能用一种：单处请省略 edits，多处请只传 path 和 edits")
	}
	return edits, nil
}

// span 是一处待替换的位置，坐标是统一成 LF 之后的原文字节偏移。
type span struct {
	start, end int
	repl       string
	op         int // 来自第几条修改，0 起始
}

func (t *Edit) Run(ctx context.Context, raw json.RawMessage) (tool.Result, error) {
	var a editArgs
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &a); err != nil {
			return tool.Result{}, fmt.Errorf("参数不是有效的 JSON 对象: %w", err)
		}
	}
	start := time.Now()
	ops, err := a.ops()
	if err != nil {
		return tool.Result{}, err
	}
	batch := len(ops) > 1
	for i, op := range ops {
		if op == nil {
			return tool.Result{}, fmt.Errorf(`edits 第 %d 条是 null，应为 {"old_string":"原文","new_string":"新内容"}；只改一处可省略 edits，直接传 path、old_string 和 new_string`, i+1)
		}
		if op.OldString == "" {
			return tool.Result{}, fmt.Errorf("参数 %sold_string 不能为空，请从 read 结果中选取要替换的原文；新建文件用 write", label(batch, i))
		}
		if op.NewString == nil {
			return tool.Result{}, fmt.Errorf("参数 %snew_string 必须是字符串；删除片段请显式传空字符串", label(batch, i))
		}
		if op.OldString == *op.NewString {
			return tool.Result{}, fmt.Errorf("%sold_string 与 new_string 相同，没有要改的内容。文件未修改，请只提交有变化的条目", label(batch, i))
		}
	}
	abs, err := resolve(t.dir, a.Path)
	if err != nil {
		return tool.Result{}, err
	}
	info, err := checkFile(abs)
	if err != nil {
		return tool.Result{}, err
	}
	if info.Size() > MaxReadBytes {
		return tool.Result{}, fmt.Errorf("%s 有 %s，超过 edit 的 %s 上限，请用 shell 工具按需处理",
			abs, humanBytes(info.Size()), humanBytes(MaxReadBytes))
	}
	if err := ctx.Err(); err != nil {
		return tool.Result{}, err
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return tool.Result{}, fmt.Errorf("读取 %s 失败: %w", abs, err)
	}
	if isBinary(data) {
		return tool.Result{}, fmt.Errorf("%s 看起来是二进制文件（含 NUL 字节），edit 只处理文本；请用 shell 工具处理", abs)
	}

	// 读出来的原文按 CRLF 统一成 LF 再匹配：模型从 read 的输出里抄片段时拿不到行尾的 \r，
	// 直接拿带 \r 的原文匹配会永远匹配不上。写回时再恢复原来的风格。
	// new_string 同样归一，避免替换后在同一文件里混出两种换行。
	crlf := strings.Contains(string(data), "\r\n")
	text := string(data)
	norm := func(s string) string { return s }
	if crlf {
		norm = func(s string) string { return strings.ReplaceAll(s, "\r\n", "\n") }
		text = norm(text)
	}

	unchanged := "文件没有被修改"
	if batch {
		unchanged = fmt.Sprintf("整批 %d 条修改都没有写入", len(ops))
	}
	var spans []span
	for i, op := range ops {
		old, repl := norm(op.OldString), norm(*op.NewString)
		found := matches(text, old)
		switch {
		case len(found) == 0:
			return tool.Result{}, fmt.Errorf("%s 里找不到 %sold_string，%s。%s",
				abs, label(batch, i), unchanged, missHint(text, old))
		case len(found) > 1 && !op.ReplaceAll:
			return tool.Result{}, fmt.Errorf("%s 里 %sold_string 出现了 %d 处（第 %s 行），%s：加上更多上下文让它唯一，或设 replace_all 全部替换",
				abs, label(batch, i), len(found), lineNumbers(text, found), unchanged)
		}
		for _, pos := range found {
			spans = append(spans, span{start: pos, end: pos + len(old), repl: repl, op: i})
		}
	}

	// 所有位置都对照原文找，改之前先确认彼此不重叠，否则后一处会改到前一处已经换掉的内容。
	slices.SortFunc(spans, func(x, y span) int { return x.start - y.start })
	for k := 1; k < len(spans); k++ {
		p, q := spans[k-1], spans[k]
		if q.start < p.end {
			first, second := min(p.op, q.op), max(p.op, q.op)
			return tool.Result{}, fmt.Errorf("%s 里 edits 第 %d 条和第 %d 条的 old_string 有重叠（第 %s 行），%s：把它们合成一条，或让两段不相交",
				abs, first+1, second+1, lineNumbers(text, []int{q.start}), unchanged)
		}
	}

	var b strings.Builder
	last := 0
	starts := make([]int, len(spans))
	for k, s := range spans {
		b.WriteString(text[last:s.start])
		b.WriteString(s.repl)
		last = s.end
		starts[k] = s.start
	}
	b.WriteString(text[last:])
	out := b.String()
	if crlf {
		out = strings.ReplaceAll(out, "\n", "\r\n")
	}
	if err := WriteAtomic(abs, out, info.Mode().Perm()); err != nil {
		return tool.Result{}, err
	}

	what := fmt.Sprintf("替换 %d 处", len(spans))
	if batch {
		what = fmt.Sprintf("应用 %d 条修改，共替换 %d 处", len(ops), len(spans))
	}
	// text 与 b.String() 都是统一成 LF 的版本，diff 不受换行风格影响。
	change := fileChange(abs, text, b.String(), false)
	return tool.Result{
		Command: "edit " + abs,
		Stdout: fmt.Sprintf("已在 %s %s（原文第 %s 行），%s：现在 %d 行，%d 字节",
			abs, what, lineNumbers(text, starts), changeSummary(change), len(splitLines(out)), len(out)),
		Duration: time.Since(start),
		Change:   change,
	}, nil
}

// label 是批量修改时报错里指明哪一条的前缀；只有一处修改时为空，保持原来的说法。
func label(batch bool, i int) string {
	if !batch {
		return ""
	}
	return fmt.Sprintf("edits 第 %d 条的 ", i+1)
}

// matches 返回 needle 在 text 里互不重叠的出现位置，与 strings.Count / ReplaceAll 的计数一致。
func matches(text, needle string) []int {
	var found []int
	for i := 0; ; {
		j := strings.Index(text[i:], needle)
		if j < 0 {
			return found
		}
		found = append(found, i+j)
		i += j + len(needle)
	}
}

// lineNumbers 把升序的字节偏移换成行号，最多列 8 处，多出来的写成“等 N 处”。
func lineNumbers(text string, positions []int) string {
	var lines []string
	line, prev := 1, 0
	for _, pos := range positions[:min(len(positions), 8)] {
		line += strings.Count(text[prev:pos], "\n")
		prev = pos
		lines = append(lines, fmt.Sprint(line))
	}
	s := strings.Join(lines, "、")
	if len(positions) > len(lines) {
		s += fmt.Sprintf(" 等 %d 处", len(positions))
	}
	return s
}

// readPrefix 匹配 read 输出每行开头的行号和制表符。
var readPrefix = regexp.MustCompile(`(?m)^ *\d+\t`)

// missHint 给找不到原文时的下一步建议。模型最常见的抄错是把 read 输出里的行号一起抄进来，
// 去掉行号能匹配上时直接点明，省得它再 read 一遍去找差异。
func missHint(text, old string) string {
	if stripped := readPrefix.ReplaceAllString(old, ""); stripped != old && strings.Contains(text, stripped) {
		return "old_string 里带了 read 输出的行号前缀（行首的数字和制表符），去掉行号再试"
	}
	return "先用 read 确认原文（注意缩进和空行要逐字一致）"
}
