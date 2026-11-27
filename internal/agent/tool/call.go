package tool

import (
	"context"

	"github.com/shumengya/sprout/internal/agent/event"
)

// Call 是内核在执行一次工具调用时放进 ctx 的调用信息。
//
// agent 工具用 Emit 让子代理的进度在这次调用结束前就被界面看到（Run 只在结束时返回一个 Result）；
// 会截断输出的工具用 SavePath 把完整输出留在文件里，模型需要时再去读。
type Call struct {
	// ID 是这次 tool call 的 id，与 ToolRequested / ToolFinished 的 ID 相同。
	ID string
	// Emit 把一个事件交给内核，由内核在 agent 主 goroutine 里转发给 sink，所以并发调用也安全。
	// 只能在 Run 返回前调用：调用结束后内核不再接收。前台调用可能阻塞到主 goroutine 取走事件为止；
	// 转入后台的调用不阻塞，事件先排队，主 goroutine 在下一个空当转发。
	Emit func(event.Event)
	// SavePath 是输出超过上限被截断时保存完整输出的路径前缀（不含扩展名，工具自己加 .txt 等后缀），
	// 截断标记里要写出实际文件路径。为空表示不保存（没有会话记录，或不在内核里执行）。
	SavePath string
}

type callKey struct{}

// WithCall 把调用信息放进 ctx。由内核在执行工具前调用。
func WithCall(ctx context.Context, c Call) context.Context {
	return context.WithValue(ctx, callKey{}, c)
}

// CallFrom 取出调用信息。不在内核里执行（比如测试直接调 Run）时 ok 为 false，Emit 为 nil。
func CallFrom(ctx context.Context) (Call, bool) {
	c, ok := ctx.Value(callKey{}).(Call)
	return c, ok
}

// SavePathFrom 取出这次调用保存完整输出的路径前缀，没有时为空。
func SavePathFrom(ctx context.Context) string {
	c, _ := CallFrom(ctx)
	return c.SavePath
}
