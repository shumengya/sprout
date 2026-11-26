package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

const junkSystemPrompt = `你帮用户整理会话列表。下面每个会话给出编号、轮数、工具调用次数和对话摘录。
找出没有保留价值的会话：只有寒暄、试探或测试（“你好”“在吗”“你是什么模型”“测试一下”），没有实际任务；
或者问了一句就放弃了、回答也没有可参考的内容。
只要有实际工作内容（写或改代码、查资料、分析问题、给出了有用的答案），哪怕只有一轮也要保留。拿不准时保留。
只输出一个 JSON 数组，元素是要归档的会话编号（字符串），例如 ["2","5"]；全部保留就输出 []。不要输出别的内容。`

// junkExcerptLimit 是每个会话摘录的字符上限：判断有没有用只需要看开头几句。
const junkExcerptLimit = 1200

// JunkCandidate 是一个待判断的会话。
type JunkCandidate struct {
	Turns   int
	History []Message
}

// JunkSessions 让模型从一批会话里挑出没有保留价值的，返回它们在 list 里的下标（升序）。
// 发一次不带工具、不带思考参数的请求；模型回答里不在范围内的编号直接忽略。
func JunkSessions(ctx context.Context, p Provider, r FastRequest, list []JunkCandidate) ([]int, error) {
	if len(list) == 0 {
		return nil, nil
	}
	var b strings.Builder
	for i, c := range list {
		fmt.Fprintf(&b, "## 会话 %d（%d 轮，工具调用 %d 次）\n%s\n\n", i+1, c.Turns, toolCalls(c.History), junkExcerpt(c.History))
	}
	resp, err := p.Stream(ctx, Request{
		Model: r.Model, System: junkSystemPrompt,
		MaxOutputTokens: summaryMaxOutput(r.MaxOutputTokens), MaxTokensParam: r.MaxTokensParam,
		Messages: []Message{NewTextMessage(RoleUser, strings.TrimSpace(b.String()))},
	}, func(Chunk) error { return ctx.Err() })
	if err != nil {
		return nil, err
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return parseJunk(resp.Message.Text(), len(list))
}

func toolCalls(history []Message) int {
	n := 0
	for _, m := range history {
		n += len(m.ToolCalls)
	}
	return n
}

// junkExcerpt 按顺序取用户与助手的话，超过上限就截断：没用的会话往往一两句就看得出来。
func junkExcerpt(history []Message) string {
	var lines []string
	used := 0
	for _, m := range history {
		text := strings.Join(strings.Fields(m.Text()), " ")
		if text == "" || (m.Role != RoleUser && m.Role != RoleAssistant) {
			continue
		}
		who := "用户"
		if m.Role == RoleAssistant {
			who = "助手"
		}
		line := who + ": " + clip(text, 300)
		if used += len([]rune(line)); used > junkExcerptLimit {
			lines = append(lines, "……")
			break
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		return "（没有文字内容）"
	}
	return strings.Join(lines, "\n")
}

// parseJunk 从回答里取出 JSON 数组。模型偶尔会包一层代码块或写成数字，都接受；取不到数组算失败，
// 而不是当成“全部保留”，免得模型答非所问时悄悄什么都不做。
func parseJunk(text string, n int) ([]int, error) {
	start, end := strings.Index(text, "["), strings.LastIndex(text, "]")
	if start < 0 || end < start {
		return nil, errors.New("模型没有按要求返回编号列表")
	}
	var raw []any
	if err := json.Unmarshal([]byte(text[start:end+1]), &raw); err != nil {
		return nil, fmt.Errorf("模型返回的编号列表无法解析: %w", err)
	}
	seen := map[int]bool{}
	var out []int
	for _, v := range raw {
		var k int
		switch x := v.(type) {
		case string:
			k, _ = strconv.Atoi(strings.TrimSpace(x))
		case float64:
			k = int(x)
		}
		if k >= 1 && k <= n && !seen[k] {
			seen[k] = true
			out = append(out, k-1)
		}
	}
	slices.Sort(out)
	return out, nil
}
