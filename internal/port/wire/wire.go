// Package wire 服务器与客户端之间的事件线格式（协议版本 v1）。
//
// 与 pluginapi 是两个稳定级：这里只表达「渲染需要什么」，不引用领域节点、不搬运
// port.Event 的联合类型。跨进程传的是投影后的中性形状，字段只增不改（同一版本内）。
//
// 三件事在这里定死（docs/aquarius-next-stage.md §9.3）：
//   - ErrorEvent 的 error 投影成 {code, message, transient}——跨进程之后哨兵值不存在，
//     「这是不是瞬时错误」只能由发送端回答；
//   - 一条事件一个 JSON 信封（Envelope），带自增序号与会话 ID，客户端据此排序与过滤；
//   - 大帧切块：单块 JSON 有上限，超出按块下发，接收端按 id 拼回去（SSE 与将来本机
//     socket 共用同一套切块规则）。
package wire

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"unicode/utf8"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// Version 协议版本（`?v=1`）。同一版本内字段只增不改。
const Version = 1

// 事件类型名（Envelope.Type）：小写下划线，客户端按它分派。
const (
	TypeDelta       = "delta"
	TypeToolCall    = "tool_call"
	TypeToolResult  = "tool_result"
	TypeCommitted   = "committed"
	TypeHistory     = "history"
	TypeInjectPart  = "inject_part"
	TypeClear       = "clear"
	TypeError       = "error"
	TypeNotice      = "notice"
	TypeTextView    = "text_view"
	TypeOpenView    = "open_view"
	TypeCloseView   = "close_view"
	TypeRefreshView = "refresh_view"
	TypeHandshake   = "hello"
	TypeConfirmAsk  = "confirm.request"
	TypeConfirmDone = "confirm.resolved"
	TypeSessions    = "sessions"
	TypeSessionGone = "session.deleted"
	TypeEnv         = "env"
	TypeBye         = "bye"
)

// Envelope 一条下行事件的外壳。Payload 是已编码的 JSON 值（RawMessage 只当 JSON 用，
// 不当字节比：编码器会转义 `<`、`&`，还会重排空白）。
type Envelope struct {
	Seq     int64           `json:"seq"`
	Session string          `json:"session,omitempty"`
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"payload,omitempty"`
}

// Delta 流式增量。
type Delta struct {
	MessageID string `json:"message_id"`
	Text      string `json:"text"`
	// Summary 这段增量属于摘要生成，不是回答。
	Summary bool `json:"summary,omitempty"`
	// Reasoning 这段增量是思维链（port.Delta.Reasoning）。前端要能把它和正文分开：
	// 混在一起显示，推理文字就被读成了回答。
	Reasoning bool `json:"reasoning,omitempty"`
}

// ToolCall 一次工具调用。
type ToolCall struct {
	MessageID string          `json:"message_id"`
	Name      string          `json:"name"`
	Args      json.RawMessage `json:"args,omitempty"`
}

// ToolResult 一次工具回填。
type ToolResult struct {
	CallID string `json:"call_id,omitempty"`
	OK     bool   `json:"ok"`
	Output string `json:"output,omitempty"`
	// Omitted 被摘掉的字节数（0 = 原样）。线上只走头尾，见 ClipOutput。
	Omitted int    `json:"omitted,omitempty"`
	Err     string `json:"err,omitempty"`
}

// Part 渲染用的分片子集：只给文本与工具摘要，附件带引用不搬字节。
type Part struct {
	Kind       string      `json:"kind"`
	Text       string      `json:"text,omitempty"`
	Transcript string      `json:"transcript,omitempty"`
	Ref        string      `json:"ref,omitempty"`
	Tool       *ToolPart   `json:"tool,omitempty"`
	Inject     *InjectPart `json:"inject,omitempty"`
}

// InjectPart 轮内注入分片（INJECT）：来源、信任域与可读载荷分片。
type InjectPart struct {
	Source string `json:"source"`
	Trust  string `json:"trust,omitempty"`
	Parts  []Part `json:"parts,omitempty"`
}

// Inject 实时注入分片事件（inject_part）：进入当前 assistant 缓冲时先下发，
// 最终仍以 committed/history 节点里的同一分片为准。
type Inject struct {
	MessageID string `json:"message_id"`
	InjectPart
}

// ToolPart 工具分片的摘要（渲染用：名字、是否成功、回填文本）。
type ToolPart struct {
	Name    string          `json:"name,omitempty"`
	Args    json.RawMessage `json:"args,omitempty"`
	OK      bool            `json:"ok"`
	Output  string          `json:"output,omitempty"`
	Omitted int             `json:"omitted,omitempty"`
	Err     string          `json:"err,omitempty"`
}

// Message 已提交节点的渲染子集（不搬领域节点，只搬渲染字段）。
type Message struct {
	ID      string `json:"id"`
	Role    string `json:"role"`
	Outcome string `json:"outcome,omitempty"`
	Parts   []Part `json:"parts,omitempty"`
}

// Error 错误投影：code 给界面分类，message 给人看，transient 由发送端判定。
type Error struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	Transient bool   `json:"transient,omitempty"`
}

// Notice 非错误提示。
type Notice struct {
	Text      string `json:"text"`
	Source    string `json:"source,omitempty"`
	Attention bool   `json:"attention,omitempty"`
}

// TextView 只读长文本。
type TextView struct {
	Title string `json:"title"`
	Text  string `json:"text"`
}

// OpenView / CloseView 插件面板的开与关。
type OpenView struct {
	Plugin string `json:"plugin"`
	ViewID string `json:"view_id"`
}

// CloseView 关掉某个面板。
type CloseView struct {
	Plugin string `json:"plugin"`
}

// RefreshView 请求重绘某个已打开的面板。
type RefreshView struct {
	Plugin string `json:"plugin"`
	ViewID string `json:"view_id"`
}

// EnvRef 当前绑定的运行环境（确认请求与快照共用的最小形状）。
type EnvRef struct {
	ID       string `json:"id"`
	Name     string `json:"name,omitempty"`
	Platform string `json:"platform,omitempty"`
	WorkDir  string `json:"workdir,omitempty"`
	Online   bool   `json:"online"`
}

// EnvInfo 一个已知环境（快照里的可选清单）。
type EnvInfo struct {
	ID        string   `json:"id"`
	Name      string   `json:"name,omitempty"`
	Platform  string   `json:"platform,omitempty"`
	WorkDir   string   `json:"workdir,omitempty"`
	PathStyle string   `json:"path_style,omitempty"`
	Tools     []string `json:"tools,omitempty"`
	Online    bool     `json:"online"`
}

// EnvState 会话环境视图：绑定为空时 Binding=nil（Chosen 表示用户/自动已定过）。
// 事件里只填 Binding/Chosen；快照另带 Environments 清单。
type EnvState struct {
	Binding      *EnvRef   `json:"binding,omitempty"`
	Chosen       bool      `json:"chosen,omitempty"`
	Environments []EnvInfo `json:"environments,omitempty"`
}

// EnvRefOf 端口绑定 → 线形状；空绑定返回 nil。
func EnvRefOf(b port.EnvBinding) *EnvRef {
	if b.ID == "" && b.Name == "" {
		return nil
	}
	return &EnvRef{ID: b.ID, Name: b.Name, Platform: b.Platform, WorkDir: b.WorkDir, Online: b.Online}
}

// ConfirmRequest 确认请求（confirm.request）。
type ConfirmRequest struct {
	RequestID  string `json:"request_id"`
	Tool       string `json:"tool,omitempty"`
	Target     string `json:"target,omitempty"`
	Prompt     string `json:"prompt"`
	CanPersist bool   `json:"can_persist,omitempty"`
	// Origin 来源：tool / command / acpgate（客户端只用来分组，不参与判定）。
	Origin string `json:"origin,omitempty"`
	// Session 这条确认属于哪个会话（多会话工作台据此把确认归到对应行，不抢焦点）。
	Session string `json:"session,omitempty"`
	// Env 这条确认对应的执行环境（服务器环境工具；本地模式省略）。
	Env *EnvRef `json:"env,omitempty"`
}

// ConfirmResolved 确认裁决（confirm.resolved）：先答者生效，其余端据此关窗。
type ConfirmResolved struct {
	RequestID string `json:"request_id"`
	Allow     bool   `json:"allow"`
	Persist   bool   `json:"persist,omitempty"`
	Level     string `json:"level,omitempty"`
	// By 裁决设备名（空 = 服务器自身，例如停止导致的取消）。
	By string `json:"by,omitempty"`
	// ByID 裁决设备的稳定标识（客户端首次生成的 client_id）。
	ByID string `json:"by_id,omitempty"`
	// Note 人读的一句话（例如「已在某设备上批准」的补充说明）。
	Note string `json:"note,omitempty"`
	// Session 裁决所属会话（与请求上的 Session 对应）。
	Session string `json:"session,omitempty"`
	// Env 裁决对应的执行环境（与请求上的 Env 一致）。
	Env *EnvRef `json:"env,omitempty"`
}

// Hello 握手：连上 /events 后第一帧，带连接 ID 与协议版本。
type Hello struct {
	ClientID string `json:"client_id"`
	DeviceID string `json:"device_id,omitempty"`
	Name     string `json:"name,omitempty"`
	Version  int    `json:"version"`
	Session  string `json:"session,omitempty"`
	Seq      int64  `json:"seq"`
}

// SessionDeleted 会话被删除时广播的全局事件；订阅该会话的连接据此改看下一条或空态。
type SessionDeleted struct {
	Session string `json:"session"`
	Reason  string `json:"reason,omitempty"`
}

// Bye 服务端关闭下行流。
type Bye struct {
	Reason string `json:"reason,omitempty"`
}

// Envelope 由事件构造：不认识的事件类型返回 ok=false（调用方跳过，不当错误）。
func FromEvent(seq int64, ev port.Event) (env Envelope, ok bool, err error) {
	build := func(typ string, payload any) (Envelope, bool, error) {
		raw, mErr := json.Marshal(payload)
		if mErr != nil {
			return Envelope{}, false, mErr
		}
		return Envelope{Seq: seq, Session: string(port.SessionOf(ev)), Type: typ, Payload: raw}, true, nil
	}
	switch e := ev.(type) {
	case port.DeltaEvent:
		return build(TypeDelta, Delta{MessageID: string(e.MessageID), Text: e.Delta.Text, Summary: e.Summary, Reasoning: e.Delta.Reasoning})
	case *port.DeltaEvent:
		return build(TypeDelta, Delta{MessageID: string(e.MessageID), Text: e.Delta.Text, Summary: e.Summary, Reasoning: e.Delta.Reasoning})
	case port.ToolCallEvent:
		return build(TypeToolCall, ToolCall{MessageID: string(e.MessageID), Name: e.Call.Name, Args: e.Call.Args})
	case *port.ToolCallEvent:
		return build(TypeToolCall, ToolCall{MessageID: string(e.MessageID), Name: e.Call.Name, Args: e.Call.Args})
	case port.ToolResultEvent:
		out, omitted := ClipOutput(e.Result.Output)
		return build(TypeToolResult, ToolResult{CallID: string(e.Result.CallID), OK: e.Result.OK, Output: out, Omitted: omitted, Err: e.Result.Err})
	case *port.ToolResultEvent:
		out, omitted := ClipOutput(e.Result.Output)
		return build(TypeToolResult, ToolResult{CallID: string(e.Result.CallID), OK: e.Result.OK, Output: out, Omitted: omitted, Err: e.Result.Err})
	case port.InjectPartEvent:
		return build(TypeInjectPart, Inject{
			MessageID:  string(e.MessageID),
			InjectPart: InjectPart{Source: e.Part.Source, Trust: string(e.Part.Trust), Parts: projectParts(e.Part.Parts)},
		})
	case *port.InjectPartEvent:
		return build(TypeInjectPart, Inject{
			MessageID:  string(e.MessageID),
			InjectPart: InjectPart{Source: e.Part.Source, Trust: string(e.Part.Trust), Parts: projectParts(e.Part.Parts)},
		})
	case port.CommittedEvent:
		return build(TypeCommitted, ProjectMessage(e.Message))
	case *port.CommittedEvent:
		return build(TypeCommitted, ProjectMessage(e.Message))
	case port.HistoryEvent:
		return build(TypeHistory, ProjectMessage(e.Message))
	case *port.HistoryEvent:
		return build(TypeHistory, ProjectMessage(e.Message))
	case port.ClearEvent, *port.ClearEvent:
		return build(TypeClear, struct{}{})
	case port.ErrorEvent:
		return build(TypeError, ProjectError(e.Err))
	case *port.ErrorEvent:
		return build(TypeError, ProjectError(e.Err))
	case port.NoticeEvent:
		return build(TypeNotice, Notice{Text: e.Text, Source: e.Source, Attention: e.Attention})
	case *port.NoticeEvent:
		return build(TypeNotice, Notice{Text: e.Text, Source: e.Source, Attention: e.Attention})
	case port.TextViewEvent:
		return build(TypeTextView, TextView{Title: e.Title, Text: e.Text})
	case *port.TextViewEvent:
		return build(TypeTextView, TextView{Title: e.Title, Text: e.Text})
	case port.OpenViewEvent:
		return build(TypeOpenView, OpenView{Plugin: e.Plugin, ViewID: e.ViewID})
	case *port.OpenViewEvent:
		return build(TypeOpenView, OpenView{Plugin: e.Plugin, ViewID: e.ViewID})
	case port.CloseViewEvent:
		return build(TypeCloseView, CloseView{Plugin: e.Plugin})
	case *port.CloseViewEvent:
		return build(TypeCloseView, CloseView{Plugin: e.Plugin})
	case port.RefreshViewEvent:
		return build(TypeRefreshView, RefreshView{Plugin: e.Plugin, ViewID: e.ViewID})
	case *port.RefreshViewEvent:
		return build(TypeRefreshView, RefreshView{Plugin: e.Plugin, ViewID: e.ViewID})
	case port.EnvChangedEvent:
		return build(TypeEnv, EnvState{Binding: EnvRefOf(e.Binding), Chosen: e.Chosen})
	case *port.EnvChangedEvent:
		return build(TypeEnv, EnvState{Binding: EnvRefOf(e.Binding), Chosen: e.Chosen})
	}
	return Envelope{}, false, nil
}

// ProjectMessage 领域节点 → 渲染子集。
//
// 附件只带引用（`ref:<id>`），字节走附件端点取：一条十万字符的节点是 300 KB，
// 快照与增量都不该背着它跑。工具输出同理，只留头尾（ClipOutput）。
func ProjectMessage(m conversation.Message) Message {
	out := Message{ID: string(m.ID), Role: string(m.Role), Outcome: string(m.Outcome)}
	out.Parts = projectParts(m.Content)
	return out
}

// projectParts 领域分片列表 → 线上渲染分片（节点正文与注入载荷共用一套规则）。
func projectParts(parts []conversation.Part) []Part {
	out := make([]Part, 0, len(parts))
	for _, p := range parts {
		wp := Part{Kind: string(p.Kind), Text: p.Text, Transcript: p.Transcript}
		if p.Ref != nil {
			wp.Ref = "ref:" + p.Ref.Hash
		}
		if p.Tool != nil {
			wp.Tool = &ToolPart{Name: p.Tool.Name, Args: p.Tool.Args}
			if r := p.Tool.Result; r != nil {
				wp.Tool.OK = r.OK
				wp.Tool.Output, wp.Tool.Omitted = ClipOutput(r.Output)
				wp.Tool.Err = r.Err
			}
		}
		if p.Inject != nil {
			wp.Inject = &InjectPart{
				Source: p.Inject.Source, Trust: string(p.Inject.Trust),
				Parts: projectParts(p.Inject.Parts),
			}
		}
		out = append(out, wp)
	}
	return out
}

// 工具输出在线上只走头尾。这两段是实测的放大源头：一次 100 KB 的输出会被
// tool_result 与 committed 各搬一遍，超过切块阈值还要 base64 再涨三成。
const (
	outputHead = 8 << 10
	outputTail = 4 << 10
)

// ClipOutput 工具输出 → 线上形状：超长时留头 8 KiB 与尾 4 KiB，中间记成省略字节数。
//
// 两头都留是因为读者要两件不同的事：头是「跑了什么」，尾是「最后怎么收场」（退出码、
// 报错末行常在末尾）。切点退回 rune 边界——线上按字符串传输，半个字符会被编码成
// 替换字符，客户端显示成乱码比省略更糟。
func ClipOutput(s string) (text string, omitted int) {
	if len(s) <= outputHead+outputTail {
		return s, 0
	}
	head := s[:outputHead]
	for len(head) > 0 && !utf8.RuneStart(s[len(head)]) {
		head = head[:len(head)-1]
	}
	tail := s[len(s)-outputTail:]
	for len(tail) < len(s) && !utf8.RuneStart(tail[0]) {
		tail = tail[1:]
	}
	// 头尾接上（只超出阈值一点点）时不摘：省下的那段还不如省略标记本身长。
	if len(head)+len(tail) >= len(s) {
		return s, 0
	}
	return head + "\n…\n" + tail, len(s) - len(head) - len(tail)
}

// ProjectError 错误 → 线格式投影。nil 也给出一个可解码的形状（客户端不必判空）。
func ProjectError(err error) Error {
	if err == nil {
		return Error{Code: "none", Message: ""}
	}
	e := Error{Code: "error", Message: err.Error(), Transient: transient(err)}
	switch {
	case errors.Is(err, context.Canceled):
		e.Code = "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		e.Code = "timeout"
		e.Transient = true
	}
	return e
}

// transient 判断错误是否瞬时。除上下文超时外，只认适配器显式声明的接口——
// 文本匹配错误消息在跨进程之后同样不可靠，判据必须来自发送端。
func transient(err error) bool {
	var t interface{ Transient() bool }
	if errors.As(err, &t) {
		return t.Transient()
	}
	return false
}

// Chunk 一个切块（大帧拆分后的单片）。Data 为 base64：JSON 里塞原文字节要走
// UTF-8 校验，二进制安全的编解码更省心。
type Chunk struct {
	ID   string `json:"id"`
	Part int    `json:"i"`
	Of   int    `json:"n"`
	Data string `json:"b"`
}

// MaxChunk 单块原始字节上限。SSE 的 data 行与中间层都有限制，留足余量。
const MaxChunk = 32 << 10

// Split 把一帧 JSON 切成若干块（不超上限时返回 1 块）。id 由调用方给（同一帧的块共用一个）。
func Split(id string, body []byte) ([]Chunk, error) {
	if id == "" {
		return nil, fmt.Errorf("wire: chunk needs an id")
	}
	n := (len(body) + MaxChunk - 1) / MaxChunk
	if n == 0 {
		n = 1
	}
	out := make([]Chunk, 0, n)
	for i := 0; i < n; i++ {
		lo := i * MaxChunk
		hi := lo + MaxChunk
		if hi > len(body) {
			hi = len(body)
		}
		out = append(out, Chunk{ID: id, Part: i, Of: n, Data: base64.StdEncoding.EncodeToString(body[lo:hi])})
	}
	return out, nil
}

// Join 把同一 id 的块拼回原帧。缺块、编号冲突、超界都报错。
func Join(chunks []Chunk) ([]byte, error) {
	if len(chunks) == 0 {
		return nil, fmt.Errorf("wire: no chunks")
	}
	n := chunks[0].Of
	body := make([][]byte, n)
	seen := make([]bool, n)
	for _, c := range chunks {
		if c.ID != chunks[0].ID || c.Of != n || c.Part < 0 || c.Part >= n {
			return nil, fmt.Errorf("wire: inconsistent chunk set")
		}
		raw, err := base64.StdEncoding.DecodeString(c.Data)
		if err != nil {
			return nil, fmt.Errorf("wire: bad chunk data: %w", err)
		}
		if seen[c.Part] {
			return nil, fmt.Errorf("wire: duplicate chunk %d", c.Part)
		}
		seen[c.Part] = true
		body[c.Part] = raw
	}
	var out []byte
	for i, part := range body {
		if !seen[i] {
			return nil, fmt.Errorf("wire: missing chunk %d", i)
		}
		out = append(out, part...)
	}
	return out, nil
}

// tool 引用只为让本文件的类型与 domain/tool 保持同一字段口径（编译期检查）。
var _ = tool.Result{}
