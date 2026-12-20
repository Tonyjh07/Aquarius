// Package envwire 服务器与运行端之间的线协议（版本 v1）。
//
// 运行端主动连服务器：登记声明、开一条 SSE 长连接接收调用、结果与心跳经普通 POST 回传。
// 协议只表达调用与声明，不搬运领域节点；工具描述、参数 Schema 与风险档以服务器自己的
// 构建为准（运行端只申报工具名，申报是声明不是授权）。
package envwire

import "encoding/json"

// Version 协议版本；两端不一致拒绝登记。
const Version = 1

// 服务器 → 运行端的 SSE 事件类型。
const (
	EventCall   = "runtime.call"
	EventCancel = "runtime.cancel"
	EventPing   = "runtime.ping"
)

// RegisterRequest POST /runtime/register 的请求体。
type RegisterRequest struct {
	Protocol  int      `json:"protocol"`
	Build     string   `json:"build,omitempty"`
	EnvID     string   `json:"env_id"`
	Name      string   `json:"name"`
	Platform  string   `json:"platform,omitempty"`
	WorkDir   string   `json:"workdir,omitempty"`
	PathStyle string   `json:"path_style,omitempty"`
	Tools     []string `json:"tools,omitempty"`
}

// RegisterResponse 登记成功的响应；随后用 ConnID 打开 /runtime/events。
type RegisterResponse struct {
	ConnID      string `json:"conn_id"`
	HeartbeatMS int    `json:"heartbeat_ms"`
}

// Call 一次环境工具调用（服务器 → 运行端，SSE 下行）。
type Call struct {
	CallID    string          `json:"call_id"`
	Tool      string          `json:"tool"`
	Args      json.RawMessage `json:"args,omitempty"`
	Session   string          `json:"session,omitempty"`
	TimeoutMS int             `json:"timeout_ms,omitempty"`
	// WaitMS / AutoBackground 服务器侧 job_run 的有效等待上限与自动转后台策略
	// （SRV4b）：随调用下发，运行端不读自己的同名配置。
	WaitMS         int   `json:"wait_ms,omitempty"`
	AutoBackground *bool `json:"auto_background,omitempty"`
}

// Cancel 取消一次在途调用（尽力而为：超时/停止后发给运行端）。
type Cancel struct {
	CallID string `json:"call_id"`
	Reason string `json:"reason,omitempty"`
}

// Ping 服务器心跳帧（运行端看到流还活着；运行端另有上行心跳证明自己活着）。
type Ping struct {
	At int64 `json:"at"`
}

// Image 工具产出的图片寻址事实（与 domain/tool.ImageRef 同形）。
type Image struct {
	Hash string `json:"hash"`
	MIME string `json:"mime"`
	Name string `json:"name,omitempty"`
	Size int64  `json:"size,omitempty"`
}

// Result 运行端回传的调用结果（POST /runtime/result）。
type Result struct {
	ConnID  string  `json:"conn_id"`
	CallID  string  `json:"call_id"`
	OK      bool    `json:"ok"`
	Output  string  `json:"output,omitempty"`
	Err     string  `json:"err,omitempty"`
	ErrCode string  `json:"err_code,omitempty"`
	Images  []Image `json:"images,omitempty"`
	JobID   string  `json:"job_id,omitempty"`
}

// Heartbeat 运行端存活上报（POST /runtime/heartbeat）。
type Heartbeat struct {
	ConnID string `json:"conn_id"`
}

// Envelope SSE 数据帧：与 UI 的 wire.Envelope 分开，避免两类消费者共用一套事件词表。
type Envelope struct {
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"payload,omitempty"`
}
