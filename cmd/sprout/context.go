package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/shumengya/sprout/internal/agent/config"
	"github.com/shumengya/sprout/internal/tui"
)

// minContextWindow 是 /context 接受的最小窗口。再小的话压缩预算只剩几百 token，每一步都在压缩；
// 这种值多半是把 /context 256k 打成了 /context 256。
const minContextWindow = 4000

// contextPresets 是 /context 参数补全里列出的常用大小。
var contextPresets = []string{"128k", "200k", "256k", "400k", "500k", "512k", "1m", "2m"}

// parseContextWindow 解析 256k、1m、1.5m、1048576 这类写法。
// k、m 按 1000 进位，与各家标称的 200K、1M 一致；要 2 的幂就直接写数字（如 1048576）。
func parseContextWindow(s string) (int, error) {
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
		return 0, fmt.Errorf("看不懂 %q，请写成 256k、1m 或 token 数（如 1048576）", s)
	}
	n := f * unit
	if n < minContextWindow {
		return 0, fmt.Errorf("%s 太小（至少 %s）；想设 256k 请写 /context 256k", s, fmtWindow(minContextWindow))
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

// loadWindows 取出 settings.jsonc 里按模型手动指定的窗口。太小的值多半是手误，提示后忽略，不挡住启动。
func loadWindows(saved map[string]int) (map[string]int, []string) {
	out := make(map[string]int, len(saved))
	var problems []string
	refs := make([]string, 0, len(saved))
	for ref := range saved {
		refs = append(refs, ref)
	}
	slices.Sort(refs)
	for _, ref := range refs {
		if n := saved[ref]; n < minContextWindow {
			problems = append(problems, fmt.Sprintf("settings.jsonc 里 %s 的 contextWindow 是 %d，小于 %d，已忽略", ref, n, minContextWindow))
		} else {
			out[ref] = n
		}
	}
	return out, problems
}

// contextWindow 返回 sel 实际使用的上下文窗口：/context 手动指定的优先，
// 否则是 models.jsonc 手写、models.dev 补全或默认值。子代理在工具 goroutine 里装配时也会读，所以加锁。
func (a *app) contextWindow(sel config.Selection) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	if n, ok := a.windows[sel.Ref()]; ok {
		return n
	}
	return sel.Model.ContextWindow
}

// contextStore 把 app 适配成 tui.ContextWindows。
type contextStore struct{ a *app }

func (s contextStore) Current() int { return s.a.contextWindow(s.a.sel) }

// override 返回当前模型手动指定的窗口；没有指定时 ok 为 false。
func (s contextStore) override() (n int, ok bool) {
	a := s.a
	a.mu.Lock()
	defer a.mu.Unlock()
	n, ok = a.windows[a.sel.Ref()]
	return n, ok
}

func (s contextStore) Describe() string {
	sel := s.a.sel
	base := fmtWindow(sel.Model.ContextWindow)
	head := fmt.Sprintf("%s 的上下文窗口：%s（models.jsonc / models.dev 的值）", sel.Ref(), base)
	if n, ok := s.override(); ok {
		head = fmt.Sprintf("%s 的上下文窗口：%s（/context 设置，原值 %s）", sel.Ref(), fmtWindow(n), base)
	}
	return head + "\n用 /context 256k、/context 1m 或 /context 1048576 修改，/context reset 恢复原值；" +
		"只影响自动压缩的时机和状态栏的占用比例，服务端实际能接受多长不受影响。"
}

func (s contextStore) Choices() []tui.ContextChoice {
	cur := s.Current()
	var out []tui.ContextChoice
	for _, p := range contextPresets {
		n, _ := parseContextWindow(p)
		out = append(out, tui.ContextChoice{Value: p, Detail: strconv.Itoa(n) + " tokens", Current: n == cur})
	}
	if _, ok := s.override(); ok {
		out = append(out, tui.ContextChoice{Value: "reset", Detail: "恢复原值 " + fmtWindow(s.a.sel.Model.ContextWindow)})
	}
	return out
}

// Set 设置当前模型的窗口并记进 settings.jsonc。只改 agent 的窗口，不重建 agent，所以生成中也可以调。
func (s contextStore) Set(arg string) (string, error) {
	a := s.a
	if a.ag == nil {
		return "", fmt.Errorf("当前没有可用的 agent")
	}
	ref, base := a.sel.Ref(), a.sel.Model.ContextWindow
	old := s.Current()
	prev, had := s.override()
	n := 0 // 0 表示删掉手动指定的值
	if strings.ToLower(strings.TrimSpace(arg)) != "reset" {
		var err error
		if n, err = parseContextWindow(arg); err != nil {
			return "", err
		}
	}
	switch {
	case n == 0 && !had:
		return fmt.Sprintf("%s 没有手动设置过上下文窗口，当前就是原值 %s。", ref, fmtWindow(base)), nil
	case had && n == prev:
		return "上下文窗口已经是 " + fmtWindow(n) + "。", nil
	}
	want := n
	if n == 0 {
		want = base
	}

	a.mu.Lock()
	if n == 0 {
		delete(a.windows, ref)
	} else {
		a.windows[ref] = n
	}
	a.mu.Unlock()
	a.info.ContextWindow = want
	a.ag.SetContextWindow(want)
	a.log.Info("context window changed", "model", ref, "from", old, "to", want, "override", n != 0)
	// 和 /model、/effort 一样，写不进去只记日志：本次照样生效。
	if err := config.SaveContextWindow(config.SettingsPath(a.dataDir), ref, n); err != nil {
		a.log.Warn("保存上下文窗口失败", "error", err.Error())
	}

	if n == 0 {
		return fmt.Sprintf("上下文窗口：%s → %s（恢复原值），下一次请求生效。", fmtWindow(old), fmtWindow(want)), nil
	}
	notice := fmt.Sprintf("上下文窗口：%s → %s，下一次请求生效；已记进 settings.jsonc，之后 %s 都用这个值。", fmtWindow(old), fmtWindow(want), ref)
	if want < old {
		notice += "\n当前对话超出新窗口的压缩线时，下一次请求前会先自动压缩。"
	}
	return notice, nil
}

var _ tui.ContextWindows = contextStore{}
