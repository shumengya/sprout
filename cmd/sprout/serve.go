package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"time"

	"github.com/shumengya/sprout/internal/agent"
	"github.com/shumengya/sprout/internal/agent/event"
	"github.com/shumengya/sprout/internal/agent/platform"
	"github.com/shumengya/sprout/internal/agent/session"
	"github.com/shumengya/sprout/internal/cli"
	"github.com/shumengya/sprout/internal/rpc"
)

// rpcBackend 把 app 适配成 rpc.Backend。rpc.Server 保证除 Run 外的方法都在空闲时调用，
// 所以这里可以直接改 app.ag（applyMCP、newSession 都要求没有 Run 在进行）。
type rpcBackend struct {
	srv        *rpc.Server
	a          *app
	mcpApplied bool // 后台连接结束后接入过一次
}

func (b *rpcBackend) TriggerSkill(name, task string) (string, error) {
	return (skillStore{b.a}).Trigger(name, task)
}

func (b *rpcBackend) Info() rpc.Info {
	a := b.a
	tools := make([]string, 0, len(a.info.Tools))
	for _, t := range a.info.Tools {
		tools = append(tools, t.Name)
	}
	var names []string
	for _, sk := range a.activeSkills() {
		names = append(names, sk.Name)
	}
	return rpc.Info{
		Skills: names, Price: a.info.Price, ContextWindow: a.contextWindow(a.sel),
		Version: a.env.version, Model: a.sel.Ref(), Provider: a.sel.ProviderName,
		Cwd: a.cwd, DataDir: a.dataDir, Tools: tools, Vision: a.info.Vision, Effort: a.info.Effort,
		Available: a.ag != nil, Disabled: a.disabled,
		Notices: append(append([]string{}, a.notices...), a.info.Unavailable...),
	}
}

// Prepare 不等 MCP：和 TUI 一样，连好之前的提问先用内置工具，连好后的下一轮再接入。
func (b *rpcBackend) Prepare() []string {
	a := b.a
	apply := false
	if a.mcpReady != nil && !b.mcpApplied {
		select {
		case <-a.mcpReady:
			b.mcpApplied, apply = true, true
		default:
		}
	}
	select {
	case <-a.mcpChanged:
		apply = true
	default:
	}
	if !apply {
		return nil
	}
	_, notices := a.applyMCP()
	return notices
}

// Run 每次取当前的 agent：applyMCP 会替换 app.ag。
func (b *rpcBackend) Run(ctx context.Context, in agent.Input, sink event.Sink) error {
	return b.a.ag.Run(ctx, in, sink)
}

func (b *rpcBackend) NewSession(cwd string) error {
	old := b.a
	if cwd == "" || platform.SamePath(cwd, old.cwd) {
		return old.newSession()
	}
	cwd = filepath.Clean(cwd)
	if st, err := os.Stat(cwd); err != nil || !st.IsDir() {
		return fmt.Errorf("工作目录不存在或不可访问：%s", cwd)
	}
	// 不改变进程工作目录。新项目装配成功后再释放旧会话和项目连接。
	e := old.env
	e.cwd = cwd
	next, err := loadApp(old.dataDir, e, old.log, old)
	if err != nil {
		return err
	}
	if next.ag == nil {
		next.close()
		return fmt.Errorf("%s", next.disabled)
	}
	old.close()
	b.bind(next)
	if e.workspaceChanged != nil {
		e.workspaceChanged(cwd)
	}
	return nil
}

func (b *rpcBackend) ListSessions(all bool) ([]rpc.SessionInfo, error) {
	return (sessionStore{b.a}).List(all)
}

func (b *rpcBackend) ResumeSession(selector string) (rpc.Restored, error) {
	st, notice, err := b.a.resume(selector)
	if err != nil {
		return rpc.Restored{}, err
	}
	return rpc.Restored{ID: st.ID, Path: st.Path, Notice: notice, Turns: st.Turns, Events: st.Events}, nil
}

// CurrentSession 按会话文件重放当前会话。记录器只在第一次有内容时才建文件，还没落盘就是空会话。
func (b *rpcBackend) CurrentSession() (rpc.Restored, error) {
	a := b.a
	if a.rec == nil || a.rec.Path() == "" {
		return rpc.Restored{}, nil
	}
	st, err := session.Load(a.rec.Path())
	if err != nil {
		return rpc.Restored{}, err
	}
	var live []agent.SubagentInfo
	if a.tasks != nil {
		live = a.tasks.List()
	}
	st.ReconcileSubagents(live)
	return rpc.Restored{ID: st.ID, Path: st.Path, Turns: st.Turns, Events: st.Events}, nil
}

func (b *rpcBackend) SessionTree() (rpc.Tree, error) {
	t, err := b.a.sessionTree()
	if err != nil {
		return rpc.Tree{}, err
	}
	out := rpc.Tree{Current: t.Current, Nodes: make([]rpc.TreeNode, len(t.Nodes))}
	for i, n := range t.Nodes {
		out.Nodes[i] = rpc.TreeNode{Turn: n.Turn, Parent: n.Parent, Prompt: n.Prompt, Reply: n.Reply, Images: n.Images, Time: n.Time}
	}
	return out, nil
}

func (b *rpcBackend) NavigateSession(turn int) (rpc.Restored, error) {
	st, notice, err := b.a.navigate(turn)
	if err != nil {
		return rpc.Restored{}, err
	}
	return rpc.Restored{ID: st.ID, Path: st.Path, Notice: notice, Turns: st.Turns, Events: st.Events}, nil
}

func (b *rpcBackend) RenameSession(path, name string) error {
	return sessionStore{b.a}.Rename(path, name)
}

func (b *rpcBackend) DeleteSession(path string) error {
	return sessionStore{b.a}.Delete(path)
}

// Compact 同样每次取当前的 agent。
func (b *rpcBackend) Compact(ctx context.Context, opts agent.CompactOptions, sink event.Sink) error {
	return b.a.ag.Compact(ctx, opts, sink)
}

func (b *rpcBackend) ListModels() []rpc.ModelInfo {
	a := b.a
	sels := a.cfg.All()
	out := make([]rpc.ModelInfo, 0, len(sels))
	for _, sel := range sels {
		out = append(out, rpc.ModelInfo{
			Ref: sel.Ref(), Provider: sel.ProviderName, Model: sel.ModelName, Protocol: sel.Provider.Protocol,
			ContextWindow: a.contextWindow(sel), MaxOutput: sel.Model.MaxOutput,
			Tools: sel.Model.SupportsTools(), Vision: sel.Model.SupportsVision(),
			Current: sel.Ref() == a.sel.Ref(),
		})
	}
	return out
}

// SwitchModel 复用 TUI 的 /model，包括记住选择（下次启动沿用）。
// 切到当前模型不算错误：程序调用方常常只想“确保在用某个模型”。
func (b *rpcBackend) SwitchModel(ref string) (string, error) {
	a := b.a
	sel, err := a.cfg.Select(ref)
	if err != nil {
		return "", rpc.NotFoundError{Err: err}
	}
	if sel.Ref() == a.sel.Ref() {
		return "已经在使用 " + sel.Ref(), nil
	}
	res, err := modelStore{a}.Switch(ref)
	if err != nil {
		return "", err
	}
	return res.Notice, nil
}

func (b *rpcBackend) Efforts() rpc.EffortList {
	s := effortStore{b.a}
	l := rpc.EffortList{Current: effortLabel(b.a.sel, b.a.effort)}
	for _, c := range s.Choices() {
		l.Levels = append(l.Levels, rpc.EffortLevel{Name: c.Name, Detail: c.Detail})
	}
	if b.a.sel.Model.Effort == nil {
		l.Unsupported = s.Unsupported()
	}
	return l
}

// SetEffort 复用 TUI 的 /effort。服务端已经排除了不可用的情况，
// 剩下的失败只有模型没声明 effort 和档位不存在，都按“找不到”返回。
func (b *rpcBackend) SetEffort(name string) (string, error) {
	notice, err := effortStore{b.a}.Set(name)
	if err != nil {
		return "", rpc.NotFoundError{Err: err}
	}
	return notice, nil
}

var _ rpc.Backend = (*rpcBackend)(nil)

// runServe 实现 sprout serve：stdin / stdout 只走协议消息，日志写文件，启动失败写 stderr。
// 带 -c / --resume 时先恢复会话，失败是错误（和 run 一致：客户端期望的是接着上次的上下文）。
func runServe(ap *app, resume string, stdin io.Reader, stdout, stderr io.Writer) int {
	var history []event.Event
	if resume != "" {
		st, notice, err := ap.resume(resume)
		if err != nil {
			fmt.Fprintln(stderr, "错误: 恢复会话失败:", err)
			return cli.ExitError
		}
		history = st.Events
		ap.notices = append(ap.notices, notice)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	srv, closeCurrent := newConversationServer(ap, stdout, history)
	defer closeCurrent()
	if err := srv.Serve(ctx, stdin, 5*time.Second); err != nil {
		return cli.ExitCancelled
	}
	return cli.ExitOK
}

func newConversationServer(ap *app, stdout io.Writer, history []event.Event) (*rpc.Server, func()) {
	b := &rpcBackend{}
	b.srv = rpc.NewServer(b, stdout, ap.log)
	b.bind(ap)
	b.srv.RestoreState(history)
	return b.srv, func() { b.a.close() }
}

func (b *rpcBackend) bind(ap *app) {
	b.a, b.mcpApplied = ap, false
	srv := b.srv
	srv.Catalog = modelCatalog{ap}
	srv.Archives = sessionStore{ap}
	srv.Titler = titler{ap}
	srv.Tidier = tidier{ap}
	srv.Contexts = contextStore{ap}
	srv.Memories = ap.memories
	srv.OrganizeMemory = ap.organizeMemory
	srv.Subagents = ap.tasks
	srv.Cron = cronClient(ap.dataDir, ap.cwd)
	if ap.input != nil {
		ap.input.setForward(rpcForward(srv))
	}
}
