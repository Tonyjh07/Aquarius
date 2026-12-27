package task

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	mrand "math/rand"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/perm"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// service.go 主动任务运行时：加载目录、状态、调度循环生命周期与装配回调。
// 调度求值、闸门、执行与通知拆在 schedule.go / evaluate.go / run.go / admin.go。

// Options 装配根注入的服务参数。
type Options struct {
	// Dir `<profile>/tasks`（`.aqt` 文件、state.json、runs/ 与 data/ 都在它下面）。
	Dir string
	// Profile profile 名（`${profile}` 插值）。
	Profile string
	// Now 时钟（nil = time.Now；测试注入）。
	Now func() time.Time
	// Executor 起轮/跑脚本/预检的执行器（必需；测试可注入假执行器）。
	Executor Executor
	// Hub 信号总线（注册旁路观察者、发布完成事件）；可为 nil（测试）。
	Hub Hub
	// Bus 完成事件发布口（nil 时用 Hub）。
	Bus port.SignalBus
	// Notifier 进程内系统通知口；nil = 通知不可用（记录 unavailable，不判失败）。
	Notifier port.Notifier
	// Log 运行日志（nil = 丢弃）。
	Log port.Log
	// MaxConcurrent 全局同时运行的任务数（<=0 取缺省 2）。
	MaxConcurrent int
	// GlobalBudgetUSD 全局日预算（`signals.budget_global_per_day_usd`，0 = 不设）。
	GlobalBudgetUSD float64
	// GlobalSpent 当天全局已花（现有预算台账）；nil = 不设。
	GlobalSpent func() (float64, error)
	// EffectivePerm 把任务权限档钳到部署上限，返回生效档与是否降档。
	EffectivePerm func(perm.Level) (perm.Level, bool)
	// ModelExists 校验任务声明的模型已在配置里；nil = 不校验。
	ModelExists func(string) error
	// ResolveScript 解析脚本名或绝对路径（script/gate 字段）；nil = 拒绝脚本动作。
	ResolveScript func(string) (string, error)
	// Tick 调度循环检查间隔（<=0 取 1 秒；测试可调小或直接 TickAt）。
	Tick time.Duration
	// Jitter 抖动来源（nil = 数学随机；测试注入 0 保持确定）。
	Jitter func(max time.Duration) time.Duration
	// NewRunID 生成运行编号（nil = 时间戳 + 随机后缀）。
	NewRunID func(time.Time) string
	// RetainDays 运行记录保留天数（<=0 取 30）。
	RetainDays int
}

// Hub 任务服务需要的最小总线面：发布完成事件 + 登记/摘除旁路观察者。
type Hub interface {
	port.SignalBus
	port.SignalObserverHub
}

type runtimeTask struct {
	task       *Task
	scriptPath string
	gatePath   string
}

type invalidTask struct {
	id   string
	path string
	err  string
}

type trigContext struct {
	kind            string
	label           string
	signal          string
	index           int
	depth           int
	manual          bool
	queued          bool
	sessionOverride string
}

type activeRun struct {
	id        string
	task      *Task
	script    string
	gate      string
	tc        trigContext
	startedAt time.Time
	ctx       context.Context
	cancel    context.CancelFunc
	reserved  bool
	dataErr   error // ${task_dir} 创建失败时记在这里，执行前按失败收尾
}

type pendingRun struct {
	tc trigContext
}

// Service 任务服务：加载任务、按调度/信号触发、闸门与并发、状态与记录。
type Service struct {
	opts      Options
	tick      time.Duration
	statePath string

	mu      sync.Mutex
	state   State
	loaded  bool
	rt      map[string]*runtimeTask
	invalid map[string]*invalidTask
	order   []string // 已排序的 id（有效 + 无效）

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	started     bool
	stopped     bool
	needCatchUp bool
	stateDirty  bool

	running map[string]*activeRun
	pending map[string][]pendingRun
	sem     chan struct{}
	seq     atomic.Uint64
}

// NewService 构造任务服务并设置缺省值。
func NewService(opts Options) *Service {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Tick <= 0 {
		opts.Tick = time.Second
	}
	if opts.MaxConcurrent <= 0 {
		opts.MaxConcurrent = DefaultMaxConcurrent
	}
	if opts.RetainDays <= 0 {
		opts.RetainDays = RunsRetainDays
	}
	if opts.EffectivePerm == nil {
		opts.EffectivePerm = func(l perm.Level) (perm.Level, bool) { return l, false }
	}
	if opts.Bus == nil {
		opts.Bus = opts.Hub
	}
	s := &Service{
		opts:    opts,
		tick:    opts.Tick,
		state:   State{Version: stateVersion, Tasks: map[string]*TaskState{}},
		rt:      map[string]*runtimeTask{},
		invalid: map[string]*invalidTask{},
		running: map[string]*activeRun{},
		pending: map[string][]pendingRun{},
		sem:     make(chan struct{}, opts.MaxConcurrent),
	}
	if opts.Dir != "" {
		s.statePath = filepath.Join(opts.Dir, StateFileName)
	}
	return s
}

func (s *Service) now() time.Time {
	if s.opts.Now != nil {
		return s.opts.Now()
	}
	return time.Now()
}

// LoadState 读取 tasks/state.json（损坏按空状态起步并返回错误供告警）。
func (s *Service) LoadState() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.loaded {
		return nil
	}
	st, err := loadState(s.statePath)
	if err != nil {
		s.state = State{Version: stateVersion, Tasks: map[string]*TaskState{}}
		s.loaded = true
		return err
	}
	s.state = st
	s.loaded = true
	return nil
}

// Start 加载任务并启动后台检查循环；ctx 取消即停（Stop 同样取消）。
func (s *Service) Start(ctx context.Context) {
	s.mu.Lock()
	if s.started || s.stopped {
		s.mu.Unlock()
		return
	}
	if !s.loaded {
		if st, err := loadState(s.statePath); err == nil {
			s.state = st
		}
		s.loaded = true
	}
	s.ctx, s.cancel = context.WithCancel(ctx)
	s.started = true
	s.needCatchUp = true
	s.applyLoadLocked(s.scanLocked())
	pruneRuns(s.opts.Dir, s.now(), s.opts.RetainDays)
	s.mu.Unlock()
	if s.opts.Hub != nil {
		s.opts.Hub.RegisterObserver(s)
	}
	s.wg.Add(1)
	go s.loop()
}

// Stop 停止调度并等待在跑任务取消收尾。
func (s *Service) Stop() {
	s.mu.Lock()
	if s.stopped || !s.started {
		s.stopped = true
		s.mu.Unlock()
		return
	}
	s.stopped = true
	cancel := s.cancel
	s.mu.Unlock()
	if s.opts.Hub != nil {
		s.opts.Hub.UnregisterObserver(s)
	}
	if cancel != nil {
		cancel()
	}
	s.wg.Wait()
}

func (s *Service) loop() {
	defer s.wg.Done()
	t := time.NewTicker(s.tick)
	defer t.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-t.C:
			s.TickAt(s.now())
		}
	}
}

// TickAt 执行一次检查（调度循环与测试共用）：启动补跑只在首次检查发生。
func (s *Service) TickAt(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.started || s.stopped {
		return
	}
	if s.needCatchUp {
		s.catchUpLocked(now)
		s.needCatchUp = false
	}
	s.tickDueLocked(now)
	if s.stateDirty {
		s.saveStateLocked()
	}
}

func (s *Service) saveStateLocked() {
	if s.statePath == "" {
		s.stateDirty = false
		return
	}
	if err := saveState(s.statePath, s.state); err != nil {
		s.logf(port.LogWarn, "log.task.state_save_failed", "log.act.dropped", "err", err)
	}
	s.stateDirty = false
}

func (s *Service) logf(lv port.LogLevel, event, act string, kv ...any) {
	if s.opts.Log != nil {
		s.opts.Log(lv, "task", event, act, kv...)
	}
}

// scanLocked 扫描任务目录：合法任务与无效条目（解析/环境校验失败），不触碰运行态。
func (s *Service) scanLocked() (map[string]*runtimeTask, map[string]*invalidTask, []CheckEntry) {
	valid := map[string]*runtimeTask{}
	invalid := map[string]*invalidTask{}
	var checks []CheckEntry
	entries, err := os.ReadDir(s.opts.Dir)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			checks = append(checks, CheckEntry{Path: s.opts.Dir, OK: false, Message: i18n.Tf("task.err.dir_read", "err", err)})
		}
		return valid, invalid, checks
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), TaskFileSuffix) {
			continue
		}
		names = append(names, e.Name())
	}
	sort.Strings(names)
	for _, name := range names {
		path := filepath.Join(s.opts.Dir, name)
		id := strings.TrimSuffix(name, TaskFileSuffix)
		check, rt, inv := s.scanOne(path, id)
		checks = append(checks, check)
		if rt != nil {
			valid[id] = rt
		} else if inv != nil {
			invalid[inv.id] = inv
		}
	}
	return valid, invalid, checks
}

func (s *Service) scanOne(path, id string) (CheckEntry, *runtimeTask, *invalidTask) {
	if !ValidTaskID(id) {
		msg := i18n.Tf("task.err.id_invalid", "id", id)
		return CheckEntry{ID: id, Path: path, OK: false, Message: msg},
			nil, &invalidTask{id: id, path: path, err: msg}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		msg := i18n.Tf("task.err.file_read", "err", err)
		return CheckEntry{ID: id, Path: path, OK: false, Message: msg},
			nil, &invalidTask{id: id, path: path, err: msg}
	}
	t, perr := Parse(path, raw)
	if perr != nil {
		return CheckEntry{ID: id, Path: path, OK: false, Message: perr.Error()},
			nil, &invalidTask{id: id, path: path, err: perr.Error()}
	}
	t.ID = id
	scriptPath, gatePath, cerr := s.checkEnv(t)
	if cerr != nil {
		msg := cerr.Error()
		return CheckEntry{ID: id, Path: path, OK: false, Message: msg},
			nil, &invalidTask{id: id, path: path, err: msg}
	}
	return CheckEntry{ID: id, Path: path, OK: true},
		&runtimeTask{task: t, scriptPath: scriptPath, gatePath: gatePath}, nil
}

// checkEnv 环境校验：模型已声明、script/gate 可解析。解析失败让任务不调度并报因。
func (s *Service) checkEnv(t *Task) (scriptPath, gatePath string, err error) {
	if t.Model != "" && s.opts.ModelExists != nil {
		if merr := s.opts.ModelExists(t.Model); merr != nil {
			return "", "", merr
		}
	}
	resolve := func(field, name string) (string, error) {
		if s.opts.ResolveScript == nil {
			return "", errors.New(i18n.Tf("task.err.script_unresolved", "field", field, "name", name))
		}
		p, rerr := s.opts.ResolveScript(name)
		if rerr != nil {
			return "", errors.New(i18n.Tf("task.err.script_missing", "field", field, "name", name))
		}
		return p, nil
	}
	if t.Action == ActionScript {
		if scriptPath, err = resolve("script", t.Script); err != nil {
			return "", "", err
		}
	}
	if t.Gate != "" {
		if gatePath, err = resolve("gate", t.Gate); err != nil {
			return "", "", err
		}
	}
	return scriptPath, gatePath, nil
}

// applyLoadLocked 应用一次扫描结果：换任务集、保留既有状态并初始化触发器位置。
func (s *Service) applyLoadLocked(valid map[string]*runtimeTask, invalid map[string]*invalidTask, _ []CheckEntry) {
	s.rt = valid
	s.invalid = invalid
	s.order = s.order[:0]
	for id := range valid {
		s.order = append(s.order, id)
	}
	for id := range invalid {
		if _, dup := valid[id]; !dup {
			s.order = append(s.order, id)
		}
	}
	sort.Strings(s.order)
	now := s.now()
	for id := range valid {
		if _, ok := s.state.Tasks[id]; !ok {
			s.state.Tasks[id] = &TaskState{}
		}
	}
	_ = now
}

// Reload 重新扫描任务目录并原子切换：无效文件不调度并报错，在跑轮不打断、不沿用旧定义。
func (s *Service) Reload() []CheckEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	valid, invalid, checks := s.scanLocked()
	s.applyLoadLocked(valid, invalid, checks)
	s.stateDirty = true
	s.saveStateLocked()
	return checks
}

// Check 只校验（可指定 id 或全部），不改运行态。
func (s *Service) Check(id string) []CheckEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, _, checks := s.scanLocked()
	if id == "" {
		return checks
	}
	var out []CheckEntry
	for _, c := range checks {
		if c.ID == id {
			out = append(out, c)
		}
	}
	if len(out) == 0 {
		out = append(out, CheckEntry{ID: id, OK: false, Message: i18n.Tf("task.err.unknown", "id", id)})
	}
	return out
}

func (s *Service) nextRunID(now time.Time) string {
	if s.opts.NewRunID != nil {
		return s.opts.NewRunID(now)
	}
	var b [4]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("%s-%s", now.UTC().Format("20060102-150405"), hex.EncodeToString(b[:]))
}

func (s *Service) jitter(max time.Duration) time.Duration {
	if max <= 0 {
		return 0
	}
	if s.opts.Jitter != nil {
		d := s.opts.Jitter(max)
		if d < 0 {
			return 0
		}
		if d >= max {
			return max - 1
		}
		return d
	}
	return time.Duration(mrand.Int63n(int64(max)))
}
