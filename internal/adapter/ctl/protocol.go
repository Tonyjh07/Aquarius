package ctl

import (
	"context"
	"time"
)

// 控制台协议版本：JSON 行里不带版本字段，这一版只有一个形态；响应结构变化时随包一起改。
// 本包只定义终端控制台与运行实例之间的本地协议，不承载流式 token。

// Request 一条控制台请求（一行 JSON）。
type Request struct {
	ID   int64  `json:"id,omitempty"`
	Cmd  string `json:"cmd"`
	Args Args   `json:"args,omitempty"`
}

// Args 所有动词共用的参数袋：不同动词只读自己关心的字段，缺省值为零。
type Args struct {
	Since   uint64 `json:"since,omitempty"`
	WaitMS  int64  `json:"wait_ms,omitempty"`
	ID      string `json:"id,omitempty"`
	Text    string `json:"text,omitempty"`
	Reason  string `json:"reason,omitempty"`
	Persist bool   `json:"persist,omitempty"`
	Session string `json:"session,omitempty"`
	// Sub / DryRun / Limit 供 task 动词组使用（其余动词忽略）。
	Sub    string `json:"sub,omitempty"`
	DryRun bool   `json:"dry_run,omitempty"`
	Limit  int    `json:"limit,omitempty"`
}

// Response 一条控制台响应（一行 JSON）。
type Response struct {
	ID    int64  `json:"id,omitempty"`
	OK    bool   `json:"ok"`
	Data  any    `json:"data,omitempty"`
	Error string `json:"error,omitempty"`
}

// Status 运行实例的概览快照。
type Status struct {
	Version  string `json:"version"`
	Role     string `json:"role"`
	Profile  string `json:"profile,omitempty"`
	Session  string `json:"session,omitempty"`
	Title    string `json:"title,omitempty"`
	Model    string `json:"model,omitempty"`
	Level    string `json:"level,omitempty"`
	Busy     bool   `json:"busy,omitempty"`
	Sessions int    `json:"sessions"`
	Pending  int    `json:"pending"`
	Cursor   uint64 `json:"cursor"`
	Socket   string `json:"socket,omitempty"`
}

// SessionInfo 一个会话的摘要行。
type SessionInfo struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Messages  int       `json:"messages"`
	UpdatedAt time.Time `json:"updated_at"`
	Current   bool      `json:"current,omitempty"`
	Busy      bool      `json:"busy,omitempty"`
}

// SessionsResult 会话列表。
type SessionsResult struct {
	Current  string        `json:"current,omitempty"`
	Sessions []SessionInfo `json:"sessions"`
}

// SessionResult 单个会话的详情。
type SessionResult struct {
	SessionInfo
	Model         string `json:"model,omitempty"`
	Level         string `json:"level,omitempty"`
	ContextTokens int    `json:"context_tokens,omitempty"`
	ContextMax    int    `json:"context_max,omitempty"`
}

// Pending 一条挂起中的确认。
type Pending struct {
	ID         string    `json:"id"`
	Session    string    `json:"session,omitempty"`
	Tool       string    `json:"tool,omitempty"`
	Target     string    `json:"target,omitempty"`
	Prompt     string    `json:"prompt"`
	CanPersist bool      `json:"can_persist,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
}

// PendingResult 挂起确认清单。
type PendingResult struct {
	Pending []Pending `json:"pending"`
}

// SendResult 投递一条输入的结果。
type SendResult struct {
	Delivered bool   `json:"delivered"`
	Queued    int    `json:"queued"`
	Session   string `json:"session,omitempty"`
}

// CancelResult 停止当前轮的结果。
type CancelResult struct {
	Session   string `json:"session,omitempty"`
	Cancelled bool   `json:"cancelled"`
}

// ReloadResult 重读配置或插件目录后的回执。
type ReloadResult struct {
	Message string `json:"message"`
}

// StopResult 优雅关闭请求的回执。
type StopResult struct {
	Stopping bool `json:"stopping"`
}

// QuotaResult 当前会话的用量快照。
type QuotaResult struct {
	ContextTokens int  `json:"context_tokens"`
	ContextMax    int  `json:"context_max"`
	Exact         bool `json:"exact"`
	SumIn         int  `json:"sum_in"`
	SumOut        int  `json:"sum_out"`
	LastIn        int  `json:"last_in"`
	LastOut       int  `json:"last_out"`
}

// EnvResult 运行环境事实。
type EnvResult struct {
	Version string `json:"version"`
	GOOS    string `json:"goos"`
	GOARCH  string `json:"goarch"`
	Profile string `json:"profile,omitempty"`
	DataDir string `json:"data_dir,omitempty"`
	Socket  string `json:"socket,omitempty"`
}

// Event 控制台事件流水中的一条记录。流式增量不进入流水：控制台不接流式。
type Event struct {
	Seq     uint64    `json:"seq"`
	Time    time.Time `json:"time"`
	Kind    string    `json:"kind"`
	Session string    `json:"session,omitempty"`
	Role    string    `json:"role,omitempty"`
	Tool    string    `json:"tool,omitempty"`
	Status  string    `json:"status,omitempty"`
	Text    string    `json:"text,omitempty"`
}

// EventsResult 一次事件拉取的结果。Gap 非零表示游标之后已有事件被环形缓冲挤掉。
type EventsResult struct {
	Cursor uint64  `json:"cursor"`
	Events []Event `json:"events"`
	Gap    uint64  `json:"gap,omitempty"`
}

// Backend 装配根实现的控制面。所有写操作都走内核已有的执行路径，不另起一套会话逻辑。
type Backend interface {
	Status(ctx context.Context) (Status, error)
	Sessions(ctx context.Context) (SessionsResult, error)
	Session(ctx context.Context, id string) (SessionResult, error)
	Pending(ctx context.Context) (PendingResult, error)
	Confirm(ctx context.Context, id string, persist bool) error
	Deny(ctx context.Context, id, reason string) error
	Send(ctx context.Context, text string) (SendResult, error)
	Cancel(ctx context.Context, session string) (CancelResult, error)
	Reload(ctx context.Context) (ReloadResult, error)
	Stop(ctx context.Context) (StopResult, error)
	Events(ctx context.Context, since uint64, wait time.Duration) (EventsResult, error)
	Quota(ctx context.Context) (QuotaResult, error)
	Env(ctx context.Context) (EnvResult, error)
	Goal(ctx context.Context, text string) (SendResult, error)
	Agent(ctx context.Context, text string) (SendResult, error)
	// Task 主动任务管理动词组（AUTO）：与 /task 命令共用同一路子命令解析。
	Task(ctx context.Context, args Args) (string, error)
}
