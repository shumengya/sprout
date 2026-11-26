package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// ErrNothingToTitle 表示历史里没有可总结的对话（只有工具结果或是空会话）。
var ErrNothingToTitle = errors.New("会话里还没有对话，没什么可总结的")

const titleSystemPrompt = `你给对话起标题，标题显示在会话列表里，帮用户以后找回这次对话。
根据下面的对话记录，用一句短语概括这次对话具体在做什么。
要求：
- 只输出标题本身：不要引号、书名号、“标题：”之类的前缀，不要解释，不要换行
- 用对话的主要语言；中文不超过 20 个字，英文不超过 8 个词
- 写具体的对象和动作（例如“给 /skills 面板加删除登记”），不要“问题咨询”“代码修改”这类空泛的词`

// titleInputLimit 是交给模型的对话记录的字符上限。标题只需要知道在做什么，不必读全文。
const titleInputLimit = 12000

// maxTitleRunes 是标题保留的最大字符数；模型偶尔不守长度要求。
const maxTitleRunes = 40

// FastRequest 是起标题、挑垃圾会话这类小任务请求里与模型相关的参数。
type FastRequest struct {
	Model           string
	MaxOutputTokens int // 0 表示不发送；推理模型会先花输出 token 思考，所以和摘要请求用同一个下限
	MaxTokensParam  string
}

// Title 让模型给一段历史起标题，发一次不带工具、不带思考参数的请求。
func Title(ctx context.Context, p Provider, r FastRequest, history []Message) (string, error) {
	input := renderForTitle(history, titleInputLimit)
	if input == "" {
		return "", ErrNothingToTitle
	}
	resp, err := p.Stream(ctx, Request{
		Model: r.Model, System: titleSystemPrompt,
		MaxOutputTokens: summaryMaxOutput(r.MaxOutputTokens), MaxTokensParam: r.MaxTokensParam,
		Messages: []Message{NewTextMessage(RoleUser, input)},
	}, func(Chunk) error { return ctx.Err() })
	if err != nil {
		return "", err
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	title := cleanTitle(resp.Message.Text())
	switch {
	case title != "":
		return title, nil
	case resp.StopReason == StopLength:
		return "", errors.New("模型的输出被长度上限截断，没有给出标题")
	}
	return "", errors.New("模型返回了空标题")
}

// renderForTitle 把历史渲染成纯文本：只取用户和助手说的话，工具调用与结果对“在做什么”帮助不大。
// 超过 limit 个字符时保留开头三分之二与结尾三分之一：开头说明来意，结尾说明后来做到了哪里。
func renderForTitle(history []Message, limit int) string {
	var lines []string
	for _, m := range history {
		text := strings.TrimSpace(m.Text())
		if text == "" {
			continue
		}
		switch m.Role {
		case RoleUser:
			lines = append(lines, "用户: "+clip(text, 1500))
		case RoleAssistant:
			lines = append(lines, "助手: "+clip(text, 600))
		}
	}
	if len(lines) == 0 {
		return ""
	}
	size := func(s string) int { return utf8.RuneCountInString(s) + 1 }
	total := 0
	for _, l := range lines {
		total += size(l)
	}
	if total <= limit {
		return strings.Join(lines, "\n")
	}
	head, used := 0, 0
	for head < len(lines) && used+size(lines[head]) <= limit*2/3 {
		used += size(lines[head])
		head++
	}
	tail, used := len(lines), 0
	for tail > head && used+size(lines[tail-1]) <= limit/3 {
		used += size(lines[tail-1])
		tail--
	}
	if head == 0 { // 第一条就超出：截断它，来意比什么都重要
		return clip(lines[0], limit)
	}
	out := append([]string{}, lines[:head]...)
	out = append(out, fmt.Sprintf("（中间省略 %d 条消息）", tail-head))
	return strings.Join(append(out, lines[tail:]...), "\n")
}

// cleanTitle 取模型输出的第一行非空文字，去掉常见的前缀、引号和句末标点。
func cleanTitle(s string) string {
	var line string
	for l := range strings.SplitSeq(s, "\n") {
		if line = strings.TrimSpace(l); line != "" {
			break
		}
	}
	for _, p := range []string{"标题：", "标题:", "Title:", "title:"} {
		line = strings.TrimSpace(strings.TrimPrefix(line, p))
	}
	const quotes = "\"'`“”‘’「」『』《》*# "
	line = strings.TrimRight(strings.Trim(line, quotes), quotes+"。.！!")
	if r := []rune(line); len(r) > maxTitleRunes {
		line = string(r[:maxTitleRunes])
	}
	return strings.TrimSpace(line)
}
