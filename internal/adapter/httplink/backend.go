package httplink

import (
	"context"
	"errors"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
	"github.com/Tonyjh07/Aquarius/internal/port/wire"
)

// 后端返回的哨兵错误：连接层按 HTTP 状态码映射，不关心装配根内部细节。
var (
	// ErrSessionNotFound 目标会话不存在（已被删或从未创建）。
	ErrSessionNotFound = errors.New("httplink: session not found")
	// ErrSessionBusy 目标会话的上行队列已满：客户端稍后重试。
	ErrSessionBusy = errors.New("httplink: session busy")
	// ErrBadRequest 请求语义不允许（例如远程端试图切换服务器焦点）。
	ErrBadRequest = errors.New("httplink: bad request")
)

// ClientRef 一次请求所属的设备身份。ID 是客户端生成并持久化的稳定标识，Name 是可读
// 设备名快照，Platform 是 web / windows / linux / darwin 之类的粗分类。
type ClientRef struct {
	ID       string `json:"client_id"`
	Name     string `json:"name,omitempty"`
	Platform string `json:"platform,omitempty"`
}

// ParticipantInfo 会话参与者的对外投影。
type ParticipantInfo struct {
	DeviceID  string    `json:"device_id"`
	Name      string    `json:"name,omitempty"`
	FirstSeen time.Time `json:"first_seen"`
	LastSeen  time.Time `json:"last_seen"`
}

// SessionInfo 左栏会话行的后端来源。Current 由连接层按请求者的订阅补，不取全局焦点。
type SessionInfo struct {
	ID           conversation.ID
	Title        string
	UpdatedAt    time.Time
	Messages     int
	Busy         bool
	Participants []ParticipantInfo
}

// SnapshotData 后端能提供的会话事实：快照里的缓冲态（待答确认、在线客户端、序号、
// 流式草稿）由连接层补。
type SnapshotData struct {
	Session      conversation.ID
	Messages     []wire.Message
	Before       string
	HasMore      bool
	Status       *StatusView
	Settings     *SessionSettings
	Participants []ParticipantInfo
	// Env 运行环境视图（SRV4b；nil = 无环境子系统，界面不显示环境区）。
	Env *wire.EnvState
}

// TreeData 消息树只读视图与树编辑状态。
type TreeData struct {
	Graph      port.TreeGraph
	GraphOK    bool
	EditActive bool
	EditCount  int
}

// MessagePage 更早消息的一页（游标 before 为空 = 从最新往前取）。
type MessagePage struct {
	Messages []wire.Message
	Before   string
	HasMore  bool
}

// DeleteResult 删除会话的结果。Deleted=true 表示本次删除成功并应广播 session.deleted；
// Gone=true 表示服务器上已经没有这个会话（幂等重试或已被别端先删）。
type DeleteResult struct {
	Deleted bool `json:"deleted"`
	Gone    bool `json:"gone"`
}

// Backend 连接层对内核的全部依赖：按会话读写、会话管理、日志尾与确认留痕。
// 连接层不直接碰 store / sessionHost，多端路由与串行投递都在装配根实现。
type Backend interface {
	// Snapshot 取目标会话的可见尾部、设置、状态与参与者；session 为空时取任一可用会话。
	Snapshot(ctx context.Context, session conversation.ID) (SnapshotData, error)
	// Sessions 列出全部会话；available=false 表示服务器不提供多会话列表。
	Sessions(ctx context.Context) ([]SessionInfo, bool, error)
	// Tree 取目标会话的消息树与树编辑状态。
	Tree(ctx context.Context, session conversation.ID) (TreeData, error)
	// Node 取目标会话某个节点的正文全文。
	Node(ctx context.Context, session conversation.ID, id conversation.MessageID) (string, bool, error)
	// Messages 按游标取比 before 更早的一页消息。
	Messages(ctx context.Context, session conversation.ID, before conversation.MessageID, limit int) (MessagePage, error)
	// Submit 把一条已解析的输入投给目标会话的执行槽（串行、非阻塞）。
	Submit(ctx context.Context, session conversation.ID, in port.UserInput, client ClientRef) error
	// Cancel 请求停止目标会话当前这一轮；返回是否有轮次在跑。
	Cancel(ctx context.Context, session conversation.ID, client ClientRef) (bool, error)
	// Create 新建空会话，返回新 ID；不改变其他端的订阅或服务器焦点。
	Create(ctx context.Context, title string, client ClientRef) (conversation.ID, error)
	// Rename 修改目标会话标题。
	Rename(ctx context.Context, session conversation.ID, title string, client ClientRef) error
	// Delete 把目标会话移入回收站（幂等）。
	Delete(ctx context.Context, session conversation.ID, client ClientRef) (DeleteResult, error)
	// NoteConfirm 记录一次确认裁决的归属（审计/参与者）。
	NoteConfirm(ctx context.Context, session conversation.ID, tool string, allow bool, client ClientRef) error
	// LogTail 取运行日志尾部若干行。
	LogTail(lines int) (string, error)
}
