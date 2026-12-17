package boot

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync/atomic"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/app"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/domain/perm"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
	"github.com/Tonyjh07/Aquarius/internal/uiapi"
)

// terminalSuspend 可选前端能力：交出/收回终端（TUI 前端实现，/memory 系统编辑器
// 等全屏外部程序用——审查修复：事件循环仍在读同一 stdin，不释放会互相踩踏；
// repl 无终端态需要管理，不实现即跳过）。
type terminalSuspend interface {
	Suspend() error
	Resume() error
}

// sessionTree 会话树只读视图的装配侧代理（D80/§7.5，前置 A）：Session 构造晚于 UI，
// 故经原子槽间接取用；零开销包装，Branches/Tail 直接转发（快照读本身无锁，§15.5）。
type sessionTree struct{ p *atomic.Pointer[app.Session] }

var _ port.TreeView = sessionTree{}

func (t sessionTree) Branches(id conversation.MessageID) (port.BranchInfo, bool) {
	s := t.p.Load()
	if s == nil {
		return port.BranchInfo{}, false
	}
	return s.Branches(id)
}

func (t sessionTree) Tail(id conversation.MessageID) (conversation.MessageID, bool) {
	s := t.p.Load()
	if s == nil {
		return "", false
	}
	return s.Tail(id)
}

func (t sessionTree) Graph() (port.TreeGraph, bool) {
	s := t.p.Load()
	if s == nil {
		return port.TreeGraph{}, false
	}
	return s.Graph()
}

// NodeText 转发 app.Session.NodeText（D132：气泡级动作的正文全文数据源）。
func (t sessionTree) NodeText(id conversation.MessageID) (string, bool) {
	s := t.p.Load()
	if s == nil {
		return "", false
	}
	return s.NodeText(id)
}

// NodeAttachments 转发 app.Session.NodeAttachments（D188：编辑态附件 chip 数据源）。
func (t sessionTree) NodeAttachments(id conversation.MessageID) []port.AttachmentView {
	s := t.p.Load()
	if s == nil {
		return nil
	}
	return s.NodeAttachments(id)
}

// NodeParts 转发 app.Session.NodeParts（D378：历史窗分片页签的数据源）。
func (t sessionTree) NodeParts(id conversation.MessageID) []port.PartView {
	s := t.p.Load()
	if s == nil {
		return nil
	}
	return s.NodeParts(id)
}

// TreeEditState 转发 app.Session.TreeEditState（D258：状态栏开关的数据源）。
func (t sessionTree) TreeEditState() (bool, int) {
	s := t.p.Load()
	if s == nil {
		return false, 0
	}
	return s.TreeEditState()
}

// sessionList 会话列表只读视图的装配侧代理（D120⑥，S3 左栏）：Session 构造晚于 UI，
// 故经原子槽间接取用；未就绪返回 nil（左栏空列表）。
type sessionList struct{ p *atomic.Pointer[app.Session] }

var _ port.SessionLister = sessionList{}

func (l sessionList) List() []port.SessionSummary {
	s := l.p.Load()
	if s == nil {
		return nil
	}
	return s.List()
}

// sessionSearch 跨会话搜索只读端口的装配侧代理（P4-4）：Session 构造晚于 UI，故经原子槽
// 间接取用；未就绪返回空结果（界面显示「没有匹配」而不是报错）。
type sessionSearch struct{ p *atomic.Pointer[app.Session] }

var _ port.SessionSearcher = sessionSearch{}

func (q sessionSearch) SearchConversations(ctx context.Context, query port.SearchQuery) (port.SearchReport, error) {
	s := q.p.Load()
	if s == nil {
		return port.SearchReport{}, nil
	}
	return s.SearchConversations(ctx, query)
}

// sessionTrash 回收站只读端口的装配侧代理（TRASHUI）：与 sessionList 同款——Session 构造
// 晚于 UI，经原子槽间接取用；未就绪返回空表（回收站视图显示空态）。
type sessionTrash struct{ p *atomic.Pointer[app.Session] }

var _ port.TrashLister = sessionTrash{}

func (t sessionTrash) Trash() []port.TrashEntry {
	s := t.p.Load()
	if s == nil {
		return nil
	}
	return s.Trash()
}

// sessionUsage 用量统计只读端口的装配侧代理（USAGEUI/P4-7）：Session 构造晚于 UI，经原子
// 槽间接取用。与回收站代理的区别是**这个调用会读盘**——界面把调用放在后台 goroutine 里
// （与 sessionSearch 同一条规矩），代理本身只负责转发，不缓存、不合并（缓存是界面的 seq
// 认领那件事）。
type sessionUsage struct{ p *atomic.Pointer[app.Session] }

var _ port.UsageReader = sessionUsage{}

func (u sessionUsage) Usage(ctx context.Context, session conversation.ID) (port.UsageSnapshot, error) {
	s := u.p.Load()
	if s == nil {
		return port.UsageSnapshot{}, nil
	}
	return s.Usage(ctx, session)
}

// sessionCommands 命令清单只读视图的装配侧代理（D103/S2b-1）：Session 构造晚于 UI，
// 故经原子槽间接取用；未就绪返回空清单（补全浮层不出现）。
type sessionCommands struct{ p *atomic.Pointer[app.Session] }

var _ port.CommandCatalog = sessionCommands{}

func (c sessionCommands) Commands() []port.CommandInfo {
	s := c.p.Load()
	if s == nil {
		return nil
	}
	return s.Commands()
}

// envSecrets port.Secrets 的内置实现：按名读环境变量（矩阵 §5.11）。
// 返回值只在进程内传递，不落日志、不进会话树。
type envSecrets struct{}

var _ port.Secrets = envSecrets{}

// levelHolder 权限等级活状态（D22 执行接入）：/permission 写回成功后 Set，
// ToolRunner 经 Get 读取。atomic.Value 存取——TUI 状态行回调（事件循环 goroutine）
// 与 REPL 主 goroutine 并发读写（D33 引入第二 goroutine 打破"单 goroutine"前提，
// 审查修复，与 agentPtr 同规则）。
type levelHolder struct{ v atomic.Value } // perm.Level

// newLevelHolder 构造并写入初值。
func newLevelHolder(l perm.Level) *levelHolder {
	h := &levelHolder{}
	h.v.Store(l)
	return h
}

func (h *levelHolder) Get() perm.Level {
	v, _ := h.v.Load().(perm.Level)
	return v
}

func (h *levelHolder) Set(l perm.Level) { h.v.Store(l) }

// unattendedHolder 无人值守开关活状态（D185）：`/unattended`、球/托盘菜单勾选、设置窗
// 写回成功后 Set，装配根的装饰器与状态行经 Get 现取。atomic 存取与 levelHolder 同规则
// （GUI/TUI 事件循环 goroutine 读、主 goroutine 写）。
type unattendedHolder struct{ v atomic.Bool }

// newUnattendedHolder 构造并写入初值（启动取 config，缺省 false）。
func newUnattendedHolder(on bool) *unattendedHolder {
	h := &unattendedHolder{}
	h.v.Store(on)
	return h
}

func (h *unattendedHolder) Get() bool { return h.v.Load() }

func (h *unattendedHolder) Set(on bool) { h.v.Store(on) }

func (envSecrets) Get(_ context.Context, name string) (string, error) {
	v, ok := os.LookupEnv(name)
	if !ok || v == "" {
		return "", fmt.Errorf("%s", i18n.Tf("cmd.asm.err.env_unset", "name", name))
	}
	return v, nil
}

// systemClock port.Clock 的内置实现：系统时钟。
type systemClock struct{}

var _ port.Clock = systemClock{}

func (systemClock) Now() time.Time { return time.Now() }

// systemIDGen port.IDGen 的内置实现：复用 domain 的进程内单调 ULID。
type systemIDGen struct{}

var _ port.IDGen = systemIDGen{}

func (systemIDGen) ConversationID() conversation.ID   { return conversation.NewID() }
func (systemIDGen) MessageID() conversation.MessageID { return conversation.NewMessageID() }
func (systemIDGen) CallID() tool.CallID               { return tool.CallID(conversation.NewMessageID()) }

// jobPanels 任务面板的数据面快照（P4-6）：装配根在后台任务与委派都建好之后发布一次，
// 此后只读。字段分成五个小面而不是两个组合体，是因为面板对它们的用法差别很大——
// 列走内存表、日志读盘、停止要等进程组收尸、订阅只是登记通道。
//
// 停止用的不是管理器本体：`delegates` 是套了收尾观察者的那一份，终止时会连带撤掉观察
// 者，否则模型会再收到一条「这次转交已结束」的注入。
type jobPanels struct {
	jobs          port.JobReader
	jobKill       port.JobKiller
	jobDetach     port.JobDetacher
	jobWatch      port.JobWatcher
	delegateRuns  port.DelegateRunReader
	delegateKill  port.Delegate
	delegateWatch port.DelegateWatch
}

// jobsPanel 任务面板数据面的装配侧代理：UI 先于 jobproc 构造，故经原子槽间接取用
// （与 sessionTree 同一套规则）。槽空 = 还没有任务表，按空表答复。
type jobsPanel struct{ p *atomic.Value }

var _ uiapi.JobsPanel = jobsPanel{}

// snapshot 取当前发布的快照；未发布返回 ok=false。
func (q jobsPanel) snapshot() (jobPanels, bool) {
	v, _ := q.p.Load().(jobPanels)
	return v, v.jobs != nil
}

func (q jobsPanel) List(ctx context.Context) ([]port.Job, error) {
	v, ok := q.snapshot()
	if !ok {
		return nil, nil
	}
	return v.jobs.List(ctx)
}

func (q jobsPanel) Status(ctx context.Context, id port.JobID) (port.Job, error) {
	v, ok := q.snapshot()
	if !ok {
		return port.Job{}, errNoJobTable
	}
	return v.jobs.Status(ctx, id)
}

// Logs 取尾部若干行（面板只显示这几行，不整份载入）。
func (q jobsPanel) Logs(ctx context.Context, id port.JobID, tail int) (string, error) {
	v, ok := q.snapshot()
	if !ok {
		return "", errNoJobTable
	}
	return v.jobs.Logs(ctx, id, tail)
}

func (q jobsPanel) Wait(ctx context.Context, id port.JobID) (port.Job, error) {
	v, ok := q.snapshot()
	if !ok {
		return port.Job{}, errNoJobTable
	}
	return v.jobs.Wait(ctx, id)
}

func (q jobsPanel) Kill(ctx context.Context, id port.JobID) error {
	v, ok := q.snapshot()
	if !ok {
		return errNoJobTable
	}
	return v.jobKill.Kill(ctx, id)
}

// Detach 解除等待方挂接（界面「转后台」）：任务继续运行，结果由 watcher 交付。
func (q jobsPanel) Detach(ctx context.Context, id port.JobID) error {
	v, ok := q.snapshot()
	if !ok {
		return errNoJobTable
	}
	if v.jobDetach == nil {
		return errNoJobTable
	}
	return v.jobDetach.Detach(ctx, id)
}

// Watch 登记变更订阅；槽空时给一个什么都收不到的订阅（面板照常开，只是不会自己刷）。
func (q jobsPanel) Watch(ch chan<- struct{}) (cancel func()) {
	v, ok := q.snapshot()
	if !ok || v.jobWatch == nil {
		return func() {}
	}
	return v.jobWatch.Watch(ch)
}

// delegatePanel 委派面板数据面的装配侧代理（与 jobsPanel 同规则）。
type delegatePanel struct{ p *atomic.Value }

var _ uiapi.DelegatePanel = delegatePanel{}

func (d delegatePanel) runs() (jobPanels, bool) {
	v, _ := d.p.Load().(jobPanels)
	return v, v.delegateRuns != nil
}

func (d delegatePanel) Runs(ctx context.Context) ([]port.DelegateRunInfo, error) {
	v, ok := d.runs()
	if !ok {
		return nil, nil
	}
	return v.delegateRuns.Runs(ctx)
}

func (d delegatePanel) Kill(ctx context.Context, id port.DelegateID) error {
	v, ok := d.runs()
	if !ok {
		return errNoDelegateTable
	}
	return v.delegateKill.Kill(ctx, id)
}

func (d delegatePanel) Watch(ch chan<- struct{}) (cancel func()) {
	v, ok := d.runs()
	if !ok || v.delegateWatch == nil {
		return func() {}
	}
	return v.delegateWatch.Watch(ch)
}

// errNoJobTable / errNoDelegateTable 面板在装配尚未完成时收到动作（实际不会发生：
// 面板要人点开才有动作，那时装配早已走完；留作防御，返回可读的因）。
var (
	errNoJobTable      = errors.New(i18n.T("cmd.asm.err.no_job_table"))
	errNoDelegateTable = errors.New(i18n.T("cmd.asm.err.no_delegate_table"))
)
