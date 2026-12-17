// Package event 定义内核与各 surface（TUI / CLI / RPC）共用的事件协议。
//
// 本包不依赖任何其他内部包：surface 只通过 Event 观察内核，
// 会话落盘也是订阅同一条事件流，不另开通道。
package event

import (
	"encoding/json"
	"time"
)

// Kind 是事件的稳定标识，供序列化和日志使用。
type Kind string

const (
	KindTurnStarted        Kind = "turn.started"
	KindUserQueued         Kind = "user.queued"
	KindMessageDelta       Kind = "message.delta"
	KindReasoningDelta     Kind = "reasoning.delta"
	KindMessageCompleted   Kind = "message.completed"
	KindToolRequested      Kind = "tool.requested"
	KindToolFinished       Kind = "tool.finished"
	KindUsage              Kind = "usage"
	KindRetrying           Kind = "retrying"
	KindCompacted          Kind = "compacted"
	KindTurnFinished       Kind = "turn.finished"
	KindInterrupted        Kind = "interrupted"
	KindError              Kind = "error"
	KindSubagent           Kind = "subagent"
	KindBackgroundFinished Kind = "background.finished"
)

// 一轮（turn）结束的原因。
const (
	ReasonStop      = "stop"      // 模型给出最终答案
	ReasonCancelled = "cancelled" // 用户取消
	ReasonError     = "error"     // 出错，前面一定有一条 Error 事件
	ReasonMaxSteps  = "max_steps" // 超过最大工具调用轮数
	ReasonLength    = "length"    // 模型输出被长度上限截断
)

// Event 是内核发出的所有事件的公共接口。
type Event interface {
	Kind() Kind
}

// ToolCall 是模型请求的一次工具调用。Arguments 是原始 JSON 字符串。
type ToolCall struct {
	ID        string
	Name      string
	Arguments string
}

// TurnStarted 在用户提交一条输入后发出，每轮必有且仅有一次。
// Images 是本轮携带的图片；Data 是 base64 原始数据，会话记录器会把它落盘并清空，转发给 surface 的副本不含 Data。
type TurnStarted struct {
	Prompt string
	Images []ImageInfo
	PlanID string
}

// UserQueued 在一轮进行中把用户排队的输入（agent.Input.Queued 取走的）接进历史时发出，
// 紧跟在一批工具的 ToolFinished 之后、下一次模型调用之前。它属于当前这一轮，不开始新的一轮；
// 字段含义与 TurnStarted 相同，Images 的落盘规则也一样。
type UserQueued struct {
	Prompt string
	Images []ImageInfo
}

// ImageInfo 描述一张随输入提交的图片。Name 只是给用户看的文件名，不参与落盘路径；
// Path 由会话记录器在落盘后回填（相对会话文件的路径），未落盘的图片为空。
type ImageInfo struct {
	Name      string
	MediaType string
	Bytes     int
	Data      string // base64；记录器落盘后清空，避免事件流里重复携带大块内容
	Path      string
	// Source 是图片在消息文本里对应的原始片段，surface 用它把路径显示成 [文件名]。
	Source string
}

// MessageDelta 是 assistant 文本的流式增量。
type MessageDelta struct {
	Text string
}

// ReasoningDelta 是模型思维链的流式增量（DeepSeek 等思考模式模型的 reasoning_content）。
// 只用于展示；完整内容在 MessageCompleted.Reasoning 里。
type ReasoningDelta struct {
	Text string
}

// MessageCompleted 在一次模型调用结束后发出，携带完整的 assistant 消息。
// 会话记录只保存它，不保存 MessageDelta / ReasoningDelta。
type MessageCompleted struct {
	Content    string
	Reasoning  string
	ToolCalls  []ToolCall
	StopReason string
	// ReasoningTokensEst 是内核对 Reasoning 的 token 估算，供界面在服务端没报告思维链 token
	// （Usage.ReasoningTokens 为 0）时显示。由 Reasoning 算出，不落盘；会话恢复时重新计算。
	ReasoningTokensEst int
	// Native 是协议原始内容（如带签名的 Anthropic 思考块），会话记录原样落盘，恢复后同一模型继续回传。
	// 界面不需要它。
	Native *Native
}

// Native 是 provider 返回的原始 assistant 内容，供同一协议、同一模型在后续请求里原样回传。
//
// 有的协议要求思考块连同签名逐字节回传（Anthropic 开启思考后，带 tool_use 的 assistant 消息
// 必须带着原始 thinking block），内部消息模型表达不了这些细节，就整段保存下来。
// 内核只负责保存、落盘和在换模型时丢弃，不解析 Data。
type Native struct {
	Protocol string          `json:"protocol"` // 产生它的协议，如 anthropic-messages
	Model    string          `json:"model"`    // 产生它的模型；换了模型就不能再回传
	Data     json.RawMessage `json:"data"`     // 该协议的原始内容
}

// Usable 报告这段原始内容能否在 protocol/model 的请求里回传。
func (n *Native) Usable(protocol, model string) bool {
	return n != nil && len(n.Data) > 0 && n.Protocol == protocol && n.Model == model
}

// ToolRequested 在工具开始执行前发出。
type ToolRequested struct {
	Call ToolCall
}

// ToolFinished 在工具执行结束后发出，Stdout/Stderr 是未经预览截断的完整内容
// （但已受工具自身 50KB 上限约束）。
type ToolFinished struct {
	// EffectiveArguments 只在 Hook 改写时保存；原始调用和厂商签名不得跟着修改。
	EffectiveArguments string

	ID        string
	Name      string
	Command   string
	Stdout    string
	Stderr    string
	ExitCode  int
	Truncated bool
	TimedOut  bool
	Cancelled bool
	Duration  time.Duration
	// Content 是回给模型的完整文本（含命令、退出码、stdout/stderr 的格式化结果，或失败说明）。
	// 会话记录保存它，恢复会话时原样还原，模型看到的就和当初一模一样。
	Content string
	// Err 非空表示工具没能产出正常结果（参数无效、进程起不来等）。
	Err string
	// Images 是结果里附带、已交给模型的图片。和 TurnStarted 一样，会话记录器把 Data 落盘后回填 Path，
	// 转发给 surface 的副本仍带 Data；恢复会话重放出的事件不带 Data。
	Images []ImageInfo
	// Background 为 true 表示这次调用转入了后台：Content 只是回给模型的占位说明，其余结果字段为空，
	// 真正的结果之后由同一 ID 的 BackgroundFinished 带来。
	Background bool
	// TokensEst 是内核对 Content 的 token 估算（agent.EstimateTokens），即这次结果交给模型、占进上下文的大致长度；
	// 不含图片。和 MessageCompleted.ReasoningTokensEst 一样不落盘，恢复会话时重新计算。
	TokensEst int
	// Change 是文件工具（edit、write）这次对文件做的改动，只给界面展示，不发给模型；其他工具与失败的调用为 nil。
	Change *FileChange
}

// FileChange 描述一次对单个文件的改动：增删行数与改动片段（带少量上下文的行级 diff）。
// JSON 标签是会话文件里 tool 记录 change 字段的格式（docs/session-format.md）。
type FileChange struct {
	Path    string     `json:"path"`              // 绝对路径
	Created bool       `json:"created,omitempty"` // 文件原来不存在，这次新建
	Added   int        `json:"added"`             // 新增的行数
	Removed int        `json:"removed"`           // 删掉的行数
	Hunks   []DiffHunk `json:"hunks,omitempty"`
	// Truncated 表示改动太多，Hunks 只保留了前一部分（Added、Removed 仍是全部的数目）。
	Truncated bool `json:"truncated,omitempty"`
}

// DiffHunk 是一段连续的改动及其上下文。Lines 每行第一个字符是 '+'（新增）、'-'（删除）或 ' '（上下文），
// 后面是该行内容（不含换行符）；OldStart、NewStart 是这段第一行在原文、新文里的行号（1 起始）。
type DiffHunk struct {
	OldStart int      `json:"old_start"`
	NewStart int      `json:"new_start"`
	Lines    []string `json:"lines"`
}

// BackgroundFinished 在一个转入后台的工具调用结束、结果送进历史时发出，与 ToolFinished(Background) 用 ID 配对。
//
// 轮内任务的送达时机有三种：一批工具的 ToolFinished 全部发完之后（排在同一时刻的 UserQueued 之前）；
// 模型给出最终答案、内核等待后台任务的时候；一轮因取消、出错或超过步数而结束、后台任务被终止的时候
// （排在 Interrupted / Error 之前）。交互会话的后台子代理还可以在后续轮次或两轮之间送达。
type BackgroundFinished struct {
	// Result 是这次调用真正的结果，字段含义与 ToolFinished 相同；Background 为 false，不带图片。
	Result ToolFinished
	// Message 是作为一条用户消息写进历史的完整文本（说明头 + Result.Content）。
	// 会话记录保存它，恢复会话时原样还原。
	Message string
}

func (BackgroundFinished) Kind() Kind { return KindBackgroundFinished }

// Usage 是一次模型调用的 token 用量。它紧跟在同一次调用的 MessageCompleted 之后发出。
type Usage struct {
	InputTokens  int // 含命中缓存和写入缓存的部分
	OutputTokens int
	TotalTokens  int
	// ReasoningTokens 是 OutputTokens 里用于思维链的部分；provider 不报告时为 0。
	ReasoningTokens int
	// CacheReadTokens 是 InputTokens 里命中缓存的部分，CacheWriteTokens 是写入缓存的部分；provider 不报告时为 0。
	CacheReadTokens  int
	CacheWriteTokens int
	// ContextTokens 是内核认定的这次请求的输入 token，也就是判断要不要压缩时用的上下文占用：
	// 服务端用量可信时等于 InputTokens，明显不是单次请求的用量（如网关报整轮累计）时是内核的估算。
	// 界面显示上下文占用应当用它；旧会话的记录没有这个字段，为 0 时退回 InputTokens。
	ContextTokens int
}

// Retrying 在一次模型调用失败、即将退避重试前发出。只有在这次调用还没有向界面输出任何内容时才会重试，
// 所以不会出现半截答案被重复输出的情况。
type Retrying struct {
	Attempt int           // 第几次重试，从 1 开始
	Max     int           // 最多重试几次
	Delay   time.Duration // 等多久再试
	Reason  string        // 失败原因（首行）
}

// Compacted 在上下文被压缩后发出。压缩有两种：裁剪旧的工具输出（prune），
// 或把更早的对话总结成一段摘要（summary）。压缩从不静默发生，历史被改动就一定有这个事件。
type Compacted struct {
	Mode         string // CompactPrune 或 CompactSummary
	TokensBefore int    // 估算值
	TokensAfter  int    // 估算值
	Dropped      int    // summary：被摘要替代的消息条数；prune：被裁剪的工具输出条数（重放时从最旧的开始裁同样多条）
	Summary      string // summary：压缩后的完整摘要文本（会话记录保存它，恢复时用）
	Err          string // 非空表示摘要失败，历史未改动，本轮照常继续
	// Manual 为 true 表示由用户主动触发（/compact），而不是接近窗口时自动压缩。
	// 手动压缩发生在两轮之间，把全部历史（或最近一轮之前的部分）换成摘要；界面据此换一套措辞。
	Manual bool
	// PruneVersion 是 prune 用的裁剪策略版本（agent.PruneVersion），会话恢复时按它重放；0 表示旧会话的版本 1。
	PruneVersion int
	// SplitTurn 为 true 表示 summary 的切点在一轮中间：被摘要的部分含这一轮的前半段，
	// 留下的历史前面补了该部分最后一条用户消息的副本（重放用 agent.CutHistory 得到同样的结果）。
	SplitTurn bool
}

// 压缩的种类。
const (
	CompactPrune   = "prune"
	CompactSummary = "summary"
)

// TurnFinished 在一轮结束时发出，每轮必有且仅有一次，是 surface 判断“这一轮结束了”的唯一依据。
type TurnFinished struct {
	Reason string
}

// Interrupted 在一轮被取消或中途失败、但已经收到部分输出时发出。
//
// 这轮不会作废：已经收到的正文连同中断原因会作为一条 assistant 消息留在历史里，
// 下一次请求模型就知道自己说到一半被打断了。会话记录保存它，恢复时还原成同样的消息。
// 它之后一定跟着 TurnFinished，Reason 为 cancelled 或 error。
type Interrupted struct {
	// Reason 是 event.ReasonCancelled 或 event.ReasonError。
	Reason string
	// Content 是写进历史的完整文本：已经收到的正文 + 一句中断说明。
	Content   string
	Reasoning string // 已经收到的思维链
	// Partial 为 true 表示中断前已经向界面输出过正文，界面不必再显示 Content。
	Partial bool
}

func (Interrupted) Kind() Kind { return KindInterrupted }

// Subagent 包着 agent 工具启动的子代理发出的一个事件。前台调用时它在这次调用的 ToolRequested 与 ToolFinished 之间到达；
// 转入后台的调用则在 ToolFinished(Background) 与 BackgroundFinished 之间到达，可能夹在主代理的流式增量或别的工具事件中间。
//
// 子代理有自己的一整轮（turn.started … turn.finished），这些事件原样放在 Event 里；
// 流式增量（message.delta / reasoning.delta）不转发。surface 用 CallID 把它挂到对应的工具卡片上，
// 内层的 Usage 要计入花费，但不是主对话的上下文占用。会话记录只保存内层的 Usage（subagent_usage），
// 子代理的完整过程另存一个文件（见 docs/session-format.md）。
type Subagent struct {
	Model  string // provider/model
	Price  *Price // 派出时的单价快照；旧记录没有此字段
	CallID string // 启动它的 agent 工具调用的 ID
	Agent  string // 子代理类型名，如 explore
	Event  Event
}

// Price 是每百万 token 的美元单价。未知价格与零缓存价不能混用。
type Price struct {
	Input      float64 `json:"input"`
	Output     float64 `json:"output"`
	CacheRead  float64 `json:"cacheRead"`
	CacheWrite float64 `json:"cacheWrite"`
	Known      bool    `json:"known"`
}

func (Subagent) Kind() Kind { return KindSubagent }

// Error 描述一次失败。它之后一定跟着 TurnFinished，Reason 为 ReasonError 或 ReasonMaxSteps。
type Error struct {
	Message   string
	Retryable bool
}

func (TurnStarted) Kind() Kind      { return KindTurnStarted }
func (UserQueued) Kind() Kind       { return KindUserQueued }
func (MessageDelta) Kind() Kind     { return KindMessageDelta }
func (ReasoningDelta) Kind() Kind   { return KindReasoningDelta }
func (MessageCompleted) Kind() Kind { return KindMessageCompleted }
func (ToolRequested) Kind() Kind    { return KindToolRequested }
func (ToolFinished) Kind() Kind     { return KindToolFinished }
func (Usage) Kind() Kind            { return KindUsage }
func (Retrying) Kind() Kind         { return KindRetrying }
func (Compacted) Kind() Kind        { return KindCompacted }
func (TurnFinished) Kind() Kind     { return KindTurnFinished }
func (Error) Kind() Kind            { return KindError }
