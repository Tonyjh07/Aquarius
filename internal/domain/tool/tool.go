// Package tool 定义工具调用的领域值对象：Spec（工具规格）、Call（模型发起的调用）、Result（执行回填）。
//
// 本包属于领域层：零第三方依赖、不引用任何端口；被 conversation（tool 消息承载调用与结果）
// 与 port（Tool/ToolRunner 契约）共同引用。值对象创建后只读。
package tool

import "encoding/json"

// CallID 工具调用标识，由模型流式分片聚合（app 层 ToolCallAssembler）后确定。
// 在整棵树内唯一；tool 结果节点以这个标识做"存在性引用"（§4.1 不变量 2）。
type CallID string

// Risk 工具风险等级；与 capability 权限判定取更严者（§9）。
type Risk int

const (
	// Safe 无需确认即可执行。
	Safe Risk = iota
	// Confirm 执行前须经 Confirmer 逐次确认（写文件、执行命令等）。
	Confirm
	// Inert 无外部副作用的会话内动作（思考、等待、提问）：不触达外部状态，
	// 最严的 always-ask 档也不确认——否则「先确认才能提问」之类的门没有意义。
	Inert
)

// String 实现 fmt.Stringer。
func (r Risk) String() string {
	switch r {
	case Safe:
		return "safe"
	case Confirm:
		return "confirm"
	case Inert:
		return "inert"
	default:
		return "unknown"
	}
}

// Spec 工具规格，同时是装入 Prompt 的工具声明。
type Spec struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Schema      json.RawMessage `json:"schema,omitempty"` // 参数的 JSON Schema
	Risk        Risk            `json:"risk"`
	// Describe 确认摘要（可选）：把参数提炼成用户能判断的一句话，供 Risk=Ask 的确认提示用。
	//
	// 为什么需要：默认提示把原始参数压成一行截到 160 字，参数里有长文本（delegate 的 task）
	// 时，真正该看的字段会被挤出去——用户「看得见要允许什么」这件事必须由工具自己保证。
	// 返回空串 = 退回默认提示。该字段**不进协议声明**（不是 Schema 的一部分），也不许有副作用。
	Describe func(args json.RawMessage) string `json:"-"`
}

// NoArgsSchema 无参工具的参数 Schema（单一事实源）。
//
// 三处必须同形：工具自己声明、适配器对空 Schema 的兜底、能力探测的探针工具——各自
// 手写会让「没有参数」在不同端点上长成不同样子。**刻意不加 `additionalProperties:
// false`**：任何调用都可带保留参数 `timeout_sec`（§4.3），声明成封闭对象会把
// 一条合法调用写成 off-schema。
var NoArgsSchema = json.RawMessage(`{"type":"object","properties":{}}`)

// Call 模型发起的一次工具调用。Args 为模型产出的原始 JSON 参数对象，创建后只读。
type Call struct {
	ID   CallID          `json:"id"`
	Name string          `json:"name"`
	Args json.RawMessage `json:"args,omitempty"`
}

// Result 一次工具执行的回填结果，由 tool 角色节点承载。
// 失败照常回填（OK=false），让模型自行决定重试或改道（§10）；
// Output/Err 均为不可信数据，只渲染不执行（§9）。
type Result struct {
	CallID CallID `json:"call_id"`
	OK     bool   `json:"ok"`
	Output string `json:"output,omitempty"` // 结果文本，已按 tool_output_chars 裁剪
	Err    string `json:"err,omitempty"`    // 失败原因文本
	// Images 本次调用产出的图片引用（D169）：字节进附件库，这里只留寻址所需的最小事实。
	// 不直接引 conversation.BlobRef——domain/tool 不 import conversation（依赖方向）。
	Images []ImageRef `json:"images,omitempty"`
	// Fallback 建议改走别的路径时填目标地址（D310）：web_fetch 本地抓不到正文
	// （反爬、要渲染、正文过短）时填该 URL，装配层据此在这一轮把请求切到服务端路径。
	// 空 = 结果可用，不需要另想办法。
	//
	// 由工具自己声明而不是让装配层解析结果文本：工具知道为什么没抓到，解析文案只会
	// 把一句提示语的措辞变成契约。
	Fallback string `json:"fallback,omitempty"`
	// JobID 关联任务 ID：job_run / job_wait 在回执里带出，随工具分片落盘（ToolPart.JobID）。
	// 只是宿主侧的关联键，不进入模型可见的输出文本。
	JobID string `json:"job_id,omitempty"`
}

// ImageRef 工具产出的图片引用（内容寻址，D169）：装配时经 AttachmentStore 取字节，
// 投影为一段 tool 应答之后的一条 user 消息（OpenAI 兼容端点的 tool 角色不收图片块，
// 且必须排在全部应答之后，否则一轮多次带图调用会被判 tool_calls 未应答）。
type ImageRef struct {
	Hash string `json:"hash"`
	MIME string `json:"mime"`
	Name string `json:"name,omitempty"`
	Size int64  `json:"size,omitempty"`
}
