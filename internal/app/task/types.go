package task

import (
	"context"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/common/schedule"
	"github.com/Tonyjh07/Aquarius/internal/domain/perm"
)

// types.go 配置驱动的主动任务（AUTO）：任务定义、状态、运行记录与执行器接口。
//
// 一个任务 = `<profile>/tasks/<id>.aqt`（YAML frontmatter + Markdown 正文）。
// 本包只做定义解析、调度求值、闸门、状态与记录；起模型轮、脚本与通知由装配根
// 经 Executor / port.Notifier 注入，包本身不认识会话或模型。

// 动作、会话模式与选项词表。
const (
	ActionPrompt = "prompt"
	ActionScript = "script"
	ActionNotify = "notify"

	SessionFresh = "fresh"
	SessionReuse = "reuse"

	OverlapSkip  = "skip"
	OverlapQueue = "queue"

	MissedSkip = "skip"
	MissedOnce = "once"

	NotifyFindings = "findings"
	NotifyAlways   = "always"
	NotifyFailure  = "failure"
	NotifyNever    = "never"

	TriggerSchedule = "schedule"
	TriggerCron     = "cron"
	TriggerSignal   = "signal"
	TriggerOnce     = "once"
	TriggerManual   = "manual"
)

// 运行状态与跳过原因码。
const (
	StatusOK        = "ok"
	StatusFailed    = "failed"
	StatusCancelled = "cancelled"
	StatusSkipped   = "skipped"

	ReasonOutOfWindow  = "out_of_window"
	ReasonDisabled     = "disabled"
	ReasonPaused       = "paused"
	ReasonExpired      = "expired"
	ReasonQuotaHour    = "quota_hour"
	ReasonQuotaDay     = "quota_day"
	ReasonBudgetTask   = "budget_task"
	ReasonBudgetGlobal = "budget_global"
	ReasonBusy         = "busy"
	ReasonGated        = "gated"
	ReasonDepth        = "depth"
	ReasonCancelled    = "cancelled"
	ReasonBudgetRun    = "budget_run"
	ReasonTimeout      = "timeout"
)

// 限制与缺省值。
const (
	MaxTriggers          = 16
	MaxChainDepth        = 3
	DefaultTimeout       = 10 * time.Minute
	DefaultMaxFailures   = 3
	DefaultMaxConcurrent = 2
	RunsRetainDays       = 30
	DefaultNotifyWhen    = NotifyFindings
	TaskFileSuffix       = ".aqt"
	ScriptFileSuffix     = ".aqs"
	SummaryLimit         = 500
	SignalSummaryLimit   = 1024
	TaskDirName          = "tasks"
	RunsDirName          = "runs"
	DataDirName          = "data"
	StateFileName        = "state.json"
	QuietMarker          = "TASK_QUIET"
)

// Window 每日时刻窗口（分钟，含左不含右；跨午夜时 Start > End）。
type Window struct {
	Start int
	End   int
	Raw   string
}

// Contains 判断 t 在窗口内（按调用方给的时区解释，取 t 自己的钟点）。
func (w *Window) Contains(t time.Time) bool {
	if w == nil {
		return true
	}
	m := t.Hour()*60 + t.Minute()
	if w.Start < w.End {
		return m >= w.Start && m < w.End
	}
	return m >= w.Start || m < w.End
}

// Trigger 一个触发器（定时 / cron / 一次性 / 信号）。
type Trigger struct {
	// Kind schedule / cron / once / signal。
	Kind string
	// Raw 原始写法（show/list 与 ${trigger} 用）。
	Raw string
	// Rule 定时或 cron 的求值规则（once / signal 为 nil）。
	Rule *schedule.Rule
	// Once 一次性触发时刻（Kind=once）。
	Once time.Time
	// Topic / SourcePrefix 信号触发器（Kind=signal）。
	Topic        string
	SourcePrefix string
	// Jitter 抖动上限（仅定时类；signal 为 0）。
	Jitter time.Duration
}

// Label 触发器的短标签（运行记录与 ${trigger} 用）。
func (t Trigger) Label() string {
	if t.Raw != "" {
		return t.Raw
	}
	return t.Kind
}

// Task 解析并校验后的任务定义（值从文件加载后不再改；reload 换整份）。
type Task struct {
	ID          string
	Name        string
	Description string
	Path        string

	Enabled bool
	TZ      string
	Loc     *time.Location
	Window  *Window

	Triggers []Trigger

	Action string
	Script string
	Gate   string
	Body   string
	// BodyLine 正文第一行在文件里的行号（1 起；插值错误定位用）。
	BodyLine int

	SessionMode  string
	SessionTitle string

	Perm  perm.Level
	Model string

	Overlap string
	Missed  string

	Timeout    time.Duration
	MaxPerHour int
	MaxPerDay  int

	BudgetPerRunUSD float64
	BudgetPerDayUSD float64

	MaxFailures int
	Until       time.Time // 零值 = 永久

	NotifyWhen string
	QuietHours *Window
	Extensions bool // 是否出现 extensions 段（内容由插件按命名空间自取）
}

// DisplayName 展示名（name 空 = id）。
func (t *Task) DisplayName() string {
	if t == nil {
		return ""
	}
	if t.Name != "" {
		return t.Name
	}
	return t.ID
}

// IsReuse 是否任务专用会话模式。
func (t *Task) IsReuse() bool { return t.SessionMode == SessionReuse }

// RunRecord 一条运行/跳过记录（写入 runs/<id>/<日期>.jsonl）。
type RunRecord struct {
	RunID       string    `json:"run_id"`
	Trigger     string    `json:"trigger,omitempty"`
	TriggerKind string    `json:"trigger_kind,omitempty"`
	Depth       int       `json:"depth,omitempty"`
	Session     string    `json:"session,omitempty"`
	Action      string    `json:"action,omitempty"`
	Status      string    `json:"status"`
	Quiet       bool      `json:"quiet,omitempty"`
	Reason      string    `json:"reason,omitempty"`
	Error       string    `json:"error,omitempty"`
	CostUSD     float64   `json:"cost_usd,omitempty"`
	Summary     string    `json:"summary,omitempty"`
	StartedAt   time.Time `json:"started_at"`
	EndedAt     time.Time `json:"ended_at,omitempty"`
	Notify      string    `json:"notify,omitempty"`
}

// Notification result values stored in RunRecord.Notify.
const (
	NotifyStateSent        = "sent"
	NotifyStateSuppressed  = "suppressed"
	NotifyStateUnavailable = "unavailable"
)

// TriggerState 单个触发器的持久调度位置。
type TriggerState struct {
	// Sig 触发器指纹；定义变了（文件改了同一索引）就重算。
	Sig string `json:"sig,omitempty"`
	// BaseDue 未加抖动的计划时刻。
	BaseDue time.Time `json:"base_due,omitempty"`
	// DueAt 实际到点时刻（BaseDue + 抖动）。
	DueAt time.Time `json:"due_at,omitempty"`
	// OnceDone 一次性触发器已处理（跑过或跳过）。
	OnceDone bool `json:"once_done,omitempty"`
	// OnceExpired 加载时已过期（不报错，不触发）。
	OnceExpired bool `json:"once_expired,omitempty"`
}

// TaskState 单个任务的持久运行态（系统独占，不回写 .aqt）。
type TaskState struct {
	ReuseSession        string                   `json:"reuse_session,omitempty"`
	Paused              bool                     `json:"paused,omitempty"`
	PauseReason         string                   `json:"pause_reason,omitempty"`
	ConsecutiveFailures int                      `json:"consecutive_failures,omitempty"`
	LastStatus          string                   `json:"last_status,omitempty"`
	LastReason          string                   `json:"last_reason,omitempty"`
	LastError           string                   `json:"last_error,omitempty"`
	LastRunID           string                   `json:"last_run_id,omitempty"`
	LastTrigger         string                   `json:"last_trigger,omitempty"`
	LastAt              time.Time                `json:"last_at,omitempty"`
	HourKey             string                   `json:"hour_key,omitempty"`
	HourCount           int                      `json:"hour_count,omitempty"`
	DayKey              string                   `json:"day_key,omitempty"`
	DayCount            int                      `json:"day_count,omitempty"`
	DaySpentUSD         float64                  `json:"day_spent_usd,omitempty"`
	Triggers            map[string]*TriggerState `json:"triggers,omitempty"`
}

// State tasks/state.json 的形状。
type State struct {
	Version int                   `json:"version"`
	Tasks   map[string]*TaskState `json:"tasks"`
}

// PromptRequest 执行一次 prompt 动作的请求（服务侧已过闸）。
type PromptRequest struct {
	TaskID          string
	TaskName        string
	Profile         string
	RunID           string
	Trigger         string
	Signal          string
	Prompt          string
	SessionMode     string
	Title           string
	ExistingSession string // 手动 --session
	ReuseSession    string
	Perm            perm.Level
	Model           string
	Timeout         time.Duration
	Depth           int
	BudgetPerRunUSD float64
}

// ScriptRequest 执行一次 script 动作的请求。
type ScriptRequest struct {
	TaskID          string
	TaskName        string
	Profile         string
	RunID           string
	Trigger         string
	Signal          string
	ScriptPath      string
	SessionMode     string
	Title           string
	ExistingSession string
	ReuseSession    string
	Perm            perm.Level
	Model           string
	Timeout         time.Duration
	Depth           int
	BudgetPerRunUSD float64
	TaskDir         string
	Date            string
	Time            string
}

// GateRequest 执行一次 gate 预检的请求（不起模型轮）。
type GateRequest struct {
	TaskID   string
	Profile  string
	RunID    string
	Trigger  string
	Signal   string
	GatePath string
	TaskDir  string
	Date     string
	Time     string
}

// Outcome 一次动作执行的结果（Executor 填写；服务侧据此记审计与通知）。
type Outcome struct {
	Status    string // ok / failed / cancelled / skipped
	Session   string
	Recreated bool
	Quiet     bool
	Summary   string
	Error     string
	Reason    string // 失败原因码（如 budget_run / timeout）
	CostUSD   float64
	// Notify action=notify 直接通知的结果（sent / suppressed / unavailable）；空 = 由服务按通知口径决定。
	Notify string
}

// Executor 装配根提供的动作执行器：prompt 起模型轮、script 跑 .aqs、gate 跑预检。
type Executor interface {
	RunPrompt(ctx context.Context, req PromptRequest) Outcome
	RunScript(ctx context.Context, req ScriptRequest) Outcome
	RunGate(ctx context.Context, req GateRequest) (bool, string)
}

// RunOptions 手动 /task run 的选项。
type RunOptions struct {
	DryRun  bool
	Session string
}

// DryRunInfo /task run --dry-run 的结果（不执行）。
type DryRunInfo struct {
	TaskID          string
	RunID           string
	Trigger         string
	Action          string
	Prompt          string
	ScriptPath      string
	NotifyText      string
	SessionMode     string
	Title           string
	Perm            perm.Level
	EffectivePerm   perm.Level
	PermDowngraded  bool
	Model           string
	Timeout         time.Duration
	BudgetPerRunUSD float64
	GatePath        string
}

// TaskStatus 任务列表/详情用的状态快照。
type TaskStatus struct {
	ID             string
	Name           string
	Description    string
	Path           string
	Valid          bool
	LoadError      string
	Enabled        bool
	Paused         bool
	PauseReason    string
	Expired        bool
	Done           bool
	Running        bool
	Queued         bool
	Action         string
	SessionMode    string
	TZ             string
	Perm           perm.Level
	EffectivePerm  perm.Level
	PermDowngraded bool
	Model          string
	Timeout        time.Duration
	MaxPerHour     int
	MaxPerDay      int
	BudgetPerRun   float64
	BudgetPerDay   float64
	MaxFailures    int
	Until          time.Time
	NotifyWhen     string
	Gate           string
	Script         string
	Body           string
	WindowText     string
	QuietText      string
	Triggers       []TriggerStatus
	LastStatus     string
	LastReason     string
	LastError      string
	LastRunID      string
	LastAt         time.Time
	Failures       int
	Consecutive    int
	HourCount      int
	DayCount       int
	DaySpentUSD    float64
}

// TriggerStatus 单个触发器的展示快照。
type TriggerStatus struct {
	Kind    string
	Text    string
	Next    []time.Time
	Expired bool
	Done    bool
}

// CheckEntry /task check 的一行结论。
type CheckEntry struct {
	ID      string
	Path    string
	OK      bool
	Message string
}

// Entry 列表/详情一条：有效任务带状态；无效文件带校验错误。
type Entry struct {
	ID     string
	Status TaskStatus
}

// RunReply 手动 /task run 的即时回执。
type RunReply struct {
	Accepted bool
	RunID    string
	DryRun   *DryRunInfo
	Queued   bool
}
