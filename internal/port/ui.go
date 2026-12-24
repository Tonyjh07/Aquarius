package port

import (
	"context"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
)

// Event UI 事件（联合类型）：DeltaEvent | ToolCallEvent | ToolResultEvent | CommittedEvent
// | InjectPartEvent | ErrorEvent | NoticeEvent | HistoryEvent | ClearEvent | TextViewEvent
// | OpenViewEvent | CloseViewEvent | RefreshViewEvent。
//
// 每条事件都可以盖一个会话 ID（Session 字段，经 WithSession 盖、SessionOf 读）：装配根
// 在会话的出口套一层装饰器，界面据此只呈现焦点会话的内容。空值 = 非会话来源（启动提示、
// 插件级通知），这类事件不属于任何会话，任何按会话的过滤都该放行。
type Event any

// DeltaEvent 流式增量，只进 UI 不进领域（D3）；MessageID 为 Turn 开始时预分配的关联 ID。
type DeltaEvent struct {
	// Session 这条事件属于哪个会话（寻址字段，其余事件同义；下同不再重复注释）。
	Session   conversation.ID        `json:"session,omitempty"`
	MessageID conversation.MessageID `json:"message_id"`
	Delta     Delta                  `json:"delta"`
	// Summary 该增量属于压缩/摘要的生成流（不是回答）：前端借此把草稿标注成
	// 「正在生成摘要」，避免与普通回答流混淆。
	Summary bool `json:"summary,omitempty"`
}

// ToolCallEvent 模型发起工具调用。
type ToolCallEvent struct {
	Session   conversation.ID        `json:"session,omitempty"`
	MessageID conversation.MessageID `json:"message_id"`
	Call      tool.Call              `json:"call"`
}

// ToolResultEvent 工具执行回填。
type ToolResultEvent struct {
	Session conversation.ID `json:"session,omitempty"`
	Result  tool.Result     `json:"result"`
}

// CommittedEvent Turn 结束一次性提交的不可变节点。
type CommittedEvent struct {
	Session conversation.ID      `json:"session,omitempty"`
	Message conversation.Message `json:"message"`
}

// InjectPartEvent 轮内注入进入当前 assistant 缓冲（INJECT）：非持久化实时事件，
// 前端据此先铺只读注入块，最终以 CommittedEvent 节点内的 PartInject 为准。
type InjectPartEvent struct {
	Session   conversation.ID         `json:"session,omitempty"`
	MessageID conversation.MessageID  `json:"message_id"`
	Part      conversation.InjectPart `json:"part"`
}

// HistoryEvent 启动恢复时的历史回放节点（D40/§7.4）：Message 为已提交节点，
// 前端按角色定稿渲染（与实时呈现同样式）；不属 Turn 流程——输出器装饰器（D28）
// 只认 CommittedEvent，故回放不会重复触发通知/TTS。
type HistoryEvent struct {
	Session conversation.ID      `json:"session,omitempty"`
	Message conversation.Message `json:"message"`
}

// ClearEvent 清空转写区（D75）：UI 丢弃已呈现内容，后续 HistoryEvent 从空白铺开。
// /switch 切会话与 /new 新会话时发；非 CommittedEvent → 输出器装饰器（D28）no-op。
type ClearEvent struct {
	Session conversation.ID `json:"session,omitempty"`
}

// ErrorEvent 错误上抛 UI。
//
// Err 不上线（`json:"-"`）：error 是接口，JSON 编不出内容也解不回来，直接编码只会得到
// 一个空对象，接收端连解码都失败。跨进程时由线格式层投影成 {message, transient}，
// 见 docs/aquarius-next-stage.md 的「事件线格式」。
type ErrorEvent struct {
	Session conversation.ID `json:"session,omitempty"`
	Err     error           `json:"-"`
}

// NoticeEvent 非错误提示（裁剪"已省略 k 条"、自动压缩触发等，D21/§7.1）。
//
// Attention 分两条路（D267）：false = **操作回执/状态**（已恢复、已切换、正在录音、
// 密钥冷却、降级到某家），呈现层把这条通知收进折叠条——一次操作一条，收起来只是一枚窄条；
// true = **改变了本轮上下文的预期**（压缩失败回退裁剪、硬保底截断），必须立刻看得见、
// 且留在转写里。判据是「事后回看有没有用」，不是「重不重要」。
type NoticeEvent struct {
	Session   conversation.ID `json:"session,omitempty"`
	Text      string          `json:"text"`
	Source    string          `json:"source,omitempty"` // 来源归属（如 plugin:<name>）；空 = 宿主自身
	Attention bool            `json:"attention,omitempty"`
}

// TextViewEvent 一份长文本投给只读次窗（§7.1）：Title 是窗内标题行，Text 是全文。
//
// 只为「铺不下」的内容存在——一份装配好的上下文、一份原始响应都动辄十几万字符，进转写区
// 要过 markdown 解析与逐行选区，而这些长文本的用途是逐字比对。前端有只读次窗就投进去，没有
// （行式界面）就忽略：调用方在发事件之前**已经把全文写进导出目录**，忽略该事件不会丢失信息。
type TextViewEvent struct {
	Session conversation.ID `json:"session,omitempty"`
	Title   string          `json:"title"`
	Text    string          `json:"text"`
}

// OpenViewEvent 打开一个插件面板（plugin-guide.md §6：用户从命令或菜单打开为次窗）。
//
// 事件里只有「打开哪个」，没有内容：内容由前端拿 PluginViews 现取（拉模式）。所以有次窗的
// 前端（GUI）开窗渲染组件树，没有的前端（TUI）就地渲染成文本——同一条事件两种消费。
type OpenViewEvent struct {
	Session conversation.ID `json:"session,omitempty"`
	Plugin  string          `json:"plugin"`
	ViewID  string          `json:"view_id"`
}

// CloseViewEvent 关掉某个插件打开的面板（停用插件时发）。前端没有面板面就忽略。
type CloseViewEvent struct {
	Session conversation.ID `json:"session,omitempty"`
	Plugin  string          `json:"plugin"`
}

// RefreshViewEvent 插件请求重绘已打开的面板（PLGDX）：只标对应 (Plugin, ViewID) 的
// 已开窗在下一帧重新拉一帧，合并多次请求；不穿透到别的插件。
type RefreshViewEvent struct {
	Session conversation.ID `json:"session,omitempty"`
	Plugin  string          `json:"plugin"`
	ViewID  string          `json:"view_id"`
}

// WithSession 给事件盖上会话 ID（装配根的会话出口装饰器用）。
//
// 用值类型 switch 而不是接口方法：事件是纯数据，加一个「谁发的」字段不该给十一个类型
// 各挂一个 setter。id 为空或类型不认识时原样返回——新事件类型忘了登记，表现是「寻址
// 不到」而不是崩。
func WithSession(ev Event, id conversation.ID) Event {
	if id == "" {
		return ev
	}
	switch e := ev.(type) {
	case DeltaEvent:
		e.Session = id
		return e
	case ToolCallEvent:
		e.Session = id
		return e
	case ToolResultEvent:
		e.Session = id
		return e
	case CommittedEvent:
		e.Session = id
		return e
	case InjectPartEvent:
		e.Session = id
		return e
	case HistoryEvent:
		e.Session = id
		return e
	case ClearEvent:
		e.Session = id
		return e
	case ErrorEvent:
		e.Session = id
		return e
	case NoticeEvent:
		e.Session = id
		return e
	case TextViewEvent:
		e.Session = id
		return e
	case OpenViewEvent:
		e.Session = id
		return e
	case CloseViewEvent:
		e.Session = id
		return e
	case RefreshViewEvent:
		e.Session = id
		return e
	case EnvChangedEvent:
		e.Session = id
		return e
	}
	return ev
}

// SessionOf 事件属于哪个会话；空串 = 非会话来源（启动提示、插件级通知）。
func SessionOf(ev Event) conversation.ID {
	switch e := ev.(type) {
	case DeltaEvent:
		return e.Session
	case ToolCallEvent:
		return e.Session
	case ToolResultEvent:
		return e.Session
	case CommittedEvent:
		return e.Session
	case InjectPartEvent:
		return e.Session
	case HistoryEvent:
		return e.Session
	case ClearEvent:
		return e.Session
	case ErrorEvent:
		return e.Session
	case NoticeEvent:
		return e.Session
	case TextViewEvent:
		return e.Session
	case OpenViewEvent:
		return e.Session
	case CloseViewEvent:
		return e.Session
	case RefreshViewEvent:
		return e.Session
	case EnvChangedEvent:
		return e.Session
	}
	return ""
}

// Presenter 事件呈现端口。
type Presenter interface {
	Emit(ctx context.Context, ev Event) error
}

// Prompter 用户输入端口：文本、命令、多模态原始输入走同一入口。
type Prompter interface {
	Next(ctx context.Context) (UserInput, error)
}

// UserInput 一次用户输入。
type UserInput struct {
	Text    string    // "" = 命令
	Command *Command  // 斜杠命令
	Raw     *RawInput // 拖拽文件 / 粘贴图片 / 语音按钮走同一入口
	// Session 目标会话（多端路由用）：非空时投给该会话的执行槽，空 = 焦点会话。
	Session conversation.ID
	// Wake 空闲唤醒（D167）：后台任务完成等外部生产者敲醒会话，不是用户输入——
	// 内核据此只做驱动式排空（触发型注入自己跑一轮），不追加 user 节点。
	Wake bool
}

// Command 斜杠命令。
type Command struct {
	Name string
	Args []string
	// Attachments 结构化附件载荷（D188）：GUI 编辑态新增的附件以 port.Attachment 形态
	// 随命令送达——这样路径项与已入库贴图（无文件路径）走**同一条通道**，混排时次序才
	// 不会在两条追加路径之间被打乱；`--attach <路径>` 仍是纯文本界面（repl/TUI）的入口。
	// 目前仅 /edit 消费。
	Attachments []Attachment
}
