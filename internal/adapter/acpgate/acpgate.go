// Package acpgate 实现 port.Delegate（§5.18/D244）：把一件复杂任务**整个**交给一个
// ACP 代理进程去跑，客户端只收回代理的报告。
//
// 本程序是客户端，不是代理：做 ACP v1 的六个方法，外加代理回调给客户端的 `fs/*`（A2）与
// `terminal/*`（A3）——申报一项就等于承诺替代理做那一项。两条回调都是**经手**，不是围栏：
// 代理自己起 shell 的那条路看不见（D283/A3）。
//
// 一次转交 = 一个进程、一个 ACP 会话（D261：后台任务模型，派活即返句柄）。进程跑完即关，
// sessionId 不跨次使用——攒两份互相矛盾的历史比丢上下文更糟。
package acpgate

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/domain/perm"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// Agent 配置里的一个外部代理（delegate.agents 的一项，§5.18）。
type Agent struct {
	Name    string            `json:"name"`
	Command string            `json:"command"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"` // 值支持 secret:<名>（起进程时经 Secrets 解析）
	WorkDir string            `json:"workdir,omitempty"`
	Enabled bool              `json:"enabled"`
	Default bool              `json:"default,omitempty"`
	// Options 建会话后要设上的配置项（D287）：键是代理广告的 configId，值是代理广告的
	// value，两者原样使用。空 = 什么都不设，用对方的默认。
	Options map[string]string `json:"options,omitempty"`
}

// Options 装配依赖（全部由装配根注入）。
type Options struct {
	Agents []Agent
	// Secrets 解析 env 里的 `secret:` 引用（§9：真实值不落配置/日志）。
	Secrets port.Secrets
	// Confirmer 权限回落（§9）：子代理动手前反问，答不上来就不动手。
	Confirmer port.Confirmer
	// Overrides 放行策略例外（D280）：来源固定 acpgate，工具维通常为空（整来源）。
	// allow 越过确认，ask 照问；assist 在决策模型接上之前按 ask 处理。
	Overrides func() perm.Overrides
	// Sensitive 硬名单的敏感根（D280 第 6 条）：命中时 allow 降回询问。
	Sensitive []string
	// CurrentSession 当前会话（D261 无人应答判定）：转交绑发起会话，用户不在该会话时
	// 确认无人应答——当场拒绝并写进报告，不让转交卡在等确认上。nil = 不判（测试/无 UI）。
	CurrentSession func() conversation.ID
	// Timeout 单次转交总闸（0 = 不限）：防的是进程挂住一直占着并发名额。
	Timeout time.Duration
	// MaxConcurrent 每会话同时跑的转交上限；MaxTotal 全局上限（0 = 用端口缺省）。
	MaxConcurrent int
	MaxTotal      int
	// OutsideReadAsks 越界读的询问次数：>0 = 那么多次；0 = 一次都不问（直接拒并留档）；
	// 负数 = 不限。nil = port.DefaultDelegateOutsideReadAsks（D284）。
	OutsideReadAsks *int
	// TerminalAsks 命令确认的询问次数（A3）：>0 = 那么多次；0 = 一次都不问（直接拒并
	// 留档）；负数 = 不限。nil = port.DefaultDelegateTerminalAsks。
	TerminalAsks *int
	// Terminal 是否申报 terminal 能力（A3）：nil = 申报。关掉之后 initialize 里不带这个
	// 能力，五个方法回 -32601——此时代理只能自己起 shell，那条路客户端看不见。
	Terminal *bool
	// Log 运行日志（D276）：级别 / 上下文 / 事件 / 行动都按 key 给；nil = 丢弃。
	Log port.Log
	// LookPath 可执行探测（测试可覆盖）；nil = exec.LookPath。
	LookPath func(string) (string, error)
	// Grace 取消后等代理收成 cancelled 的宽限（缺省 2s；测试缩短）。
	Grace time.Duration
	// Handshake 单次启动+握手+建会话的上限（缺省 60s）。
	Handshake time.Duration
	// NotifyDrainBudget 失败收尾等 ACP 通知排空的上限（缺省 2s；测试可注入）。
	// 到期只是退回「可能少一点正文」的现状，不会挂住 Wait。
	NotifyDrainBudget time.Duration
	// Now 时钟（测试用）。
	Now func() time.Time
	// Home 缺省工作目录（缺省 os.UserHomeDir）。
	Home string
	// LedgerPath 转交台账文件路径（空 = 不记；D269）。由装配根给到 `<profile>/jobs/delegates.json`
	// ——与任务台账同目录：两份台账回答的是同一类问题「上次退出时还有什么没收尾」。
	LedgerPath string
}

// Manager port.Delegate 实现。
type Manager struct {
	opts Options

	mu     sync.Mutex
	runs   map[port.DelegateID]*run
	seq    int
	closed bool // Close 之后不再接受新转交（否则关停期间会起一个没人管的进程）
	// learned initialize 读回的 agentInfo（Title/Version）：只在第一次转交后才有，
	// 启动时只探「能不能执行」（不拿用户时间换一张清单）。
	learned map[string]learnedInfo
	// ledgerMu 台账读写串行（见 ledger.go；与 runs 无关，不必同锁）。
	ledgerMu sync.Mutex
	// watchMu 订阅表（任务面板用）：转交开始与收尾各广播一次。与 jobproc 同规则——
	// 非阻塞投递、通道满即合并，订阅者慢不拖住转交收尾。
	watchMu  sync.Mutex
	watchers map[chan<- struct{}]struct{}
}

type learnedInfo struct{ title, version string }

var _ port.Delegate = (*Manager)(nil)
var _ port.DelegateRunReader = (*Manager)(nil)
var _ port.DelegateWatch = (*Manager)(nil)

// New 创建转交管理器。零代理是合法配置（工具不注册、/delegate 给配置指引）。
func New(opts Options) *Manager {
	if opts.LookPath == nil {
		opts.LookPath = exec.LookPath
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Grace <= 0 {
		opts.Grace = 2 * time.Second
	}
	if opts.Handshake <= 0 {
		opts.Handshake = 60 * time.Second
	}
	if opts.NotifyDrainBudget <= 0 {
		opts.NotifyDrainBudget = notifyDrainBudgetDefault
	}
	if opts.MaxConcurrent <= 0 {
		opts.MaxConcurrent = port.DefaultDelegateMaxConcurrent
	}
	if opts.MaxTotal <= 0 {
		opts.MaxTotal = port.DefaultDelegateMaxTotal
	}
	if opts.Home == "" {
		if home, err := os.UserHomeDir(); err == nil {
			opts.Home = home
		}
	}
	if opts.Log == nil {
		opts.Log = func(port.LogLevel, string, string, string, ...any) {}
	}
	return &Manager{opts: opts, runs: map[port.DelegateID]*run{}, learned: map[string]learnedInfo{}}
}

// outsideReadAsks 本次生效的越界读询问次数（Options 与端口的缺省之间取一个）。
func (m *Manager) outsideReadAsks() int {
	if m.opts.OutsideReadAsks == nil {
		return port.DefaultDelegateOutsideReadAsks
	}
	return *m.opts.OutsideReadAsks
}

// terminalEnabled 本次转交是否申报 terminal 能力。
func (m *Manager) terminalEnabled() bool {
	return m.opts.Terminal == nil || *m.opts.Terminal
}

// terminalAsks 本次生效的命令确认次数（同上）。
func (m *Manager) terminalAsks() int {
	if m.opts.TerminalAsks == nil {
		return port.DefaultDelegateTerminalAsks
	}
	return *m.opts.TerminalAsks
}

// List 清单：只探「命令在不在 PATH 上」，不握手（§5.18）。
func (m *Manager) List(context.Context) ([]port.DelegateInfo, error) {
	out := make([]port.DelegateInfo, 0, len(m.opts.Agents))
	for _, a := range m.opts.Agents {
		info := port.DelegateInfo{Name: a.Name, Command: commandLine(a)}
		m.mu.Lock()
		li, ok := m.learned[a.Name]
		m.mu.Unlock()
		if ok {
			info.Title, info.Version = li.title, li.version
		}
		switch {
		case !a.Enabled:
			info.Note = i18n.T("acp.note.disabled")
		case strings.TrimSpace(a.Command) == "":
			info.Note = i18n.T("acp.note.no_command")
		default:
			if _, err := m.opts.LookPath(a.Command); err != nil {
				info.Note = i18n.Tf("acp.note.not_on_path", "command", a.Command)
			} else {
				info.Available = true
			}
		}
		out = append(out, info)
	}
	return out, nil
}

// Available 可用的代理（装配根据此决定是否注册 delegate 工具）。
func (m *Manager) Available(ctx context.Context) []port.DelegateInfo {
	list, err := m.List(ctx)
	if err != nil {
		return nil
	}
	out := list[:0]
	for _, a := range list {
		if a.Available {
			out = append(out, a)
		}
	}
	return out
}

// Runs 正在跑与最近收尾的转交（port.DelegateRunReader，任务面板用）：按启动时间升序。
//
// 只读快照，不带报告正文——正文只在收尾时交付一次，留在这里就是第二份会过期的副本。
// 取的是内存表里的记录，不碰台账、不读盘。
func (m *Manager) Runs(ctx context.Context) ([]port.DelegateRunInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m.mu.Lock()
	list := make([]*run, 0, len(m.runs))
	for _, r := range m.runs {
		list = append(list, r)
	}
	m.mu.Unlock()
	out := make([]port.DelegateRunInfo, 0, len(list))
	for _, r := range list {
		out = append(out, r.info())
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Started.Equal(out[j].Started) {
			return out[i].Started.Before(out[j].Started)
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// Watch 登记转交表变更订阅（port.DelegateWatch）：开始与收尾各投一次信号。
func (m *Manager) Watch(ch chan<- struct{}) (cancel func()) {
	if ch == nil {
		return func() {}
	}
	m.watchMu.Lock()
	if m.watchers == nil {
		m.watchers = make(map[chan<- struct{}]struct{}, 1)
	}
	m.watchers[ch] = struct{}{}
	m.watchMu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			m.watchMu.Lock()
			delete(m.watchers, ch)
			m.watchMu.Unlock()
		})
	}
}

// notify 广播一次「转交表变了」：非阻塞投递，通道满即合并。
func (m *Manager) notify() {
	m.watchMu.Lock()
	defer m.watchMu.Unlock()
	for ch := range m.watchers {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// Start 派活：校验 → 占一个并发名额 → 起进程 → **立刻**返回句柄（D261）。
// 报告晚些经收尾观察者注入回发起会话。
func (m *Manager) Start(ctx context.Context, spec port.DelegateSpec) (port.DelegateTask, error) {
	if err := ctx.Err(); err != nil {
		return port.DelegateTask{}, err
	}
	agent, err := m.pick(spec.Agent)
	if err != nil {
		return port.DelegateTask{}, err
	}
	task := strings.TrimSpace(spec.Task)
	if task == "" {
		return port.DelegateTask{}, fmt.Errorf("missing task")
	}
	if n := len([]rune(task)); n > port.MaxDelegateTaskChars {
		return port.DelegateTask{}, fmt.Errorf("task description is too long (%d chars, at most %d)", n, port.MaxDelegateTaskChars)
	}
	if strings.TrimSpace(spec.Session) != "" {
		return port.DelegateTask{}, fmt.Errorf("session reuse is not supported in this build")
	}
	if wd := strings.TrimSpace(spec.WorkDir); wd != "" && !filepath.IsAbs(wd) {
		return port.DelegateTask{}, fmt.Errorf("workdir must be an absolute path, got %q", spec.WorkDir)
	}
	// 根集在入口再归一一次：工具侧已经校验过，但这里是对外契约（别的调用方不走工具），
	// 而归一后的值要进台账——写进记录的东西必须是最后被用的那一份。
	roots, err := port.NormalizeRoots(spec.Roots)
	if err != nil {
		return port.DelegateTask{}, err
	}
	spec.Roots = roots
	sid, _ := port.SessionIDFrom(ctx)

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return port.DelegateTask{}, fmt.Errorf("the application is shutting down; no new delegation can start")
	}
	var total, mine int
	for _, r := range m.runs {
		if r.finished() {
			continue
		}
		total++
		if sid != "" && r.session == sid {
			mine++
		}
	}
	if total >= m.opts.MaxTotal {
		m.mu.Unlock()
		return port.DelegateTask{}, fmt.Errorf("too many delegations are running (%d, at most %d); wait for one to finish or stop one first", total, m.opts.MaxTotal)
	}
	if sid != "" && mine >= m.opts.MaxConcurrent {
		m.mu.Unlock()
		return port.DelegateTask{}, fmt.Errorf("this session already has %d delegations running (at most %d)", mine, m.opts.MaxConcurrent)
	}
	m.seq++
	id := port.DelegateID(fmt.Sprintf("d%03d", m.seq))
	r := newRun(id, agent, spec, sid)
	m.runs[id] = r
	m.trimFinishedLocked()
	m.mu.Unlock()

	m.notify()     // 表里多了一条（面板据此重取快照）
	m.ledgerAdd(r) // 先落台账再起进程：进程一起来就可能失控，记不下就无从对账
	go m.run(r)
	return port.DelegateTask{ID: id, Agent: agent.Name}, nil
}

// Wait 阻塞到终态。取消 ctx 只是不再等，**不会**停掉转交（那要走 Kill）。
func (m *Manager) Wait(ctx context.Context, id port.DelegateID) (port.DelegateRun, error) {
	r, err := m.lookup(id)
	if err != nil {
		return port.DelegateRun{}, err
	}
	select {
	case <-r.done:
		return r.result()
	case <-ctx.Done():
		return port.DelegateRun{}, ctx.Err()
	}
}

// Kill 终止一次转交：先发 session/cancel 通知，等代理把 prompt 收成 cancelled，
// 宽限后仍不返回就杀进程组（§5.18）。
func (m *Manager) Kill(ctx context.Context, id port.DelegateID) error {
	r, err := m.lookup(id)
	if err != nil {
		return err
	}
	if r.finished() {
		// 停止键恰好落在「刚好跑完」那一瞬是正常事：按幂等成功回，不要报错让人以为没停掉。
		return nil
	}
	r.requestStop(stopKilled)
	select {
	case <-r.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Close 关停：终止全部进行中的转交（D262：ACP 会话不能恢复，留着只有一个后果——
// 一路失去监督的子代理继续按自己的判断改文件）。
func (m *Manager) Close() {
	m.mu.Lock()
	m.closed = true
	list := make([]*run, 0, len(m.runs))
	for _, r := range m.runs {
		list = append(list, r)
	}
	m.mu.Unlock()
	for _, r := range list {
		if !r.finished() {
			r.requestStop(stopShutdown)
		}
	}
	for _, r := range list {
		select {
		case <-r.done:
		case <-time.After(m.opts.Grace + 3*time.Second):
		}
	}
}

// keepFinished 表里最多留多少个已结束的转交（给迟到的 Wait 取报告）。
const keepFinished = 32

// trimFinishedLocked 裁掉最旧的已结束记录（调用方持有 m.mu）。
func (m *Manager) trimFinishedLocked() {
	var done []port.DelegateID
	for id, r := range m.runs {
		if r.finished() {
			done = append(done, id)
		}
	}
	if len(done) <= keepFinished {
		return
	}
	sort.Slice(done, func(i, j int) bool { return m.runs[done[i]].started.Before(m.runs[done[j]].started) })
	for _, id := range done[:len(done)-keepFinished] {
		delete(m.runs, id)
	}
}

// lookup 按 id 取运行记录；不存在时报「没有这次转交」。
func (m *Manager) lookup(id port.DelegateID) (*run, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.runs[id]
	if !ok {
		return nil, fmt.Errorf("no delegation %s", id)
	}
	return r, nil
}

// pick 选代理：名字精确匹配；空 = 配置里 default 的那条，没有 default 则唯一启用的那条。
func (m *Manager) pick(name string) (Agent, error) {
	name = strings.TrimSpace(name)
	if name != "" {
		for _, a := range m.opts.Agents {
			if a.Name == name {
				if !a.Enabled {
					return Agent{}, fmt.Errorf("agent %q is disabled", name)
				}
				return a, nil
			}
		}
		if len(m.opts.Agents) == 0 {
			return Agent{}, fmt.Errorf("no external agents are configured (delegate.agents)")
		}
		return Agent{}, fmt.Errorf("unknown agent %q (configured: %s)", name, strings.Join(m.agentNames(), ", "))
	}
	var def *Agent
	enabled := 0
	for i := range m.opts.Agents {
		a := &m.opts.Agents[i]
		if !a.Enabled {
			continue
		}
		enabled++
		if a.Default {
			def = a
		}
	}
	if def != nil {
		return *def, nil
	}
	if enabled == 1 {
		for _, a := range m.opts.Agents {
			if a.Enabled {
				return a, nil
			}
		}
	}
	if enabled == 0 {
		return Agent{}, fmt.Errorf("no enabled external agents (delegate.agents)")
	}
	return Agent{}, fmt.Errorf("agent is required when several are configured (%s)", strings.Join(m.agentNames(), ", "))
}

func (m *Manager) agentNames() []string {
	out := make([]string, 0, len(m.opts.Agents))
	for _, a := range m.opts.Agents {
		out = append(out, a.Name)
	}
	return out
}

// workDir 子进程 cwd：工具参数 → 配置 workdir → 家目录（与 JobSpec.WorkDir 同一套规则）。
// 两者都不是围栏，只是起点（§5.18）。
func (m *Manager) workDir(spec port.DelegateSpec, a Agent) string {
	for _, wd := range []string{strings.TrimSpace(spec.WorkDir), strings.TrimSpace(a.WorkDir), m.opts.Home} {
		if wd == "" {
			continue
		}
		if abs, err := filepath.Abs(wd); err == nil {
			return abs
		}
		return wd
	}
	return "."
}

// commandLine 配置原样的命令行（清单展示用；不执行）。
func commandLine(a Agent) string {
	parts := append([]string{a.Command}, a.Args...)
	return strings.Join(parts, " ")
}

// noteLearned 记下 initialize 的 agentInfo（Title/Version），供 /delegate list 展示。
func (m *Manager) noteLearned(name, title, version string) {
	if title == "" && version == "" {
		return
	}
	m.mu.Lock()
	m.learned[name] = learnedInfo{title: title, version: version}
	m.mu.Unlock()
}
