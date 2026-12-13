package port

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
)

// PromptKind 装配后内容分片的种类（D227）。与树上的 conversation.PartKind 不是同一套取值：
// 领域侧含 doc / thinking 这类「树上怎么存」的区分，投影到模型请求只剩 text 与 image
// （thinking 走消息级 Reasoning，doc 已在前置摄取阶段拍平成 text）。
type PromptKind string

const (
	PromptText  PromptKind = "text"
	PromptImage PromptKind = "image"
	// PromptFile 服务端文件引用（D315）：doc 分片带 file_id 且 `files` 能力位生效时发出，
	// openai-chat wire 映射为 `{"type":"file","file_id":…}`；其余协议不认这一档，装配层
	// 直接不给（降级走 PromptText）。
	PromptFile PromptKind = "file"
)

// PromptRole 装配后一条消息的角色（D227）。tool 仅为 **API 投影概念**（OpenAI 协议要求
// assistant(tool_calls)→tool 应答交错）；树上无 tool 节点，装配期由 assistant 节点的
// Tool 分片拆出（D95）。
//
// 具名类型止于 JSON 边界：PromptKind / PromptRole 在 port、app 与各适配器内部一律用具名值，
// 只有真正写进请求体与解析响应体的那一处才转成协议字符串。目的不是类型安全本身——裸 string
// 写错一个字母编译器不管、测试也常漏——而是让「哪些取值合法」成为可被 switch 穷举的事实：
// 跨协议的那几处 case 攒在同一组常量上，将来协议再加一档时不会只改到其中两家。
type PromptRole string

const (
	PromptSystem    PromptRole = "system"
	PromptUser      PromptRole = "user"
	PromptAssistant PromptRole = "assistant"
	PromptTool      PromptRole = "tool"
)

// PromptPart 装配后发给模型的内容片段。
type PromptPart struct {
	Kind PromptKind
	Text string
	MIME string
	Data []byte // 图片字节，由应用层经 AttachmentStore 解析后内联
	// FileID Kind=file：服务端文件解析引用（D315）；Text 空着（引用块不重复带正文）。
	FileID string
}

// PromptMessage 装配后的一条模型消息。
type PromptMessage struct {
	Role    PromptRole
	Content []PromptPart
	// Ephemeral 只在本次请求里成立的一条注记（D394）：装配期生成、不进树、不落历史、
	// 下一轮重新生成。适配器照常发出去，但**不许把它算进缓存断点的前缀**——它的正文
	// 逐轮都变，标上去等于每轮换一个哈希，前面整段稳定内容跟着一起白算。
	// 目前只有时间感知那条（clock.go）用它。
	Ephemeral bool
	// Reasoning role=assistant 的思维链回传承载（D42）：适配器映射为 reasoning_content 等
	// 消息级字段；空 = 无思考或 config `model.echo_thinking` 关闭（装配层过滤）。
	Reasoning string
	// ReasoningSignature 思考块签名回传（D175）：树内 PartThinking.Signature 原样带上，
	// 适配器按协议前缀识别归属（`anthropic:` / `responses:`）——只认自家前缀、其余忽略，
	// 避免跨 provider 复制会话时把 A 家的签名发给 B 家。空 = 无签名（Chat Completions 现状）。
	ReasoningSignature string
	ToolCalls          []tool.Call
	CallID             string // role=tool：对应 assistant 调用的 ID
	// ServerBlocks 服务端工具块原样回传（D310）：树内 PartServer.Raw 整块放回 assistant
	// 的 content 数组。协议要求服务端块与本轮回答一起逐轮回传，缺了就等于那个网页没读过。
	ServerBlocks []json.RawMessage
}

// Sampling 采样参数（D204）。
//
// **浮点参数用指针**：nil = 不发送（交服务端默认），非 nil = 照发。temperature 的 0 是
// 「要确定性输出」这个有意义的取值，用零值兼作「不发送」就永远表达不出来。整数
// （MaxTokens）仍以 0 表示不发送——0 个输出 token 没有语义。
type Sampling struct {
	Temperature *float64
	// TopP 核采样（D204）；nil = 不发送。
	TopP      *float64
	MaxTokens int      // 0 = 不发送；本轮预算 Budget.MaxOutputTokens 非零时以预算为准
	Stop      []string // 空 = 不发送
	// ReasoningEffort 推理档位（D34；空 = 不发送，交服务端默认）。
	ReasoningEffort string
	// Thinking enable_thinking 布尔（D34；dashscope 系思考开关）；nil = 不发送。
	Thinking *bool
}

// Overlay 用 o 里非 nil / 非零的字段覆盖 s（D204 逐模型覆盖用）：调用方给整链缺省，
// 模型条目只写「想改的那几项」，其余继承缺省。Stop 非空即整体替换——停止串没有
// 「部分覆盖」的语义（拼起来会得到用户没写过的组合）。
func (s Sampling) Overlay(o Sampling) Sampling {
	if o.Temperature != nil {
		s.Temperature = o.Temperature
	}
	if o.TopP != nil {
		s.TopP = o.TopP
	}
	if o.MaxTokens != 0 {
		s.MaxTokens = o.MaxTokens
	}
	if len(o.Stop) > 0 {
		s.Stop = o.Stop
	}
	if o.ReasoningEffort != "" {
		s.ReasoningEffort = o.ReasoningEffort
	}
	if o.Thinking != nil {
		s.Thinking = o.Thinking
	}
	return s
}

// TokenBudget 本轮生成预算（超出由装饰器层截断，D14）。
type TokenBudget struct {
	MaxOutputTokens int
	MaxCostUSD      float64
}

// GenerateRequest 一次生成请求（上下文已由 app 装配完毕）。
type GenerateRequest struct {
	Model    string
	Messages []PromptMessage
	Tools    []tool.Spec
	Params   Sampling
	Budget   TokenBudget
	// Title 要求服务端在回答时顺带生成会话标题（D309）。只在会话首轮由装配层打开，
	// 拿到标题就关；端点不认这一项时按 unsupported_server_caps 收敛（D307）。
	Title bool
	// ServerTools 本轮声明的服务端工具（D310）：取值为 port.ServerCap* 的能力名。
	//
	// 服务端工具与本地 function tools 在协议里**不能同时声明**（服务端会以 400 拒绝），
	// 所以非空时调用方必须同时把 Tools 留空——声明服务端工具就是在说「这一轮交给服务端」。
	ServerTools []string
}

// ModelRef 模型引用（D382）：`provider/model` 的命名空间形态。Provider 空 = 没点名
// provider，指当前生效的那家——裸名仍按原来的规则走，旧配置与旧脚本不必改。
//
// 它只是一份「用户说了什么」的形状，解析规则（斜杠什么时候算命名空间）在装配根：
// 只有前缀正好是一条已声明的 provider 才拆开，否则整串按模型名处理。
type ModelRef struct {
	Provider, Model string
}

// String 展示形态：点名了 provider 就是 `provider/model`，否则只写模型名。
// 命令回执、`/model` 清单、探测报告共用这一处拼法，避免某处漏了前缀。
func (r ModelRef) String() string {
	if r.Provider == "" {
		return r.Model
	}
	return r.Provider + "/" + r.Model
}

// ModelRate 一条模型的费率与币种（D392），全部是**每百万 token**。
//
// 五格不是「五个可选旋钮」，而是**五个分量各自的价格**：一次调用真正付的是
// `未命中输入 × In + 命中输入 × CacheRead + 5m 写入 × CacheWrite + 1h 写入 ×
// CacheWrite1h + 输出 × Out`。厂商按分量分别报价，混成一个「平均单价」就再也算不
// 清缓存折扣。
//
// **回落链在装配根解析完**（配置层 `rateFor`），到了这里每一格都是可直接乘的数：
// 缓存价没填 → 等于 In（全价，与加缓存价之前逐字节一致）；1h 没填 → 等于 CacheWrite；
// CacheWrite 没填 → 等于 In。显式填 0 = 这项免费，与「没填」不是一回事（D205）。
//
// Currency 空 = USD（旧配置没有币种字段，那批单价就是按美元填的）。
type ModelRate struct {
	In           float64
	CacheRead    float64
	CacheWrite   float64
	CacheWrite1h float64
	Out          float64
	Currency     string
}

// Declared 报价是否可用：输入与输出两格都声明了才有意义（缺一侧不拿单侧价格猜另一侧，
// D205）。缓存两格恒有值——已有回落。
func (r ModelRate) Declared() bool { return r.In > 0 && r.Out > 0 }

// Amount 按这份费率折算一次生成的金额（D392）。
//
// 五个分量各乘各的价：命中读、5m 写、1h 写、未命中输入、输出。**未命中输入是减出来的**
// ——InputTokens 是总输入（D308 已把缓存命中和写入折进去），减去它们才是真正按全价付的
// 那部分。减成负数就夹到 0：那说明适配器把总输入报小了（或 TTL 明细与总量对不上），
// 这时「按 0 个未命中输入算」低估一点，但比让负数去抵消别的分量强——后者会把总额算得
// 比免费的缓存还便宜。
//
// 金额单位是**费率自己的币种**（r.Currency），本函数不做任何换算。
func (r ModelRate) Amount(u conversation.Usage) float64 {
	uncached := u.InputTokens - u.CacheRead - u.CacheWriteTotal()
	if uncached < 0 {
		uncached = 0
	}
	total := float64(uncached)*r.In +
		float64(u.CacheRead)*r.CacheRead +
		float64(u.CacheWrite)*r.CacheWrite +
		float64(u.CacheWrite5m)*r.CacheWrite +
		float64(u.CacheWrite1h)*r.CacheWrite1h +
		float64(u.OutputTokens)*r.Out
	return total / 1e6
}

// ModelInfo 模型能力与单价声明；不支持的模态遇之明确报因（§4.2）。
type ModelInfo struct {
	Name string
	// Provider 这条模型属于哪家 provider（D382）：清单里按 `provider/model` 展示，
	// 用户抄下来的名字能直接喂给 /model。空 = 不挂在任何 provider 上（插件模型）。
	Provider string
	// Caps 能力位（D173）；服务端 /models 不报模态，零值 = 未知（调用方按自己的
	// 配置声明补齐，不要拿零值当「不支持」展示给用户）。
	Caps ModelCaps
	// ContextWindow 上下文窗口 tokens（D177）；0 = 未声明/未知。服务端 /models 不返回
	// 窗口，只能来自 config；0 表示「按全局预算」，不是「窗口为零」。
	ContextWindow int
	// Cost 费率与币种（D205/D392，每百万 token），来自 config 声明（服务端 /models 不
	// 报价格）。In/Out 为 0 = 未声明（「没填」不等于「免费」，故不显示费用）。
	Cost ModelRate
}

// ModelCaps 模型能力位（D173）：三项独立声明，缺省按协议给（§8）。
//   - Tools：能否接收 function calling 的工具清单并按 schema 发起调用
//   - Reasoning：能否接受原生思考参数（reasoning_effort / enable_thinking）并产出思维链
//   - Vision：能否接收图片输入（image 内容块）
//
// 能力位只描述**模型能做什么**，不描述「协议怎么写」——后者是适配器的事。
type ModelCaps struct {
	Tools, Reasoning, Vision bool
}

// 能力位名字（D173）：配置文件 caps 数组的取值，也是探测请求的能力标识。
const (
	CapTools     = "tools"
	CapReasoning = "reasoning"
	CapVision    = "vision"
)

// CapNames 已开启的能力位名字，顺序固定为 tools / reasoning / vision
// （配置写回与界面展示共用，避免同一集合出两种顺序）。
func (c ModelCaps) CapNames() []string {
	out := make([]string, 0, 3)
	if c.Tools {
		out = append(out, CapTools)
	}
	if c.Reasoning {
		out = append(out, CapReasoning)
	}
	if c.Vision {
		out = append(out, CapVision)
	}
	return out
}

// CapsFromNames 名字集合 → 能力位；认不出的名字忽略（写错一个词不该作废整条声明，
// 也不需要为此拒绝启动——真正要用某项能力时会有明确报因）。
func CapsFromNames(names []string) ModelCaps {
	var c ModelCaps
	for _, n := range names {
		switch strings.ToLower(strings.TrimSpace(n)) {
		case CapTools:
			c.Tools = true
		case CapReasoning:
			c.Reasoning = true
		case CapVision:
			c.Vision = true
		}
	}
	return c
}

// ProbeVerdict 单项能力探测的三态结论（D174）。探不通 ≠ 不支持：只有 Supported /
// Unsupported 会被写回声明，Inconclusive 一律保持原样。
type ProbeVerdict int

const (
	ProbeInconclusive ProbeVerdict = iota // 无结论：网络/超时/5xx，或参数被静默忽略
	ProbeSupported
	ProbeUnsupported
)

// ProbeResult 单项能力探测结果（D174）。
type ProbeResult struct {
	Capability string // port.CapTools / CapReasoning / CapVision
	Verdict    ProbeVerdict
	// Reason 判定依据或没得出结论的原因（一句话）。会显示给用户，用中文；
	// 其中可能夹带服务端原文片段——那是数据，不是本项目的文案。
	Reason  string
	Elapsed time.Duration
	Usage   conversation.Usage // 服务端回报的用量；探测不强制要 usage，零值 = 未知
}

// Prober 可选能力：适配器自行构造最小请求，实测某模型是否具备某项能力（D174）。
// 判定逻辑在适配器——「怎么问」和「什么算答上来了」都是协议相关的知识。
//
// err != nil 仅表示「这次探测根本没跑起来」（模型名为空、上下文已取消等）；
// 网络/超时/服务端报错属于探测结论的一部分，走 ProbeInconclusive 返回。
type Prober interface {
	Probe(ctx context.Context, model, capability string) (ProbeResult, error)
}

// Delta 流式增量。Usage 为流末尾的用量（domain/conversation.Usage，D17）。
type Delta struct {
	Text      string              `json:"text,omitempty"`
	ToolCalls []ToolCallDelta     `json:"tool_calls,omitempty"` // Index 分片聚合（app 层 ToolCallAssembler）
	Usage     *conversation.Usage `json:"usage,omitempty"`
	// Reasoning 思维链分片（D34 展示 / D42 入树）：Text 承载推理文本——UI 实时呈现，
	// 同时进 commit buffer 提交为 PartThinking 分片；是否回传由装配层的
	// config `model.echo_thinking` 决定（port.Delta 本身不带规则）。
	Reasoning bool `json:"reasoning,omitempty"`
	// ReasoningSignature 思考块签名（D175）：协议适配器在思考结束后一次性给出（Anthropic
	// 的 thinking block signature、Responses 的 encrypted_content），随当前轮思考缓冲
	// 并入 PartThinking.Signature。空 = 本次没有签名（多数端点）。
	ReasoningSignature string `json:"reasoning_signature,omitempty"`
	// Title 服务端生成的会话标题（D309）：三套协议都在收流末尾给出，整串一次到达。
	// 空 = 本次没拿到（端点没开、被拒答、或回答结束时也没等到）——那是正常回落，不是错误。
	Title string `json:"title,omitempty"`
	// Server 服务端工具块（D310），整块一次到达。适配器只认块的外形（调用块与结果块），
	// 内容原样交给 app 存进树：网页正文加密在块内，客户端解不开。
	Server *ServerBlock `json:"server,omitempty"`
}

// ServerBlock 一个服务端工具块的原文（D310）。
//
// 字段全是从块里挑出来给展示用的，**回传一律用 Raw**——协议要求「原样」，任何字段级
// 重新编码都可能丢掉服务端认的东西（`signature` 尤其）。
type ServerBlock struct {
	Tool string `json:"tool"` // 服务端工具名（deepseek_read_url）
	// Kind 块类别（read_link）；回传时服务端靠该字段认出这是阅读链接。
	Kind string `json:"kind,omitempty"`
	// URL 展示用；调用块取 input.url，结果块取 content.url。
	URL string `json:"url,omitempty"`
	// Title 展示用；仅结果块有。
	Title string          `json:"title,omitempty"`
	Raw   json.RawMessage `json:"raw"`
}

// ToolCallDelta 工具调用的流式分片：同一 Index 的分片聚合为一个 tool.Call。
type ToolCallDelta struct {
	Index int `json:"index"` // 调用序号
	// ID / Name 首片携带。
	ID        string `json:"id,omitempty"`
	Name      string `json:"name,omitempty"`
	ArgsDelta string `json:"args_delta,omitempty"` // 参数 JSON 增量
}

// Stream 生成流：Recv 返回 io.EOF 表示正常结束。
type Stream interface {
	Recv() (Delta, error)
	Close() error // 中断生成（等价 ctx 取消）
}

// LLM 生成端口。
type LLM interface {
	// Generate 发起流式生成。契约：err != nil 时 stream 恒为 nil，调用方无需防御性 Close。
	Generate(ctx context.Context, req GenerateRequest) (Stream, error)
	Models(ctx context.Context) ([]ModelInfo, error)
}

// ErrTransient 瞬时错误哨兵（§10 装饰器重试判据）：适配器把 429/5xx/连接中断等
// 可重试错误用 %w 包进错误链；未标注的错误一律视为不可重试，ctx 取消不算瞬时。
var ErrTransient error = localError{"port.err.transient"}

// ErrQuota 配额/限流哨兵（D173）：适配器把「这把密钥被限流或额度耗尽」的 429 额外
// 标成本错误，**同时仍 Is(ErrTransient)**——重试层照旧退避重试，密钥池层先换下一把
// 钥匙（换钥匙比退避更快，且多账号场景下这本来就是用户要的语义）。
var ErrQuota error = localError{"port.err.quota"}

// Quota 带「多久之后可重试」的配额错误包装（D173 密钥池冷却）：适配器从
// Retry-After 取 After（0 = 未知，由密钥池取缺省冷却）。Is 同时命中 ErrQuota 与
// ErrTransient，故不必在调用方逐个判两遍。
type Quota struct {
	After time.Duration
	Cause error
}

func (q *Quota) Error() string {
	if q.Cause != nil {
		return q.Cause.Error()
	}
	return ErrQuota.Error()
}

func (q *Quota) Unwrap() error { return q.Cause }

// Is 让 Quota 同时命中两个哨兵：调用方判 ErrQuota 是「该换钥匙」，判 ErrTransient
// 是「值得重试」——两者对同一件事的不同处置层，必须都成立。
func (q *Quota) Is(target error) bool { return target == ErrQuota || target == ErrTransient }

// QuotaAfter 取错误链里的冷却时长（非配额错误返回 0）。
func QuotaAfter(err error) time.Duration {
	var q *Quota
	if errors.As(err, &q) {
		return q.After
	}
	return 0
}

// TokenCounter 可选精确计数能力（三级计数链②，D26）：LLM 适配器可选择性实现——
// 本地 tokenizer（config model.tokenizer 指向 tokenizer.json）或服务端 count_tokens API。
// 实现即覆盖 app 的通用估算；未实现者由 app 回落估算③，并以服务端实测 usage①自校准。
type TokenCounter interface {
	CountTokens(ctx context.Context, text string) (int, error)
}
