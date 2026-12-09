package main

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/shumengya/sprout/internal/agent/config"
	"github.com/shumengya/sprout/internal/tui"
)

// minContextLimit 是 /context 接受的最小上限。再小的话压缩预算只剩几百 token，每一步都在压缩；
// 这种值多半是把 /context 256k 打成了 /context 256。
const minContextLimit = 4000

// contextPresets 是 /context 参数补全里列出的常用大小。
var contextPresets = []string{"128k", "200k", "256k", "400k", "500k", "512k", "1m", "2m"}

// parseContextLimit 解析 256k、1m、1.5m、1048576 这类写法。
// k、m 按 1000 进位，与各家标称的 200K、1M 一致；要 2 的幂就直接写数字（如 1048576）。
func parseContextLimit(s string) (int, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	num, unit := s, 1.0
	switch {
	case strings.HasSuffix(s, "k"):
		num, unit = strings.TrimSuffix(s, "k"), 1e3
	case strings.HasSuffix(s, "m"):
		num, unit = strings.TrimSuffix(s, "m"), 1e6
	}
	f, err := strconv.ParseFloat(num, 64)
	// ParseFloat 也认 inf、nan、科学计数和十六进制，这里只要普通的十进制数。
	if err != nil || strings.Trim(num, "0123456789.") != "" || f <= 0 {
		return 0, fmt.Errorf("看不懂 %q，请写成 256k、1m、token 数（如 1048576）或 off", s)
	}
	n := f * unit
	if n < minContextLimit {
		return 0, fmt.Errorf("%s 太小（至少 %s）；想设 256k 请写 /context 256k", s, fmtWindow(minContextLimit))
	}
	if n > 1e9 {
		return 0, fmt.Errorf("%s 太大", s)
	}
	return int(n), nil
}

// fmtWindow 把窗口写成 256k、1M 这样的短写法；不是整千、整百万的数原样写出，免得 1048576 显示成 1M 看不出差别。
func fmtWindow(n int) string {
	switch {
	case n >= 1_000_000 && n%1_000_000 == 0:
		return strconv.Itoa(n/1_000_000) + "M"
	case n >= 1000 && n%1000 == 0:
		return strconv.Itoa(n/1000) + "k"
	}
	return strconv.Itoa(n)
}

// loadContextLimit 取出 settings.jsonc 里的全局上限。太小的值多半是手误，提示后当作没设，不挡住启动。
func loadContextLimit(saved int) (int, []string) {
	if saved != 0 && saved < minContextLimit {
		return 0, []string{fmt.Sprintf("settings.jsonc 的 contextLimit 是 %d，小于 %d，已忽略", saved, minContextLimit)}
	}
	return saved, nil
}

// contextWindow 返回 sel 实际使用的上下文窗口：models.jsonc 手写、models.dev 补全或默认值，
// 再受 /context 设置的全局上限约束（只会调小，不会调大）。子代理在工具 goroutine 里装配时也会读，所以加锁。
func (a *app) contextWindow(sel config.Selection) int {
	a.mu.Lock()
	limit := a.contextLimit
	a.mu.Unlock()
	if w := sel.Model.ContextWindow; limit <= 0 || (w > 0 && w <= limit) {
		return w
	}
	return limit
}

// contextStore 把 app 适配成 tui.ContextWindows。
type contextStore struct{ a *app }

func (s contextStore) Current() int { return s.a.contextWindow(s.a.sel) }

func (s contextStore) limit() int {
	s.a.mu.Lock()
	defer s.a.mu.Unlock()
	return s.a.contextLimit
}

// effective 说明当前模型在上限之下实际用多少。
func (s contextStore) effective() string {
	sel := s.a.sel
	base, cur := sel.Model.ContextWindow, s.Current()
	if cur == base {
		return fmt.Sprintf("当前模型 %s 按自己的 %s", sel.Ref(), fmtWindow(base))
	}
	return fmt.Sprintf("当前模型 %s 原值 %s，实际按 %s", sel.Ref(), fmtWindow(base), fmtWindow(cur))
}

func (s contextStore) Describe() string {
	head := "全局上下文上限：未设置，各模型按自己的窗口（models.jsonc / models.dev / 默认值）；" + s.effective() + "。"
	if n := s.limit(); n > 0 {
		head = fmt.Sprintf("全局上下文上限：%s，对所有模型生效，窗口比它大的按它算；%s。", fmtWindow(n), s.effective())
	}
	return head + "\n用 /context 256k、/context 1m 或 /context 1048576 设置，/context off 取消；" +
		"只影响自动压缩的时机和状态栏的占用比例，服务端实际能接受多长不受影响。"
}

func (s contextStore) Choices() []tui.ContextChoice {
	limit := s.limit()
	var out []tui.ContextChoice
	for _, p := range contextPresets {
		n, _ := parseContextLimit(p)
		out = append(out, tui.ContextChoice{Value: p, Detail: strconv.Itoa(n) + " tokens", Current: n == limit})
	}
	if limit > 0 {
		out = append(out, tui.ContextChoice{Value: "off", Detail: "取消上限，各模型按自己的窗口"})
	}
	return out
}

// Set 设置全局上限并记进 settings.jsonc。只改 agent 的窗口，不重建 agent，所以生成中也可以调。
func (s contextStore) Set(arg string) (string, error) {
	a := s.a
	if a.ag == nil {
		return "", fmt.Errorf("当前没有可用的 agent")
	}
	n := 0 // 0 表示不设上限
	if strings.ToLower(strings.TrimSpace(arg)) != "off" {
		var err error
		if n, err = parseContextLimit(arg); err != nil {
			return "", err
		}
	}
	prev := s.limit()
	switch {
	case n == prev && n == 0:
		return "没有设置全局上下文上限；" + s.effective() + "。", nil
	case n == prev:
		return "全局上下文上限已经是 " + fmtWindow(n) + "。", nil
	}

	old := s.Current()
	a.mu.Lock()
	a.contextLimit = n
	a.mu.Unlock()
	cur := s.Current()
	a.info.ContextWindow = cur
	a.ag.SetContextWindow(cur)
	a.log.Info("context limit changed", "from", prev, "to", n, "model", a.sel.Ref(), "window", cur)
	// 和 /model、/effort 一样，写不进去只记日志：本次照样生效。
	if err := config.SaveContextLimit(config.SettingsPath(a.dataDir), n); err != nil {
		a.log.Warn("保存全局上下文上限失败", "error", err.Error())
	}

	notice := "已取消全局上下文上限"
	if n > 0 {
		notice = "全局上下文上限：" + fmtWindow(n) + "（对所有模型生效，已记进 settings.jsonc）"
	}
	notice += "；" + s.effective() + "，下一次请求生效。"
	if cur < old {
		notice += "\n当前对话超出新窗口的压缩线时，下一次请求前会先自动压缩。"
	}
	return notice, nil
}

var _ tui.ContextWindows = contextStore{}
