package conversation

import (
	"encoding/json"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
)

// PartKind 内容分片种类。
type PartKind string

const (
	PartText     PartKind = "text"
	PartImage    PartKind = "image"
	PartAudio    PartKind = "audio"
	PartDoc      PartKind = "doc"
	PartThinking PartKind = "thinking" // 思考过程（D42）：仅 assistant 节点可携带
	PartTool     PartKind = "tool"     // 工具调用+结果同片（D95）：仅 assistant 节点可携带
	// PartServer 服务端工具块（D310）：仅 assistant 节点可携带。内容不解释，只原样回传。
	PartServer PartKind = "server"
	// PartInject 轮内注入分片（INJECT）：Turn 活跃时在模型请求边界取走的 steer 注入，
	// 随当前 assistant 段落盘。仅 assistant 节点可携带，且节点须至少有一个非注入分片。
	PartInject PartKind = "inject"
)

// InjectPart 轮内注入分片载荷（INJECT）：只带来源、信任级与注入内容，不带节点级字段。
// 一次投递一个分片；Parts 只允许 text/image/audio/doc（禁嵌套 thinking/tool/server/inject）。
type InjectPart struct {
	Source string      `json:"source,omitempty"`
	Trust  InjectTrust `json:"trust,omitempty"`
	Parts  []Part      `json:"parts,omitempty"`
}

// ApprovalState 工具确认态（D95 预留字段，M5 工具确认接线；"" = 未进入确认流程）。
type ApprovalState string

const (
	ApprovalNone     ApprovalState = ""
	ApprovalPending  ApprovalState = "pending"
	ApprovalApproved ApprovalState = "approved"
	ApprovalDenied   ApprovalState = "denied"
)

// BlobRef 附件引用（sha256 内容寻址），由 AttachmentStore 解析（§4.2 / D17）。
type BlobRef struct {
	Hash string `json:"hash"`
	MIME string `json:"mime"`
	Name string `json:"name"`
	Size int64  `json:"size"`
}

// ToolPart 工具分片载荷（D95）：调用与结果同片——跨节点引用不复存在。
// Result=nil 表示未执行/被取消（正常路径在提交前填齐失败结果，树恒可装配）。
type ToolPart struct {
	CallID   string          `json:"call_id"` // 节点内唯一（不再全树唯一，D95）
	Name     string          `json:"name"`
	Args     json.RawMessage `json:"args,omitempty"` // 与 tool.Call.Args 同一套规则：写入磁盘为 JSON 对象而非 base64
	Result   *tool.Result    `json:"result,omitempty"`
	Approval ApprovalState   `json:"approval,omitempty"` // 预留：M5 工具确认
	// JobID 关联任务 ID（TASK）：由 job_run / job_wait 的结果带出并随分片落盘。
	// 回放时工具卡据此认回对应任务（实时/最终输出），不必解析回执文本；不进模型上下文。
	JobID string `json:"job_id,omitempty"`
}

// ServerPart 服务端工具块的原文（D310）：属性全是展示用，回传一律用 Raw。
// 网页正文由服务端加密后放在块内的 signature 里，客户端解不开也改不得——改一个字符
// 就等于那个网页没读过。
type ServerPart struct {
	Tool  string          `json:"tool"`           // 服务端工具名（deepseek_read_url）
	Kind  string          `json:"kind,omitempty"` // 块类别（read_link）；服务端靠该字段认回来
	URL   string          `json:"url,omitempty"`  // 展示用
	Title string          `json:"title,omitempty"`
	Raw   json.RawMessage `json:"raw"` // 整块原文，回传时原样发出
}

// Part 消息内容的多态片段。
type Part struct {
	Kind       PartKind  `json:"kind"`
	Text       string    `json:"text,omitempty"`       // Kind=text；Kind=doc 为提取文本（截断）；Kind=thinking 为思考文本（D42）
	Ref        *BlobRef  `json:"ref,omitempty"`        // Kind=image|audio|doc：附件引用
	Transcript string    `json:"transcript,omitempty"` // Kind=audio：ASR 转写文本（模型只见文本）
	Tool       *ToolPart `json:"tool,omitempty"`       // Kind=tool：调用与结果同片（D95）
	// Server Kind=server：服务端工具块的原文（D310）。
	Server *ServerPart `json:"server,omitempty"`
	// Inject Kind=inject：轮内注入分片（INJECT），仅 assistant 节点可携带。
	Inject *InjectPart `json:"inject,omitempty"`
	// Signature Kind=thinking 的思考块签名（D175）：适配器写入的不透明串（**带协议前缀**，
	// 如 `anthropic:<sig>` / `responses:<压缩 JSON>`），装配时原样回传，由各协议适配器按前缀
	// 识别归属——跨 provider 复制会话时不会把 A 家的签名发给 B 家。空 = 该协议无回传要求
	// （Chat Completions 现状：只回文本，无签名）。
	Signature string `json:"signature,omitempty"`
	// FileID Kind=doc：服务端文件解析的引用（D315，DeepSeek Files API）。摄取时上传拿到，
	// 装配时按 `files` 能力位决定发引用块还是照旧拍平 Text——Text 永远保留（本地提取照存），
	// 降级回落与 /context、导出都以它为准。空 = 未上传（纯本地）。
	FileID string `json:"file_id,omitempty"`
}

// Role 消息角色（D95：RoleTool 删除——工具调用/结果内嵌为 assistant 的 PartTool 分片）。
type Role string

const (
	// RoleRoot 会话唯一根：实节点空消息，ID = 会话 ID（D19，Root 即会话）。
	RoleRoot Role = "root"
	RoleUser Role = "user"
	// RoleAssistant 助手消息，可携带思考分片（D42）与工具分片（D95）。
	RoleAssistant Role = "assistant"
	// RoleSystem 系统节点：会话首节点 persona（D20）与上下文压缩摘要（D21）。
	RoleSystem Role = "system"
	// RoleInject 注入节点（D150）：工具/轮询器写入的上下文，非用户发言。与 system 区别在
	// 语义：system 带**水位**（persona 与压缩摘要会切断其上历史），inject **只追加、不动水位**。
	RoleInject Role = "inject"
)

// Outcome 节点终态，提交时确定（§4.1）。
type Outcome string

const (
	OutcomeDone      Outcome = "done"
	OutcomeCancelled Outcome = "cancelled"
	OutcomeError     Outcome = "error"
)

// Usage 一次生成的用量与成本；port 的流式 Delta 直接引用本类型（D17）。
//
// 分项（D308/D392）零值 = 端点没报，不当成 0 参与任何计算。五条口径：
//   - CacheRead / CacheWrite 是**输入侧**的缓存命中与写入。InputTokens 一律表示总输入，
//     OpenAI 系的 prompt_tokens 本来就含命中量；Anthropic 的 input_tokens 不含，由适配器
//     把三项相加折进去，于是「命中率 = CacheRead / InputTokens」对四家协议同一套算法。
//   - 缓存**写入**按 TTL 分三格且**不重叠**（D392）：CacheWrite = 分不出 TTL 的写入（非
//     Anthropic 的家都落这里），CacheWrite5m / CacheWrite1h = Anthropic 的
//     ephemeral_5m/1h 明细（给了明细时 CacheWrite 是 0）。总写入见 CacheWriteTotal()。
//     TTL 两档的价不同（1.25× / 2×），所以不能在折算时混作一谈。
//   - Thinking 是输出里的推理 token，**已含在 OutputTokens 里**，只作展示，不再相加。
//   - Safety 是服务端审核消耗的 token，各家单独计费、也不并进 OutputTokens。
//   - 金额是**写节点那一刻**按当时单价折算的结果（D205），并把计价用的币种记在
//     CostCurrency（D392）：空 = USD（加币种之前的每一个数都是这个口径）。字段名里的
//     「USD」是历史包袱，**不要按名字理解**——真实币种只看 CostCurrency。
type Usage struct {
	InputTokens  int     `json:"input_tokens"`
	OutputTokens int     `json:"output_tokens"`
	CostUSD      float64 `json:"cost_usd"`
	CacheRead    int     `json:"cache_read,omitempty"`
	CacheWrite   int     `json:"cache_write,omitempty"`
	Thinking     int     `json:"thinking,omitempty"`
	Safety       int     `json:"safety,omitempty"`
	// CacheWrite5m / CacheWrite1h 按 TTL 分开的缓存写入（D392，与 CacheWrite 不重叠）。
	CacheWrite5m int `json:"cache_write_5m,omitempty"`
	CacheWrite1h int `json:"cache_write_1h,omitempty"`
	// CostCurrency 折算 CostUSD 时用的币种（ISO-4217 大写三字母）；空 = USD。
	CostCurrency string `json:"cost_currency,omitempty"`
	// CostMixed 这份合计里混了不止一种币：CostUSD 只代表 CostCurrency 那一种，另一种
	// 没有被折算进这个标量。汇总是按币种分组做的（不走 Add），所以它只在「本轮合计」
	// 这类单标量场景出现；展示侧见它就说「多币种」，不写一个错的总额。
	CostMixed bool `json:"cost_mixed,omitempty"`
}

// Currency 计价币种；空 = USD（旧节点没有这一格，那批数就是按美元折的）。
func (u Usage) Currency() string {
	if u.CostCurrency == "" {
		return "USD"
	}
	return u.CostCurrency
}

// CacheWriteTotal 缓存写入总量（三格之和：不分 TTL 的 + 5m + 1h）。
func (u Usage) CacheWriteTotal() int {
	return u.CacheWrite + u.CacheWrite5m + u.CacheWrite1h
}

// CacheHitRatio 输入侧命中缓存的占比（0–1）；总输入为 0 时返回 0。
func (u Usage) CacheHitRatio() float64 {
	if u.InputTokens <= 0 {
		return 0
	}
	return float64(u.CacheRead) / float64(u.InputTokens)
}

// Add 累加另一份用量（分项一起加；Thinking 累加后仍是 OutputTokens 的子集）。
//
// **金额只在同一币种内相加**（D392）：不同币种的钱没有可加性，那时保留 u 的金额、
// 置 CostMixed——一个标量说不清两笔钱，就别假装说得清。按币种分组的合计不走这里
// （app 的账目按币种建桶），所以这条路只影响「本轮合计」这类单标量展示。
func (u Usage) Add(o Usage) Usage {
	u.InputTokens += o.InputTokens
	u.OutputTokens += o.OutputTokens
	u.CacheRead += o.CacheRead
	u.CacheWrite += o.CacheWrite
	u.CacheWrite5m += o.CacheWrite5m
	u.CacheWrite1h += o.CacheWrite1h
	u.Thinking += o.Thinking
	u.Safety += o.Safety
	if u.Currency() == o.Currency() {
		u.CostUSD += o.CostUSD
		if o.CostMixed {
			u.CostMixed = true
		}
		return u
	}
	// 币种不同：o 的金额不进这个标量（它留在自己那个节点上，汇总时各归各的桶）。
	u.CostMixed = true
	return u
}

// Message 树节点：创建后内容只读，值语义。
//
// 结构边指针 Parent 可随 Revise Carry 边转移改写（§4.1 / D16）；
// 其余字段（Content/Outcome/Model/Usage/CreatedAt）一经入树永不改写。
// 角色约束：user/system/inject 纯内容节点；assistant 可携带思考分片（D42）与工具分片（D95）。
type Message struct {
	ID      MessageID `json:"id"`
	Parent  MessageID `json:"parent"` // "" = Root 自身；其余节点恒非空（D19）
	Role    Role      `json:"role"`
	Content []Part    `json:"content,omitempty"`
	Outcome Outcome   `json:"outcome,omitempty"`
	Model   string    `json:"model,omitempty"`
	Usage   Usage     `json:"usage"`
	// Source 注入来源（D150；仅 Role=inject 非空）：`job:<id>` / `tool:<name>` /
	// `plugin:<name>` / `poller:<id>` / `user`。只作展示与审计，不进模型上下文。
	Source string `json:"source,omitempty"`
	// Trigger 本条实现时是否随附起了一轮响应（D150；仅 Role=inject 有意义）。
	// 记的是**实际发生**的事，供回放/审计——重放不再触发（否则加载会话就自己跑起 Turn）。
	Trigger bool `json:"trigger,omitempty"`
	// Trust 注入节点的信任级（D170；仅 Role=inject 有意义）。
	// 随树持久化：重载后装配仍要区分"宿主事实"与"外部内容"，只按 Source 前缀猜是
	// fail-open（前缀由生产者自报）。零值 = 外部内容，装配时套围栏。
	Trust     InjectTrust `json:"trust,omitempty"`
	CreatedAt time.Time   `json:"created_at"`
}

// InjectTrust 注入内容的信任级（D170）：只影响装配投影，不新增领域角色。
type InjectTrust string

const (
	// TrustExternal 外部内容（零值，fail-closed）：工具输出、插件、MCP、日志尾部。
	TrustExternal InjectTrust = ""
	// TrustHost 宿主事实：用户自己的动作、任务状态/退出码/耗时。
	TrustHost InjectTrust = "host"
)

// Clone 返回 m 的深拷贝（含切片与指针），用于入树防御拷贝与快照比对。
func (m Message) Clone() Message {
	out := m
	out.Content = cloneParts(m.Content)
	return out
}

func cloneParts(in []Part) []Part {
	if in == nil {
		return nil
	}
	out := make([]Part, len(in))
	copy(out, in)
	for i := range out {
		if in[i].Ref != nil {
			ref := *in[i].Ref
			out[i].Ref = &ref
		}
		if in[i].Tool != nil {
			out[i].Tool = cloneToolPart(in[i].Tool)
		}
		if in[i].Server != nil {
			srv := *in[i].Server
			if len(in[i].Server.Raw) > 0 {
				raw := make(json.RawMessage, len(in[i].Server.Raw))
				copy(raw, in[i].Server.Raw)
				srv.Raw = raw
			}
			out[i].Server = &srv
		}
		if in[i].Inject != nil {
			inj := *in[i].Inject
			inj.Parts = cloneParts(in[i].Inject.Parts)
			out[i].Inject = &inj
		}
	}
	return out
}

func cloneToolPart(in *ToolPart) *ToolPart {
	out := *in
	if len(in.Args) > 0 {
		args := make(json.RawMessage, len(in.Args))
		copy(args, in.Args)
		out.Args = args
	}
	if in.Result != nil {
		res := *in.Result
		out.Result = &res
	}
	return &out
}
