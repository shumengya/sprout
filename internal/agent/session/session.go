// Package session 把内核事件流落盘成 JSONL 会话记录。
//
// 目录结构：<sessionsDir>/--<工作目录 slug>--/<时间戳>_<id>.jsonl，同目录放 meta.json 索引。
// 记录器本身是一个 event.Sink，与 surface 订阅同一条事件流。
package session

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/shumengya/sprout/internal/agent"
	"github.com/shumengya/sprout/internal/agent/event"
)

// Info 是会话的静态信息。
type Info struct {
	Provider string
	Model    string
	Cwd      string
	Tools    []string
	Version  string
	// Agent 只在子代理的记录里有值：子代理类型名。
	Agent string
}

// Slug 把工作目录转成目录名：去掉开头的分隔符，把 / \ : 替换成 -，前后加 --。
// 例如 D:\SmyProjects\sprout → --D--SmyProjects-sprout--，/home/a/b → --home-a-b--。
func Slug(cwd string) string {
	s := strings.TrimLeft(cwd, `/\`)
	s = strings.NewReplacer("/", "-", `\`, "-", ":", "-").Replace(s)
	return "--" + s + "--"
}

// Recorder 把事件写成 JSONL。文件在第一个需要落盘的事件到来时才创建，
// 启动后什么都没做就退出的会话不会留下空文件。写入失败只记日志，不影响 agent 运行。
type Recorder struct {
	dir  string
	info Info
	log  *slog.Logger
	now  func() time.Time

	mu        sync.Mutex
	f         *os.File
	path      string
	pendingID string
	failed    bool // 已经失败过：不再重试，也不再重复刷日志
	err       error
	closed    bool
	// fixed 非空表示这是子代理的记录器：文件就建在这个路径，不进 meta.json 索引。
	fixed string
}

// NewRecorder 创建记录器。sessionsDir 是 <dataDir>/sessions。
func NewRecorder(sessionsDir string, info Info, log *slog.Logger) *Recorder {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Recorder{dir: sessionsDir, info: info, log: log, now: time.Now}
}

// NewChildRecorder 创建子代理的记录器，文件建在 path（通常是 ChildPath 的结果）。
// 格式与普通会话相同，可以用 Load 读出来；它不登记进 meta.json，所以不会出现在会话列表里。
func NewChildRecorder(path string, info Info, log *slog.Logger) *Recorder {
	r := NewRecorder(filepath.Dir(path), info, log)
	r.fixed = path
	return r
}

// ChildPath 是会话 parent 里、由 tool call callID 派出的子代理的记录路径：
// <会话名>.agents/<callID>.jsonl。和 .images 一样跟着会话文件走，删除会话时一起删。
func ChildPath(parent, callID string) string {
	return filepath.Join(strings.TrimSuffix(parent, ".jsonl")+".agents", callFileName(callID)+".jsonl")
}

// OutputPath 是会话 parent 里 callID 这次调用保存完整输出的路径前缀：<会话名>.outputs/<callID>，
// 工具自己加扩展名。只有输出超过上限被截断时才会真的写文件；跟着会话文件走，删除、归档时一起处理。
// parent 为空（会话还没落盘）时返回空，表示不保存。
func OutputPath(parent, callID string) string {
	if parent == "" {
		return ""
	}
	return filepath.Join(strings.TrimSuffix(parent, ".jsonl")+".outputs", callFileName(callID))
}

// callFileName 把 call id 转成文件名。call id 由服务端生成，只保留字母、数字、- 和 _，其余换成 _。
func callFileName(callID string) string {
	name := strings.Map(func(r rune) rune {
		if r < 0x80 && (r == '-' || r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
			return r
		}
		return '_'
	}, callID)
	if name == "" {
		name = newID()
	}
	return name
}

// HookIdentity 允许在检查首条用户消息前取得会话标识，不提前创建空文件。
func (r *Recorder) HookIdentity() (string, string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.path != "" {
		_, id, _ := strings.Cut(strings.TrimSuffix(filepath.Base(r.path), ".jsonl"), "_")
		return id, r.path
	}
	if r.pendingID == "" {
		r.pendingID = newID()
	}
	return r.pendingID, ""
}

// Path 返回会话文件路径；尚未创建时为空。
func (r *Recorder) Path() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.path
}

// Err 返回第一个写入错误。
func (r *Recorder) Err() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.err
}

// Attach 让记录器改为向已有的会话文件追加，用于恢复会话：恢复后的对话和原来的在同一个文件里。
// 先关掉当前打开的文件（如果有），再以追加方式打开目标，并写一条 resume 记录标明这次续接。
// 调用方必须保证此时没有 Run 在进行。
func (r *Recorder) Attach(path string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.f != nil {
		r.f.Close()
		r.f = nil
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("打开会话文件失败: %w", err)
	}
	r.f, r.path, r.failed, r.err, r.closed = f, f.Name(), false, nil, false
	r.write(resumeRec{header{Type: "resume", Time: r.now()}, r.info.Provider, r.info.Model, r.info.Tools})
	return nil
}

// Reset 结束当前会话文件，之后的事件写进一个新会话；新文件和 Recorder 刚创建时一样，等第一条记录到来才创建。
// info 换成调用方给的值：中途切换过模型时，新会话的头记录要写当前模型，而不是启动时的。
// 调用方必须保证此时没有 Run 在进行。
func (r *Recorder) Reset(info Info) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.f != nil {
		r.f.Close()
	}
	r.pendingID = ""
	r.f, r.path, r.failed, r.err, r.closed, r.info = nil, "", false, nil, false, info
}

// Branch 写一条 branch 记录，把会话的当前位置移到第 turn 轮之后（0 是会话开头），之后的对话成为新的分支。
// 写不进去时返回错误：此时调用方不能换掉 agent 的历史，否则文件和运行时会对不上。
// turn 的取值由调用方先用 LoadAt 校验。调用方必须保证此时没有 Run 在进行。
func (r *Recorder) Branch(turn int) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	switch {
	case r.f == nil || r.closed:
		return errors.New("当前会话还没有任何内容")
	case r.failed:
		return fmt.Errorf("会话记录已停止: %w", r.err)
	}
	r.write(branchRec{header{Type: "branch", Time: r.now()}, turn})
	if r.failed {
		return r.err
	}
	return nil
}

// NoteModelChange 在会话中途切换模型时写一条 resume 记录，标明切换后的模型；仅供审计，恢复重放时忽略。
// 记录器自己的 info 也跟着换：还没落盘时切换，之后创建文件的 session 头要写实际对话用的模型；
// 之后 Attach 写的 resume 记录同理。调用方必须保证此时没有 Run 在进行。
func (r *Recorder) NoteModelChange(provider, model string, tools []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.info.Provider, r.info.Model, r.info.Tools = provider, model, tools
	if r.failed || r.closed {
		return
	}
	if r.f == nil { // 还没有任何内容落盘：模型切换本身不值得创建会话文件
		return
	}
	r.write(resumeRec{header{Type: "resume", Time: r.now()}, provider, model, tools})
}

// Emit 实现 event.Sink。
func (r *Recorder) Emit(e event.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.failed || r.closed {
		return
	}
	switch ev := e.(type) {
	case event.TurnStarted:
		if len(ev.Images) > 0 {
			if r.f == nil && !r.open() {
				return
			}
			ev.Images = r.storeImages(ev.Images)
			if r.failed {
				// 图片没写成功：这一轮的用户记录也不能写，否则重放时历史与运行时不一致。
				return
			}
			e = ev
		}
	case event.UserQueued:
		// 与 TurnStarted 相同：图片先落盘，写不成就连这条用户记录也不写。
		if len(ev.Images) > 0 {
			if r.f == nil && !r.open() {
				return
			}
			ev.Images = r.storeImages(ev.Images)
			if r.failed {
				return
			}
			e = ev
		}
	case event.ToolFinished:
		if len(ev.Images) > 0 {
			if r.f == nil && !r.open() {
				return
			}
			ev.Images = r.storeImages(ev.Images)
			if r.failed {
				return
			}
			e = ev
		}
	}
	rec, ok := toRecord(e, r.now())
	if !ok {
		return
	}
	if r.f == nil && !r.open() {
		return
	}
	r.write(rec)
}

// storeImages 把图片（用户输入或工具结果里的）写成会话目录旁边的文件，返回回填了相对路径、清空了 base64 的副本。
// 存放位置是 <会话目录>/<会话名>.images/，和 JSONL 放在一起，整个目录搬走也能恢复。
// 文件名取自内容哈希，同一张图重复发只会存一份。调用方持有 mu。
func (r *Recorder) storeImages(imgs []event.ImageInfo) []event.ImageInfo {
	base := strings.TrimSuffix(r.path, ".jsonl")
	dir := base + ".images"
	// 事件按值分发给多个 sink，但 Images 的底层数组是共享的：TUI 可能正在另一个 goroutine 读它。
	// 先复制一份再改，否则清空 Data 会和 surface 产生数据竞争。
	imgs = append([]event.ImageInfo(nil), imgs...)
	for i := range imgs {
		img := &imgs[i]
		raw, err := base64.StdEncoding.DecodeString(img.Data)
		if err != nil {
			r.fail(fmt.Errorf("解码图片失败: %w", err))
			return imgs
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			r.fail(fmt.Errorf("创建图片目录失败: %w", err))
			return imgs
		}
		sum := sha256.Sum256(raw)
		name := hex.EncodeToString(sum[:8]) + agent.ImageExt(img.MediaType)
		if err := os.WriteFile(filepath.Join(dir, name), raw, 0o600); err != nil {
			r.fail(fmt.Errorf("写入图片失败: %w", err))
			return imgs
		}
		img.Path = filepath.ToSlash(filepath.Join(filepath.Base(dir), name))
		img.Bytes = len(raw)
		img.Data = ""
	}
	return imgs
}

// Close 关闭会话文件，可重复调用。
func (r *Recorder) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
	if r.f == nil {
		return nil
	}
	err := r.f.Close()
	r.f = nil
	return err
}

func (r *Recorder) fail(err error) {
	r.failed, r.err = true, err
	r.log.Error("session recording disabled", "error", err.Error())
}

// open 创建会话文件并写入 session 头记录。调用方持有 mu。
func (r *Recorder) open() bool {
	if r.fixed != "" {
		return r.openFixed()
	}
	id := r.pendingID
	if id == "" {
		id = newID()
	}
	started := r.now()
	file := fmt.Sprintf("%s_%s.jsonl", started.Format("20060102-150405"), id)

	groupDir := filepath.Join(r.dir, Slug(r.info.Cwd))
	if err := os.MkdirAll(groupDir, 0o755); err != nil {
		r.fail(fmt.Errorf("创建会话目录失败: %w", err))
		return false
	}
	// 会话里会有命令输出，可能含敏感内容，仅所有者可读写。
	f, err := os.OpenFile(filepath.Join(groupDir, file), os.O_WRONLY|os.O_CREATE|os.O_EXCL|os.O_APPEND, 0o600)
	if err != nil {
		r.fail(fmt.Errorf("创建会话文件失败: %w", err))
		return false
	}
	r.f, r.path = f, f.Name()

	r.write(sessionRec{
		header: header{Type: "session", Time: started}, ID: id, Cwd: r.info.Cwd,
		Provider: r.info.Provider, Model: r.info.Model, Tools: r.info.Tools, Version: r.info.Version,
	})
	return !r.failed
}

// openFixed 在 r.fixed 创建子代理的记录文件。已存在时不覆盖（O_EXCL），只停止记录。调用方持有 mu。
func (r *Recorder) openFixed() bool {
	if err := os.MkdirAll(filepath.Dir(r.fixed), 0o755); err != nil {
		r.fail(fmt.Errorf("创建子代理记录目录失败: %w", err))
		return false
	}
	f, err := os.OpenFile(r.fixed, os.O_WRONLY|os.O_CREATE|os.O_EXCL|os.O_APPEND, 0o600)
	if err != nil {
		r.fail(fmt.Errorf("创建子代理记录失败: %w", err))
		return false
	}
	r.f, r.path = f, f.Name()
	r.write(sessionRec{
		header: header{Type: "session", Time: r.now()}, ID: newID(), Cwd: r.info.Cwd,
		Provider: r.info.Provider, Model: r.info.Model, Tools: r.info.Tools, Version: r.info.Version,
		Agent: r.info.Agent,
	})
	return !r.failed
}

// newID 生成 8 位十六进制的会话 id。
func newID() string {
	var rnd [4]byte
	_, _ = rand.Read(rnd[:])
	return hex.EncodeToString(rnd[:])
}

// write 追加一行。一条记录一次 Write，避免崩溃时留下半行。调用方持有 mu。
func (r *Recorder) write(rec any) {
	b, err := json.Marshal(rec)
	if err != nil {
		r.fail(fmt.Errorf("编码会话记录失败: %w", err))
		return
	}
	if _, err := r.f.Write(append(b, '\n')); err != nil {
		r.fail(fmt.Errorf("写入会话文件失败: %w", err))
	}
}
