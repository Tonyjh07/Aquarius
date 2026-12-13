package port

import (
	"context"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
)

// Event UI 事件（联合类型）：DeltaEvent | ToolCallEvent | ToolResultEvent | CommittedEvent
// | ErrorEvent | NoticeEvent | HistoryEvent | ClearEvent | TextViewEvent | OpenViewEvent
// | CloseViewEvent。
type Event any

// DeltaEvent 流式增量，只进 UI 不进领域（D3）；MessageID 为 Turn 开始时预分配的关联 ID。
type DeltaEvent struct {
	MessageID conversation.MessageID `json:"message_id"`
	Delta     Delta                  `json:"delta"`
	// Summary 该增量属于压缩/摘要的生成流（不是回答）：前端借此把草稿标注成
	// 「正在生成摘要」，避免与普通回答流混淆。
	Summary bool `json:"summary,omitempty"`
}

// ToolCallEvent 模型发起工具调用。
type ToolCallEvent struct {
	MessageID conversation.MessageID `json:"message_id"`
	Call      tool.Call              `json:"call"`
}

// ToolResultEvent 工具执行回填。
type ToolResultEvent struct {
	Result tool.Result `json:"result"`
}

// CommittedEvent Turn 结束一次性提交的不可变节点。
type CommittedEvent struct {
	Message conversation.Message `json:"message"`
}

// HistoryEvent 启动恢复时的历史回放节点（D40/§7.4）：Message 为已提交节点，
// 前端按角色定稿渲染（与实时呈现同样式）；不属 Turn 流程——输出器装饰器（D28）
// 只认 CommittedEvent，故回放不会重复触发通知/TTS。
type HistoryEvent struct {
	Message conversation.Message `json:"message"`
}

// ClearEvent 清空转写区（D75）：UI 丢弃已呈现内容，后续 HistoryEvent 从空白铺开。
// /switch 切会话与 /new 新会话时发；非 CommittedEvent → 输出器装饰器（D28）no-op。
type ClearEvent struct{}

// ErrorEvent 错误上抛 UI。
//
// Err 不上线（`json:"-"`）：error 是接口，JSON 编不出内容也解不回来，直接编码只会得到
// 一个空对象，接收端连解码都失败。跨进程时由线格式层投影成 {message, transient}，
// 见 docs/aquarius-next-stage.md 的「事件线格式」。
type ErrorEvent struct {
	Err error `json:"-"`
}

// NoticeEvent 非错误提示（裁剪"已省略 k 条"、自动压缩触发等，D21/§7.1）。
//
// Attention 分两条路（D267）：false = **操作回执/状态**（已恢复、已切换、正在录音、
// 密钥冷却、降级到某家），呈现层把这条通知收进折叠条——一次操作一条，收起来只是一枚窄条；
// true = **改变了本轮上下文的预期**（压缩失败回退裁剪、硬保底截断），必须立刻看得见、
// 且留在转写里。判据是「事后回看有没有用」，不是「重不重要」。
type NoticeEvent struct {
	Text      string `json:"text"`
	Attention bool   `json:"attention,omitempty"`
}

// TextViewEvent 一份长文本投给只读次窗（§7.1）：Title 是窗内标题行，Text 是全文。
//
// 只为「铺不下」的内容存在——一份装配好的上下文、一份原始响应都动辄十几万字符，进转写区
// 要过 markdown 解析与逐行选区，而这些长文本的用途是逐字比对。前端有只读次窗就投进去，没有
// （行式界面）就忽略：调用方在发事件之前**已经把全文写进导出目录**，忽略该事件不会丢失信息。
type TextViewEvent struct {
	Title string `json:"title"`
	Text  string `json:"text"`
}

// OpenViewEvent 打开一个插件面板（plugin-guide.md §6：用户从命令或菜单打开为次窗）。
//
// 事件里只有「打开哪个」，没有内容：内容由前端拿 PluginViews 现取（拉模式）。所以有次窗的
// 前端（GUI）开窗渲染组件树，没有的前端（TUI）就地渲染成文本——同一条事件两种消费。
type OpenViewEvent struct {
	Plugin string `json:"plugin"`
	ViewID string `json:"view_id"`
}

// CloseViewEvent 关掉某个插件打开的面板（停用插件时发）。前端没有面板面就忽略。
type CloseViewEvent struct {
	Plugin string `json:"plugin"`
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
