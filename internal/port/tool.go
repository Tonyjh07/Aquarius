package port

import (
	"context"
	"encoding/json"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/domain/perm"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
)

// Tool 单个工具的执行契约；内置工具与三方插件同权接入（D13）。
type Tool interface {
	Spec() tool.Spec
	Execute(ctx context.Context, call tool.Call) (tool.Result, error)
}

// ToolSet 会话感知的工具源（D340）：清单可以随会话与插件状态逐轮变化，所以不在注册表
// 里物化成固定条目——装配时向源要声明，执行时向源找工具。
//
// 与 Tool 的区别是「名字的时效」：Tool 注册一次、名字长期有效；ToolSet 的名字只在
// 该会话的当前可见集合内有效，下一轮可能消失（模型拿到的工具面本来就按轮重建）。
type ToolSet interface {
	// Name 源的名字（插件名）：只用于报因与日志归组，不占用工具名空间。
	Name() string
	// Specs 本轮可见的工具声明（按 ctx 里的会话解析）。空切片是正常状态（空库、
	// 游标停在根）；返回错误会让本轮装配失败——插件不要用它表达「暂时不可用」。
	Specs(ctx context.Context) ([]tool.Spec, error)
	// Lookup 按名找本源的工具；不属于本源返回 (nil, nil)。名字须与同一轮 Specs 的
	// 返回一致，否则模型点开的东西和它看到的名字对不上。
	Lookup(ctx context.Context, name string) (Tool, error)
}

// MaxCallTimeoutSec 单次调用 timeout_sec 保留参数的硬顶（D38）：
// 模型可逐次覆盖 limits.tool_timeout_sec（允许高于 config），但不超过此上限。
const MaxCallTimeoutSec = 3600

// RunCodeTool 程序化工具调用的保留传输名（D319，实验性）：tools.mode=ptc 时模型面
// 只发这一个声明；toolrun 对它豁免 disabled 清单，starlarkrun 实现它。
const RunCodeTool = "run_code"

// ConfirmScope 一次脚本执行内的确认去重账本（D320）：同一次脚本里同参数（指纹）只问
// 一遍，distinct 确认数超过上限后需要确认的调用按超限回值。native 路径不携带 scope，
// 行为不变。实现方在 starlarkrun，toolrun 只读接口。
type ConfirmScope interface {
	// Recall 查重：命中返回上次结论（allow、拒绝原因与是否自动拒绝），未命中同时计入
	// distinct 询问数（一个指纹只计一次，无论后续是否超限）。
	Recall(fingerprint string) (seen bool, allow bool, reason string, autoDeny bool)
	// Remember 记录一次确认的结论（放行或拒绝及其原因，拒绝时区分人工与自动）。
	Remember(fingerprint string, allow bool, reason string, autoDeny bool)
	// AskAllowed 上限判定：已计数的 distinct 询问是否还在允许范围内（第 N 次询问
	// 放行、之后的 distinct 请求被上限拦下——上限语义在 scope，执行面只问这一句）。
	// 返回当前上限值供报因带数字。
	AskAllowed() (ok bool, limit int)
}

// ErrConfirmLimit 确认上限触达的报因前缀（D320）：toolrun 生成、starlarkrun 的
// 脚本摘要按它统计 capped，不用裸字符串两头对。
const ErrConfirmLimit = "confirmation limit reached"

// confirmScopeKey ConfirmScope 的 ctx 键（私有类型防碰撞）。
type confirmScopeKey struct{}

// WithConfirmScope 把去重账本挂进 ctx（starlarkrun 的脚本内调用专用）。
func WithConfirmScope(ctx context.Context, s ConfirmScope) context.Context {
	return context.WithValue(ctx, confirmScopeKey{}, s)
}

// ConfirmScopeFrom 取 ctx 里的去重账本；native 路径（无人注入）返回 nil。
func ConfirmScopeFrom(ctx context.Context) ConfirmScope {
	s, _ := ctx.Value(confirmScopeKey{}).(ConfirmScope)
	return s
}

// ToolRunner 工具执行门面：查找 + capability 校验 + Risk 确认 + 超时 + 结果裁剪。
type ToolRunner interface {
	Specs(ctx context.Context) ([]tool.Spec, error)
	Execute(ctx context.Context, call tool.Call) (tool.Result, error)
}

// ToolCatalog 隐藏工具目录（TSC-4，native 折叠模式的可选能力）。
//
// 返回的文本进请求末尾的一条 system 段——让模型知道还有哪些工具没被声明、怎么把它们
// 调出来。excluded 是本轮被装配层**另行摘掉**的工具名（如 `context.manage=none` 下的
// `context_compact`）：它们没进声明不是因为折叠，列进目录等于承诺一个搜也加载不到的名字。
// 空串 = 当前没有隐藏工具，本次请求不追加这一段。实现方按会话算（激活集合是会话级），
// ctx 必须带会话 ID；不带时按「没有任何已激活的工具」处理。
type ToolCatalog interface {
	Catalog(ctx context.Context, excluded []string) (string, error)
}

// ToolCatalogStats 目录规模（TSC-5）：`/context` 那一行用。Tokens 是目录正文的估算值
// （与目录预算同一套成本口径），Shown/Total 是实际列出的条数与总数。
type ToolCatalogStats struct {
	Tokens int
	Pinned int
	Shown  int
	Total  int
}

// ToolCatalogReporter 可选能力：报告当前目录规模。第二个返回值 false = 这条统计不适用
// （没有折叠、或 ptc 档的目录在 run_code 描述里，不由这份统计覆盖）。
type ToolCatalogReporter interface {
	CatalogStats(ctx context.Context) (ToolCatalogStats, bool)
}

// ConfirmAnswer 确认应答（D86）：拒绝可带原因回传给模型（用户自填文本，原样
// 附上不翻译）；Allow=true 时 Reason 无意义，实现方应留空。
type ConfirmAnswer struct {
	Allow  bool
	Reason string
	// AutoDeny 自动拒绝（非用户点击）：无人值守或本机风险检查等策略直接回绝。
	// toolrun 据此用 `refused <tool>` 前缀，人工拒绝才用 `user denied <tool>`。
	AutoDeny bool
	// Level 用户在确认框里直选的权限档（D282）：非空 = 按这一档重判本次，此时
	// Allow 不参与判定。界面只上报「选了哪档」，结论由 perm 算（改档位 = 永久改全局，
	// 与 /permission 同一次授权）。只有工具确认会带回权限档——外部代理与命令行确认
	// 不读权限档，界面不给这个入口。
	Level string
	// Persist 用户点了「以后都允许」（D282）：范围由判定侧按工具性质算（执行类落工具、
	// 文件类收窄到目标所在目录），界面不参与——该位只表达「别再问这个」。没有策略表可写
	// 时退化为一次放行。
	//
	// 与 Allow 同义（点这个钮当然是放行这次），单独一位是为了让判定侧知道要不要写策略表。
	Persist bool
}

// ConfirmOrigin 一次确认的来源（D280 策略表的来源维）。
type ConfirmOrigin string

const (
	// OriginTool 本地模型发起的工具调用（toolrun）。
	OriginTool ConfirmOrigin = "toolrun"
	// OriginAgent 外部代理经 ACP 发起的反向请求（acpgate）。
	OriginAgent ConfirmOrigin = "acpgate"
	// OriginCommand 用户自己键入的破坏性命令确认（/rm 等）与插件、技能授权。
	// 这类请求不代表模型行为，策略表不参与。
	OriginCommand ConfirmOrigin = "command"
)

// ConfirmRequest 一次确认的完整请求（D280 第 7 条）。
//
// Prompt 是已经拼好的用户面文本，现有界面只读这段文本；策略表与决策模型读其余字段，
// 不再从一句中文里反解「要干什么」。拿不到的字段留零值：HasOp / HasRisk 区分
// 「读」与「不涉及文件」、Safe 与「不适用」。
type ConfirmRequest struct {
	Origin  ConfirmOrigin
	Tool    string // 工具名；外部代理的权限反问填对方给的工具标题
	Op      perm.Op
	HasOp   bool
	Target  string // 目标路径、命令或其他标识
	Risk    tool.Risk
	HasRisk bool
	Task    string // 外部代理这一趟的任务摘要（首 80 字）
	Prompt  string
	// CanPersist 这次确认允许提供「以后都允许」（D282）：判定侧在置位时已经算过
	// 「写了也不会生效」的情形（目标命中硬名单——那条规则永远轮不到），界面据此
	// 决定给不给这个钮。界面自己不做这个判断：界面拿不到敏感根。
	CanPersist bool
	// PersistTool 「以后都允许」写哪条策略（空 = Tool）。含密钥引用时填 secret：
	// 只放宽密钥位，不放宽命令位——命令内容每次不同，放宽等于放行任意命令（SEC-6）。
	PersistTool string
	// Env 这次确认对应的执行环境（SRV4b：服务器环境工具经代理确认时由 ctx 绑定填入；
	// 本地模式与用户破坏性命令为 nil）。
	Env *EnvBinding
}

// Confirm 逐次确认（Risk=Confirm 的工具、越界文件访问、插件授权等）。
type Confirmer interface {
	Confirm(ctx context.Context, req ConfirmRequest) (ConfirmAnswer, error)
}

// ConfirmWait 确认等待边界的观察者（SRV4b）：进入等待前落会话与标记，返回后清标记。
// 启动恢复只依赖标记，不尝试恢复待确认请求本身；丢失的那一轮以明确错误收尾。
type ConfirmWait interface {
	BeforeConfirm(ctx context.Context)
	AfterConfirm(ctx context.Context)
}

type confirmWaitKey struct{}

// WithConfirmWait 把确认等待观察者放进 ctx（Agent.Run / toolrun 沿 ctx 传下去）。
func WithConfirmWait(ctx context.Context, w ConfirmWait) context.Context {
	if w == nil {
		return ctx
	}
	return context.WithValue(ctx, confirmWaitKey{}, w)
}

// ConfirmWaitFrom 取当前 ctx 的确认等待观察者。
func ConfirmWaitFrom(ctx context.Context) ConfirmWait {
	w, _ := ctx.Value(confirmWaitKey{}).(ConfirmWait)
	return w
}

// ConfirmMarker 一条待确认标记：哪个会话、确认开始时会话的 Head。
type ConfirmMarker struct {
	Session string    `json:"session"`
	Head    string    `json:"head"`
	At      time.Time `json:"at,omitempty"`
}

// ConfirmJournal 确认等待标记的写入面（会话运行期：Mark / Clear）。
// 读面与清理面拆到 ConfirmRecoveryJournal，按消费方保持小接口（arch 门禁）。
type ConfirmJournal interface {
	Mark(sessionID, head string) error
	Clear(sessionID string) error
}

// ConfirmRecoveryJournal 启动恢复读面：列出未清标记并逐条移除。
type ConfirmRecoveryJournal interface {
	Pending() []ConfirmMarker
	Remove(sessionID string) error
}

// FileTarget 可选能力（D25）：文件类工具申报本次调用的目标路径与读写操作，
// ToolRunner 据此查权限矩阵路径格（D22 两列分工：文件类只看路径格）。
// 未申报（非文件类）的工具走执行类判定（只看工具列 Risk）。
type FileTarget interface {
	Target(ctx context.Context, call tool.Call) (path string, op perm.Op, ok bool)
}

// SecretRefs 可选能力（SEC-6）：工具申报本次调用会用到哪些密钥（只回名字，不含值）。
//
// ToolRunner 据此把密钥权限位与工具位合取：都 allow 才免确认，否则一次确认。
// 不实现或回空 = 没有引用，行为与从前逐字节相同。实现从**原始参数**里扫名字，
// 不读密钥库——密钥事后被删也不该让权限判定口径漂移。
type SecretRefs interface {
	SecretRefs(ctx context.Context, call tool.Call) []string
}

// Interactive 可选能力（D184/D189）：工具自己的等待时长由这个能力管，ToolRunner 不套默认
// 超时（limits.tool_timeout_sec）——等人应答（ask_user）、等外部事件（job_wait 等任务
// 收尾）都不该被当成「卡住」；显式 timeout_sec 与 ctx 取消仍然生效。
type Interactive interface {
	Interactive() bool
}

// Availability 可选能力（SRV4b）：按当前会话/段的上下文决定工具是否出现在模型工具面。
// 只影响 Specs/AllSpecs 的过滤；Execute 仍按名字可达（例如环境工具在空绑定时被隐去，
// 但模型若照着旧上下文调用，会收到「本轮没有绑定运行环境」的明确回填而不是 unknown）。
type Availability interface {
	Available(ctx context.Context) bool
}

// JobRunPolicyProvider 可选能力（SRV4b）：job_run 把服务器侧有效的等待上限与自动转后台
// 策略交给代理层，随调用下发运行端；运行端不读自己的同名配置。
type JobRunPolicyProvider interface {
	JobRunPolicy() (waitLimit time.Duration, autoBackground bool)
}

// EnvArgsPreparer 可选能力（SRV4b）：含宿主密钥引用的工具在转发给运行端前，把参数里的
// 引用按远端 shell 方言解析成具体值。没有引用时返回原字节不变；取值失败整条调用不发出。
type EnvArgsPreparer interface {
	PrepareEnvArgs(ctx context.Context, raw json.RawMessage, remoteWindows bool) (json.RawMessage, error)
}

// sessionKey 会话上下文的私有键（ctx 值只在进程内传递，不进网络/树/日志）。
type sessionKey struct{}

// WithSessionID 注入当前会话 ID：Agent.Run 执行工具前调用，
// 供 memory_* 的 session 作用域等定位资源（值拷贝、只读；不暴露会话树对象）。
func WithSessionID(ctx context.Context, id conversation.ID) context.Context {
	return context.WithValue(ctx, sessionKey{}, id)
}

// SessionIDFrom 取出当前会话 ID；不在工具执行上下文中时 ok=false。
func SessionIDFrom(ctx context.Context) (conversation.ID, bool) {
	id, ok := ctx.Value(sessionKey{}).(conversation.ID)
	return id, ok
}
