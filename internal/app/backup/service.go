package backup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/common/schedule"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// State 状态文件 <profile>/backups/state.json 的形状。
type State struct {
	Version int                     `json:"version"`
	Targets map[string]*TargetState `json:"targets"`
}

// TargetState 单个目标的事实记录（不记内容、口令或凭据）。
type TargetState struct {
	LastAttemptAt      string                `json:"last_attempt_at,omitempty"`
	LastSuccessAt      string                `json:"last_success_at,omitempty"`
	LastSnapshot       string                `json:"last_snapshot,omitempty"`
	LastStatus         string                `json:"last_status,omitempty"`
	LastError          string                `json:"last_error,omitempty"`
	LastUploadedChunks int                   `json:"last_uploaded_chunks"`
	LastUploadedBytes  int64                 `json:"last_uploaded_bytes"`
	LastSkipped        []SkippedConversation `json:"last_skipped,omitempty"`
	NextDueAt          string                `json:"next_due_at,omitempty"`
	// Encryption 最近一次运行或探测见过的仓库模式（设置窗快照用它避免同步网络探测）。
	Encryption string `json:"encryption,omitempty"`
}

// TargetStatus 命令面、设置页与测试消费的目标状态快照。
type TargetStatus struct {
	Name               string
	Kind               string
	Enabled            bool
	Items              []string
	Keep               int
	PassphraseRef      string
	Schedule           *schedule.Config
	Encryption         string // aes-256-gcm / none / uninitialized / unknown
	LastAttemptAt      time.Time
	LastSuccessAt      time.Time
	LastSnapshot       string
	LastStatus         string
	LastError          string
	LastUploadedChunks int
	LastUploadedBytes  int64
	LastSkipped        []SkippedConversation
	NextDueAt          time.Time
	Running            bool
	Progress           string
}

type targetRuntime struct {
	cfg      TargetConfig
	rule     *schedule.Rule
	mu       sync.Mutex
	running  bool
	progress string
}

// Service 管理一组备份目标：状态文件、单飞、手动触发与定时补跑。
type Service struct {
	eng     *Engine
	targets []*targetRuntime
	stateMu sync.Mutex
	state   State
	path    string

	// Tick 调度循环检查间隔；JitterSource 替换随机抖动来源（测试注入 0）。
	Tick         time.Duration
	JitterSource func(max time.Duration) time.Duration

	runMu sync.Mutex
	ctx   context.Context
	stop  context.CancelFunc
	wg    sync.WaitGroup
}

// NewService 构造备份服务；targets 必须已经过配置校验。
func NewService(eng *Engine, targets []TargetConfig) *Service {
	s := &Service{eng: eng, state: State{Version: 1, Targets: map[string]*TargetState{}}}
	if eng != nil && eng.ProfileDir != "" {
		s.path = filepath.Join(eng.ProfileDir, "backups", "state.json")
	}
	for _, t := range targets {
		rt := &targetRuntime{cfg: t}
		if t.Schedule != nil {
			if r, err := schedule.Parse(*t.Schedule); err == nil {
				rt.rule = r
			}
		}
		s.targets = append(s.targets, rt)
	}
	return s
}

// Targets 返回配置中的目标副本。
func (s *Service) Targets() []TargetConfig {
	out := make([]TargetConfig, 0, len(s.targets))
	for _, rt := range s.targets {
		out = append(out, rt.cfg)
	}
	return out
}

func (s *Service) find(name string) (*targetRuntime, error) {
	for _, rt := range s.targets {
		if rt.cfg.Name == name {
			return rt, nil
		}
	}
	return nil, fmt.Errorf("%s", i18n.Tf("backup.err.target_unknown", "name", name))
}

// LoadState 读状态文件（损坏或缺失按空状态起步，不让历史状态阻断备份）。
func (s *Service) LoadState() error {
	if s.path == "" {
		return nil
	}
	data, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var st State
	if err := json.Unmarshal(data, &st); err != nil || st.Version != 1 {
		return fmt.Errorf("%s", i18n.T("backup.err.state_corrupt"))
	}
	if st.Targets == nil {
		st.Targets = map[string]*TargetState{}
	}
	s.stateMu.Lock()
	s.state = st
	s.stateMu.Unlock()
	return nil
}

func (s *Service) saveStateLocked() error {
	if s.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s.state, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.path); err != nil {
		// Windows 的 rename 不覆盖既有文件：删旧再换入。
		if rmErr := os.Remove(s.path); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			_ = os.Remove(tmp)
			return err
		}
		if err := os.Rename(tmp, s.path); err != nil {
			_ = os.Remove(tmp)
			return err
		}
	}
	return nil
}

func parseStateTime(raw string) time.Time {
	if raw == "" {
		return time.Time{}
	}
	t, _ := time.Parse(time.RFC3339Nano, raw)
	return t
}

func (s *Service) jitter(max time.Duration) time.Duration {
	if max <= 0 {
		return 0
	}
	if s.JitterSource != nil {
		return s.JitterSource(max)
	}
	return time.Duration(rand.Int63n(int64(max) + 1))
}

func (s *Service) nextDue(rt *targetRuntime, from time.Time) string {
	if rt.rule == nil {
		return ""
	}
	next := rt.rule.Next(from)
	if next.IsZero() {
		return ""
	}
	if j := s.jitter(rt.rule.Jitter()); j > 0 {
		next = next.Add(j)
	}
	return next.Format(time.RFC3339Nano)
}

// Start 启动调度循环：启动补跑 + 周期检查。ctx 取消时停止。
func (s *Service) Start(ctx context.Context) {
	if s.stop != nil {
		return
	}
	s.ctx, s.stop = context.WithCancel(ctx)
	_ = s.LoadState()
	s.catchUp(s.eng.now())
	tick := s.Tick
	if tick <= 0 {
		tick = 30 * time.Second
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		t := time.NewTicker(tick)
		defer t.Stop()
		for {
			select {
			case <-s.ctx.Done():
				return
			case <-t.C:
				s.scheduleTick(s.eng.now())
			}
		}
	}()
}

// Stop 停止调度并等待进行中的触发记录收尾。
func (s *Service) Stop() {
	if s.stop != nil {
		s.stop()
		s.wg.Wait()
	}
}

// catchUp 启动补跑：最近已到期计划时刻之后没有成功快照，就立即补跑一次（不加抖动）。
// 失败的尝试不算满足：该 due 失败后重启会再补跑一次。
func (s *Service) catchUp(now time.Time) {
	for _, rt := range s.targets {
		if !rt.cfg.IsEnabled() || rt.rule == nil {
			continue
		}
		latest := rt.rule.Latest(now)
		if latest.IsZero() {
			continue
		}
		st := s.copyState(rt.cfg.Name)
		lastSuccess := parseStateTime(st.LastSuccessAt)
		if lastSuccess.Before(latest) {
			if err := s.trigger(rt, true); err != nil {
				s.scheduleTick(now)
				continue
			}
		} else {
			// 已无待补时刻：把下次时间落在下一次计划上。
			s.stateMu.Lock()
			cur := s.state.Targets[rt.cfg.Name]
			if cur == nil {
				cur = &TargetState{}
				s.state.Targets[rt.cfg.Name] = cur
			}
			if cur.NextDueAt == "" || parseStateTime(cur.NextDueAt).Before(now) {
				cur.NextDueAt = s.nextDue(rt, now)
			}
			_ = s.saveStateLocked()
			s.stateMu.Unlock()
		}
	}
}

func (s *Service) stateFor(name string) *TargetState {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	st := s.state.Targets[name]
	if st == nil {
		st = &TargetState{}
		s.state.Targets[name] = st
	}
	return st
}

func (s *Service) copyState(name string) TargetState {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	if st := s.state.Targets[name]; st != nil {
		return *st
	}
	return TargetState{}
}

func (s *Service) scheduleTick(now time.Time) {
	for _, rt := range s.targets {
		if !rt.cfg.IsEnabled() || rt.rule == nil {
			continue
		}
		st := s.copyState(rt.cfg.Name)
		due := parseStateTime(st.NextDueAt)
		if due.IsZero() {
			s.stateMu.Lock()
			cur := s.state.Targets[rt.cfg.Name]
			if cur == nil {
				cur = &TargetState{}
				s.state.Targets[rt.cfg.Name] = cur
			}
			cur.NextDueAt = s.nextDue(rt, now)
			_ = s.saveStateLocked()
			s.stateMu.Unlock()
			continue
		}
		if now.Before(due) {
			continue
		}
		if err := s.trigger(rt, true); err != nil {
			// 正忙则跳过本次，不排队；把下次时间推到下一个计划。
			if errors.Is(err, errBackupBusy) {
				s.eng.logf(port.LogInfo, "log.backup.schedule_skipped_busy", "log.act.backup_skipped",
					"target", rt.cfg.Name)
				s.stateMu.Lock()
				if cur := s.state.Targets[rt.cfg.Name]; cur != nil {
					cur.NextDueAt = s.nextDue(rt, now)
					_ = s.saveStateLocked()
				}
				s.stateMu.Unlock()
			}
		}
	}
}

var errBackupBusy = errors.New("backup target busy")

func (s *Service) trigger(rt *targetRuntime, scheduled bool) error {
	if !rt.cfg.IsEnabled() {
		return fmt.Errorf("%s", i18n.Tf("backup.err.target_disabled", "name", rt.cfg.Name))
	}
	rt.mu.Lock()
	if rt.running {
		rt.mu.Unlock()
		return errBackupBusy
	}
	rt.running = true
	rt.progress = "running"
	rt.mu.Unlock()
	base := s.ctx
	if base == nil {
		base = context.Background()
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer func() {
			rt.mu.Lock()
			rt.running = false
			rt.progress = ""
			rt.mu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(base, 30*time.Minute)
		defer cancel()
		s.runAndRecord(ctx, rt, scheduled)
	}()
	return nil
}

func (s *Service) runAndRecord(ctx context.Context, rt *targetRuntime, scheduled bool) *RunResult {
	attempt := s.eng.now()
	res, err := s.eng.Run(ctx, rt.cfg)
	s.stateMu.Lock()
	st := s.state.Targets[rt.cfg.Name]
	if st == nil {
		st = &TargetState{}
		s.state.Targets[rt.cfg.Name] = st
	}
	st.LastAttemptAt = nowText(attempt)
	st.LastUploadedChunks = 0
	st.LastUploadedBytes = 0
	st.LastSkipped = nil
	if err != nil {
		st.LastStatus = "failed"
		st.LastError = err.Error()
	} else {
		st.LastStatus = res.Status
		st.LastSuccessAt = nowText(res.FinishedAt)
		st.LastSnapshot = res.SnapshotID
		st.LastUploadedChunks = res.UploadedChunks
		st.LastUploadedBytes = res.UploadedBytes
		st.LastSkipped = append([]SkippedConversation(nil), res.Skipped...)
		st.LastError = res.Warning
		if res.Encryption != "" {
			st.Encryption = res.Encryption
		}
	}
	st.NextDueAt = s.nextDue(rt, s.eng.now())
	if rt.rule == nil {
		st.NextDueAt = ""
	}
	_ = s.saveStateLocked()
	s.stateMu.Unlock()
	if err != nil {
		s.eng.logf(port.LogError, "log.backup.failed", "log.act.backup_failed", "target", rt.cfg.Name, "err", err)
	} else if res.Warning != "" {
		s.eng.logf(port.LogWarn, "log.backup.completed_with_warning", "log.act.backup_warned",
			"target", rt.cfg.Name, "warning", res.Warning)
	}
	return res
}

// Trigger 异步触发一次手动备份；目标在跑返回忙，禁用返回禁用。
func (s *Service) Trigger(name string) error {
	rt, err := s.find(name)
	if err != nil {
		return err
	}
	err = s.trigger(rt, false)
	if errors.Is(err, errBackupBusy) {
		return fmt.Errorf("%s", i18n.Tf("backup.err.target_busy", "name", name))
	}
	return err
}

// RunNow 同步执行一次备份（测试与需要等待结果的内部调用）。
func (s *Service) RunNow(ctx context.Context, name string) (*RunResult, error) {
	rt, err := s.find(name)
	if err != nil {
		return nil, err
	}
	if !rt.cfg.IsEnabled() {
		return nil, fmt.Errorf("%s", i18n.Tf("backup.err.target_disabled", "name", name))
	}
	rt.mu.Lock()
	if rt.running {
		rt.mu.Unlock()
		return nil, fmt.Errorf("%s", i18n.Tf("backup.err.target_busy", "name", name))
	}
	rt.running = true
	rt.progress = "running"
	rt.mu.Unlock()
	defer func() {
		rt.mu.Lock()
		rt.running = false
		rt.progress = ""
		rt.mu.Unlock()
	}()
	return s.runAndRecord(ctx, rt, false), nil
}

// Check 测试目标连接与写权限。
func (s *Service) Check(ctx context.Context, name string) error {
	rt, err := s.find(name)
	if err != nil {
		return err
	}
	store, err := s.eng.store(ctx, rt.cfg)
	if err != nil {
		return err
	}
	return store.Check(ctx)
}

// List 列出目标仓库中的快照。
func (s *Service) List(ctx context.Context, name string) ([]SnapshotInfo, error) {
	rt, err := s.find(name)
	if err != nil {
		return nil, err
	}
	return s.eng.ListSnapshots(ctx, rt.cfg)
}

func (s *Service) repoEncryption(ctx context.Context, t TargetConfig) string {
	store, err := s.eng.store(ctx, t)
	if err != nil {
		return "unknown"
	}
	data, err := readAll(ctx, store, "repo.json", 1<<20)
	if err != nil {
		if errors.Is(err, port.ErrBackupNotFound) {
			return "uninitialized"
		}
		return "unknown"
	}
	repo, err := decodeRepo(data)
	if err != nil {
		return "unknown"
	}
	return repo.Encryption
}

// Status 汇总所有配置目标的状态；encryption 只读 repo.json，不要求解锁。
func (s *Service) Status(ctx context.Context) []TargetStatus {
	out := make([]TargetStatus, 0, len(s.targets))
	for _, rt := range s.targets {
		out = append(out, s.statusOf(ctx, rt, true))
	}
	return out
}

// StatusCached 汇总所有目标的状态但不访问远端（加密模式取状态文件里最近一次记录）。
// 设置窗刷新用这个入口，避免在界面线程上做网络探测。
func (s *Service) StatusCached() []TargetStatus {
	out := make([]TargetStatus, 0, len(s.targets))
	for _, rt := range s.targets {
		out = append(out, s.statusOf(context.Background(), rt, false))
	}
	return out
}

// StatusOne 单个目标状态。
func (s *Service) StatusOne(ctx context.Context, name string) (TargetStatus, error) {
	rt, err := s.find(name)
	if err != nil {
		return TargetStatus{}, err
	}
	return s.statusOf(ctx, rt, true), nil
}

// CachedStatusOne 单个目标的缓存状态（不访问远端）。
func (s *Service) CachedStatusOne(name string) (TargetStatus, error) {
	rt, err := s.find(name)
	if err != nil {
		return TargetStatus{}, err
	}
	return s.statusOf(context.Background(), rt, false), nil
}

func (s *Service) statusOf(ctx context.Context, rt *targetRuntime, probe bool) TargetStatus {
	st := s.copyState(rt.cfg.Name)
	out := TargetStatus{
		Name: rt.cfg.Name, Kind: rt.cfg.Kind, Enabled: rt.cfg.IsEnabled(),
		Items: append([]string(nil), rt.cfg.Items...), Keep: rt.cfg.EffectiveKeep(),
		PassphraseRef: rt.cfg.Passphrase, Schedule: rt.cfg.Schedule,
		LastAttemptAt: parseStateTime(st.LastAttemptAt), LastSuccessAt: parseStateTime(st.LastSuccessAt),
		LastSnapshot: st.LastSnapshot, LastStatus: st.LastStatus, LastError: st.LastError,
		LastUploadedChunks: st.LastUploadedChunks, LastUploadedBytes: st.LastUploadedBytes,
		LastSkipped: append([]SkippedConversation(nil), st.LastSkipped...),
		NextDueAt:   parseStateTime(st.NextDueAt),
	}
	rt.mu.Lock()
	out.Running = rt.running
	out.Progress = rt.progress
	rt.mu.Unlock()
	if probe {
		pctx := ctx
		var cancel context.CancelFunc
		if _, ok := ctx.Deadline(); !ok {
			pctx, cancel = context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
		}
		out.Encryption = s.repoEncryption(pctx, rt.cfg)
		if out.Encryption != "" && out.Encryption != "unknown" && out.Encryption != st.Encryption {
			s.stateMu.Lock()
			cur := s.state.Targets[rt.cfg.Name]
			if cur == nil {
				cur = &TargetState{}
				s.state.Targets[rt.cfg.Name] = cur
			}
			cur.Encryption = out.Encryption
			_ = s.saveStateLocked()
			s.stateMu.Unlock()
		}
	} else {
		out.Encryption = st.Encryption
		if out.Encryption == "" {
			out.Encryption = "unknown"
		}
	}
	return out
}
