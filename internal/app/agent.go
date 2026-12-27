// Package app 应用层：Turn 循环（唯一的编排）、上下文装配、会话命令（§7）。
//
// 依赖方向：adapter → port ← app → domain。app 只依赖 port 与 domain，
// 具体适配器（LLM/存储/UI）由装配根 internal/boot 注入。
package app

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/common/modeltext"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// ErrMaxTurns 单次 Run 的"生成 + 工具"循环次数用尽（§7.1）。
//
// 用一个自带 Is 的类型，不用 errors.New 常量：哨兵值要稳定（上游 errors.Is 靠该哨兵值），
// 但该哨兵值同时是会显示给用户的那句话，文本必须跟着界面语言走。类型带轮次，是因为 %w 会把
// Error() 的返回值原样带进外层包装——数字留在格式串里就只能是中文语序。
var ErrMaxTurns error = &maxTurnsError{}

// maxTurnsError 轮次用尽。n = 0 表示调用点不想在句子里带数字。
type maxTurnsError struct{ n int }

func (e *maxTurnsError) Error() string {
	if e.n <= 0 {
		return i18n.T("agent.err.max_turns")
	}
	return i18n.Tf("agent.err.max_turns_count", "n", e.n)
}

// Is 任何一次轮次用尽都算同一个哨兵，调用点带不带数字不影响 errors.Is。
func (e *maxTurnsError) Is(target error) bool {
	_, ok := target.(*maxTurnsError)
	return ok
}

// defaultMaxTurns Config.MaxTurns <= 0 时的默认值（§8 limits.max_turns；D196）。
//
// 32 → 64（2026-12-07，本仓第一例真实工作用例 01M98EJS 撞线）：一次「读仓库 + 写单页 +
// 截图核对」的活，32 轮在核对阶段就用完了，其中十余轮耗在无头浏览器与 shell 语法上；
// 撞线时页面已经写完，只差把截图看清楚。这类多步任务的实际用量远高于「8 轮够用」的旧口径。
// 代价是线性的（每轮一次请求），所以只翻一倍：真跑长任务的人自己会调上去（上限见
// port.SettingsMaxTurnsMax）。
const defaultMaxTurns = 64

// Deps Agent 依赖（全部端口，测试注入替身）。
type Deps struct {
	LLM   port.LLM
	UI    port.Presenter
	IDs   port.IDGen
	Clock port.Clock
	// Tools 为 nil = 无工具（M0）；Blobs 为 nil = 图片以内联占位代替（附件库 M3）。
	Tools port.ToolRunner
	Blobs port.AttachmentStore
	// Memory 为 nil = 不注入记忆（M2，§7.1 承载）。回答者由装配根决定：内置文档记忆
	// 或接管记忆的插件（D337），Agent 只认「问一次要注入什么」。
	Memory port.MemorySource
	// Characters 角色卡目录（§5.17）：会话绑了卡时按 slug 取世界书条目（D294）。
	// nil = 没有世界书，装配与查询都不做这件事。
	Characters port.CharacterCatalog
	// Budget 每日花费预算台账（BUDGET）：nil = 不设预算闸门（直接构造 Agent 的测试路径保持旧行为）。
	Budget port.Budget
	// Inbound 插件入站贡献（PLGIN）：nil = 未接入插件面（直接构造 Agent 的测试保持旧形状）。
	Inbound port.PluginInbound
}

// Config Agent 行为配置。
type Config struct {
	Model string
	// Persona 人格组合器（D144）：无树内 persona 时兜底注入的 system 文本由该组合器展开
	// （nil = 空规格默认人格）。取代原 System/Env 两字段（环境块并入 @env 内置模块）。
	Persona  *PersonaComposer
	Sampling port.Sampling
	// SamplingFor 按模型名取生效采样参数（D204 逐模型覆盖）：nil = 只用 Sampling。
	// 每轮装配时现取——模型可被 /model 热切换，逐模型覆盖得跟着名字走。
	SamplingFor func(model string) port.Sampling
	Budget      port.TokenBudget
	MaxTurns    int // <=0 = defaultMaxTurns
	// ToolOutputChars 单条工具结果的字符上限（config limits.tool_output_chars）。
	// tool_first 策略据此把超长结果再压一档；<=0 用内置默认 20000。
	ToolOutputChars int
	// CompactThreshold 自动压缩阈值系数（×MaxContextTokens；<=0 = 0.7，D21 轨2/M2）。
	CompactThreshold float64
	// MaxContextTokens 上下文预算 tokens（<=0 = 256000，§8）。
	MaxContextTokens int
	// Think 原生思考三态开关（D34）：nil = 键缺失（展示为"开"，但**不发**
	// enable_thinking 布尔，保持零字段变化）；true/false = 显式开关（/think 写回后生效）。
	Think *bool
	// ReasoningEffort 推理档位初值（D34；空 = 不发送）。/effort 热切换取代。
	ReasoningEffort string
	// EchoThinking 思考回传开关（D42）：true = 树内 PartThinking 置入 PromptMessage.Reasoning
	// 由适配器映射 reasoning_content；false = 装配时过滤。config `model.echo_thinking` 键缺失 =
	// 回传、显式 false 才关（缺省解析在装配根完成，app 只见 bool）。
	EchoThinking bool
	// ApplyPostHistory 会话尾部指令开关（§5.17）：会话 Tail 非空且本开关打开时，每轮在装配
	// 末尾追加一条 system。config `characters.apply_post_history` 键缺失 = 开、显式 false 才关
	// （缺省解析在装配根完成，app 只见 bool）。Tail 是元数据不进树，这里只决定发不发。
	ApplyPostHistory bool
	// Caps 当前整条降级链的**生效能力**（D173：装配根按各模型 caps 三项取与）。
	// 三项各自决定请求里发不发：Tools = 是否列工具清单；Reasoning = 是否发思考参数；
	// Vision = 图片是直接给模型看，还是降级为文字占位并写明原因。
	// 零值 = 三项全关（显式空 caps 就是这个意思，不是「不知道」）。
	Caps port.ModelCaps
	// ServerCaps 整条降级链**都认**的服务端能力（D307，装配根按 provider 取交）。
	// 与 Caps 同一套「取与」规则：某一环不认，那个字段就不发——首轮 400 换不来标题，
	// 只换来一次失败。零值 = 一项都不发。
	ServerCaps port.ServerCaps
	// TitleEnabled 会话标题由模型顺带生成的开关（D309，config `title.enabled`，
	// 键缺失 = 开）。真正发不发还要看 ServerCaps.Title、是不是首轮、标题是否被手动改过。
	TitleEnabled bool
	// ReadURL 本地抓取只拿到壳子时改由服务端读链接的开关（D310，config
	// `web.read_url.enabled`，键缺失 = 开）。真正切不切还要看 ServerCaps.ReadURL
	// 与那个地址是否在本轮用户消息里。
	ReadURL bool
	// Lore 世界书按关键词激活的规则（§5.17/D294）。Enabled 由配置面解析后显式传入
	// （键缺失 = 开），零值 = 关。
	Lore LoreOptions
	// ClockMode 时间感知档位（D317）：off | live | tree。**零值 = off**——直接构造 Agent
	// 的路径（测试与嵌入方）保持旧形状；装配根显式传解析后的档位（文件层缺键 = live）。
	ClockMode string
	// ModeTier 工作档位初值（MODE-1，config `prompts.mode`）：A | B | C。零值 = B——
	// 直接构造 Agent 的路径保持旧行为；`/mode` 在会话内改，不写配置。
	ModeTier string
	// ModeForm 档位判据的落位（config `prompts.mode_form`）：resident | inline | off。零值 =
	// resident。这是建会话时的快照项，运行期只读：切换它等于中途改 system，前缀整段重算。
	// 人格侧的同一份取值走 PromptSpec.ModeForm（装配根两处一起填）。
	ModeForm string
	// ContextOff 关掉的上下文注入（config `context.disabled`）。零值 = 全开：直接构造
	// Agent 的路径（测试与嵌入方）保持旧形状。开关只作用于**之后新加进来的**内容——
	// 已入树的节点不回溯清理，树是回溯与审计的依据。
	ContextOff ContextOff
	// Manage 上下文管理三态（config `context.manage`）。零值 = 旧形状（compact + 旧阈值），
	// 由 New 用 CompactThreshold 补齐；装配根显式传解析后的整份配置。
	Manage ManageConfig
	// EnvRule 服务器角色（接入运行环境子系统）时为 true：首条 system 追加固定环境规则句，
	// 不含具体环境信息（换绑不改 system 前缀）。零值 false：全量端本地模式请求零变化。
	EnvRule bool
	// SignalTool 本构建是否声明了 signal_history 工具（配置了 signals.agent 时为 true）：
	// 订阅清单句只在工具真在工具表里时才提示模型去用它。
	SignalTool bool
}

// ContextOff 关闭的上下文注入位（config `context.disabled` 的词表见装配根）。
//
// 与 `limits` 那类旋钮不同，这几位管的是「数据与指令的边界」和「每轮固定追加的文案」，
// 所以关掉一个就少一段可解释的内容，代价要写在配置文档里而不是藏在这里。
type ContextOff struct {
	// Note 常驻数据声明（modeltext.UntrustedDataNote）：关掉后首条 system 不再有那一句。
	// 注入围栏前的说明句（modeltext.InjectFenceNote）不跟着关——它属于注入本身。
	Note bool
	// DateNote 跨日日期说明：关掉后 noteDateChange 直接返回，不落节点、不发事件。
	DateNote bool
	// BranchNote 回退提示（REWIND）：关掉后 landRewindNote 不落节点、不发事件。
	// 它修的是事实而不是偏好，故不给会话级临时开关。
	BranchNote bool
	// Unattended 无人值守尾部说明（modeltext.UnattendedSessionNote）：关掉后即使
	// 会话处于无人值守，请求末尾也不追加这一段，`/context` 不留段。
	Unattended bool
	// Signals 信号订阅清单（modeltext.SignalSubscriptionsNote）：关掉后首条 system 不再
	// 声明本会话订阅了哪些信号话题（事件内容本来就不进 system）。
	Signals bool
	// PluginPrompt 关掉插件提示词通道（PLGIN）：关掉后插件 Sections/Notes 都不调用，
	// 请求体与关闭前逐字节相同。
	PluginPrompt bool
}

// Agent Turn 循环：一次"模型生成 + 0..n 次工具执行"（§7.1，内核唯一的编排）。
type Agent struct {
	llm       port.LLM
	ui        port.Presenter
	ids       port.IDGen
	clock     port.Clock
	tools     port.ToolRunner
	blobs     port.AttachmentStore
	memory    port.MemorySource
	inbound   port.PluginInbound
	dayBudget port.Budget // BUDGET：每日花费预算闸门（nil = 不启用）
	cfg       Config
	// signalSubs 本会话信号订阅清单（BUS）：nil = 未接入总线，system 不声明订阅。
	// 由 Session 构造时接上（订阅随会话，不随 Agent 的配置快照）。
	signalSubs func() []port.SignalSubscription
	model      atomic.Value // string：当前生成模型（/model 热切换，D32；取代 cfg.Model 读取）
	think      atomic.Pointer[bool]
	clockMode  atomic.Value // string：时间感知档位（clock.mode，D317；/clock 会话内切换）
	modeTier   atomic.Value // string：工作档位（prompts.mode，MODE-1；/mode 会话内切换）
	// unattended 当前会话是否无人值守（由 Session.applyResolved 写入；下一轮装配据此
	// 在尾部追加无人值守说明）。只影响这一段尾部说明，不改变任何权限判定。
	unattended atomic.Bool
	effort     atomic.Value // string：推理档位（/effort 热切换，D34）
	persona    *PersonaComposer
	maxTurns   int
	est        *estimator // 三级 token 计数链②③（D26）
	// budget 当前生效的上下文预算与压缩阈值（CFGSC：会话级可改）。两个数一起换——
	// 分开存会让读的人看到「上限已经变了、阈值还是旧的」这种半新半旧。
	budget atomic.Pointer[budgetNow]
	// baseMaxCtx / baseThreshold 启动时那一份（会话把两项改回「跟随默认」时回到这里）。
	// 与 budget 分开是必须的：budget 会被会话覆盖，覆盖之后原值就没有别处可查了。
	baseMaxCtx    int
	baseThreshold float64
	// baseModel 启动时的模型名（会话级设置没接线时的兜底来源）。与 model 原子值分开：
	// 后者会被 /model 与 adopt 覆盖，兜底要的是「装配根给的那一个」。
	baseModel string
	// manage 上下文管理的生效配置（三态 + 参数）；热切换整份替换，读侧只拿快照副本。
	manage atomic.Pointer[ManageConfig]
	// warned none 档的提前提示只发一次；换档时清零。
	warned atomic.Bool
	// pending 待发清单（D272/D273）：会话级一份，由 Session 在构造时注入；
	// nil = 没有清单（直接构造 Agent 的测试），此时切段与队列续跑都退化成空操作。
	pending *pendingList
	// injects 轮内注入桥（INJECT）：会话级接缝，由 Session 在构造时注入；nil = 直接构造
	// Agent 的测试，请求边界不取 steer、段提交不回执。
	injects turnInjectBridge
	// lore 世界书条目来源（D294）；nil = 没有角色卡目录，装配时不读世界书。
	lore *loreSource
	// lastSnap 上一轮实发请求的留档（/context last，§7.1）：只留最近一份，覆盖式。
	// 存在的原因只有一个——命令在回合间隙执行，拿不到「刚发出去的那份」。
	lastSnap atomic.Pointer[contextSnapshot]
	prevSnap atomic.Pointer[contextSnapshot] // D318：再上一份，前缀稳定性对比的参照
	// lastRunCode 最近一次 run_code 脚本留档（/code 查看，D320）：覆盖式，跨轮存活。
	// 这是**留档**不是模式特判——D319 否决的双调用路径特判指的是呈现模式分派，
	// 这里只是把模型交来的程序原文给用户留个底。
	lastRunCode atomic.Pointer[lastScript]
	// prevSnap 再上一份实发快照（前缀稳定性对比的参照，D318）：saveLast 挪旧而来。
	// wires 最近几次生成的原始响应留档（/raw，§7.1）：适配器收流结束时回调写入，
	// 环形留 wireKeep 份，最旧在后。只在内存（`/raw full` 才写入磁盘）。
	wires atomic.Pointer[wireLog]
	// genTitle 最近一次服务端给的会话标题（D309）：Turn 收场时写入，Session 取走后清空。
	// 走原子值是因为写入在 Turn 内、读取在其后，哪怕同一进程只跑一个 Session 也不该
	// 让两条路径共享一个普通字段。
	genTitle atomic.Value // string
}

// setPending 注入待发清单（Session 构造时调用；一个进程只有一个在跑的 Session）。
func (a *Agent) setPending(p *pendingList) { a.pending = p }

// setInjectBridge 注入轮内注入桥（Session 构造时调用；每个会话一份 Agent）。
func (a *Agent) setInjectBridge(b turnInjectBridge) { a.injects = b }

// New 创建 Agent 并校验必需依赖。
func New(d Deps, cfg Config) (*Agent, error) {
	switch {
	case d.LLM == nil:
		return nil, errors.New("agent: " + i18n.T("agent.err_no_llm"))
	case d.UI == nil:
		return nil, errors.New("agent: " + i18n.T("agent.err_no_presenter"))
	case d.IDs == nil:
		return nil, errors.New("agent: " + i18n.T("agent.err_no_idgen"))
	case d.Clock == nil:
		return nil, errors.New("agent: " + i18n.T("agent.err_no_clock"))
	}
	// `cfg.Model` 可以为空（D278 决策 3）：一条 provider 都没配时，程序照样起得来，
	// 状态栏据实显示「未配置模型」，第一次生成由装配根的占位 LLM 给出明确提示。
	// 把空模型当作依赖缺失挡在构造期，等于又把「没配好就别进主窗」捡了回来。
	persona := cfg.Persona
	if persona == nil { // nil = 空规格默认人格（内置 @default + @env）
		persona = NewPersonaComposer(PromptSpec{}, RuntimeEnv{}, nil)
	}
	maxTurns := cfg.MaxTurns
	if maxTurns <= 0 {
		maxTurns = defaultMaxTurns
	}
	threshold := cfg.CompactThreshold
	if threshold <= 0 {
		threshold = DefaultCompactThreshold
	}
	mg := cfg.Manage
	if mg.Mode == "" { // 直接构造 Agent：没有 manage 配置，沿用旧阈值与默认参数
		mg = defaultManage(threshold)
	}
	// 只给档位没给参数（测试与嵌入方常见）时补齐其余默认值，别让零值变成
	// 「warn_at=0 逢请求就提示」「target_ratio=0 永远裁不下来」这种假象。
	if mg.Threshold <= 0 {
		mg.Threshold = threshold
	}
	if mg.WarnAt <= 0 || mg.WarnAt >= 1 {
		mg.WarnAt = 0.85
	}
	if mg.Strategy == "" {
		mg.Strategy = TruncateOldest
	}
	if mg.TargetRatio <= 0 || mg.TargetRatio >= 1 {
		mg.TargetRatio = 0.6
	}
	maxCtx := cfg.MaxContextTokens
	if maxCtx <= 0 {
		maxCtx = DefaultMaxContextTokens
	}
	// 三级计数链②：LLM 适配器可选实现 TokenCounter（D26），实现即覆盖通用估算③。
	var counter port.TokenCounter
	if c, ok := d.LLM.(port.TokenCounter); ok {
		counter = c
	}
	ag := &Agent{
		llm:           d.LLM,
		ui:            d.UI,
		ids:           d.IDs,
		clock:         d.Clock,
		tools:         d.Tools,
		blobs:         d.Blobs,
		memory:        d.Memory,
		inbound:       d.Inbound,
		dayBudget:     d.Budget,
		cfg:           cfg,
		persona:       persona,
		maxTurns:      maxTurns,
		est:           newEstimator(counter),
		baseMaxCtx:    maxCtx,
		baseThreshold: mg.Threshold,
		baseModel:     cfg.Model,
	}
	ag.budget.Store(&budgetNow{maxCtx: maxCtx, compactAt: int(mg.Threshold*float64(maxCtx) + 0.5)})
	ag.manage.Store(&mg)
	ag.model.Store(cfg.Model) // 生成模型初值（/model 热切换，D32）
	ag.think.Store(cfg.Think) // 思考三态初值（nil = 键缺失，D34）
	// 时间感知初值（D317）：cfg 零值 = off（直接构造 Agent 的路径保持旧行为）；
	// 装配根传解析后的档位（off/live/tree）。
	ag.clockMode.Store(cfg.ClockMode)
	// 工作档位初值（MODE-1）：cfg 零值 = B；词表外的值同样落回 B，不让一个拼写错误
	// 变成「没有档位」。
	if tier, ok := normalizeModeTier(cfg.ModeTier); ok {
		ag.modeTier.Store(tier)
	} else {
		ag.modeTier.Store(modeStandard)
	}
	ag.effort.Store(cfg.ReasoningEffort)
	if d.Characters != nil {
		ag.lore = &loreSource{catalog: d.Characters}
	}
	return ag, nil
}

// setModel 切换生成模型（/model，D32）：只改模型名，请求参数其余部分不受影响。
func (a *Agent) setModel(name string) { a.model.Store(name) }

// budgetNow 当前生效的上下文预算快照（两个数一起换，读的人不会看到半新半旧）。
type budgetNow struct {
	maxCtx    int
	compactAt int
}

// maxCtxNow 当前上下文预算 tokens（会话级设置可改，故每次现取）。
func (a *Agent) maxCtxNow() int {
	if b := a.budget.Load(); b != nil {
		return b.maxCtx
	}
	return a.baseMaxCtx
}

// compactAtNow 当前自动压缩阈值 tokens（= 阈值比例 × 预算）。
func (a *Agent) compactAtNow() int {
	if b := a.budget.Load(); b != nil {
		return b.compactAt
	}
	return int(a.baseThreshold*float64(a.baseMaxCtx) + 0.5)
}

// setBudget 会话级上下文预算与压缩阈值的热切换（CFGSC）。
//
// 两处一起改是有意的：阈值是「上限的比例」，只改上限不改阈值等于让会话在旧的绝对
// token 数上压缩，而那个数可能已经超过新上限。传 0 = 那一项回落到启动值。
// 阈值同时写进 manage 快照：压缩轨读的是 manage.Threshold，两处不同步就会出现
// 「/context 显示的阈值与实际触发点不一样」。
func (a *Agent) setBudget(maxCtx int, threshold float64) {
	if maxCtx <= 0 {
		maxCtx = a.baseMaxCtx
	}
	if threshold <= 0 {
		threshold = a.baseThreshold
	}
	mg := a.manageConfig()
	mg.Threshold = threshold
	a.manage.Store(&mg)
	a.budget.Store(&budgetNow{maxCtx: maxCtx, compactAt: int(threshold*float64(maxCtx) + 0.5)})
}

// CompactTokens 自动压缩阈值 tokens（= CompactThreshold × MaxContextTokens）；命令面据此
// 判超长开场白（按上下文窗口的四分之一），与自动压缩用的是同一个数，不各算各的。
func (a *Agent) CompactTokens() int { return a.compactAtNow() }

// LoreFacts 世界书规则（§5.17/D294）：扫描深度、预算 tokens 与上下文预算，给 /lore 展示用。
func (a *Agent) LoreFacts() (depth, budget, maxCtx int) {
	opt := a.cfg.Lore.withDefaults()
	maxCtx = a.maxCtxNow()
	return opt.ScanDepth, int(float64(maxCtx) * opt.BudgetRatio), maxCtx
}

// setThink 切换原生思考三态（/think，D34）：nil = 键缺失态。
func (a *Agent) setThink(v *bool) { a.think.Store(v) }

// lastScript 最近一次 run_code 的程序原文（/code，D320）与当时工具目录的快照（TSC-5）。
type lastScript struct {
	Code    string
	Catalog string
	At      time.Time
}

// recordRunCode 留档最近一次脚本（execTool 在 run_code 调用到达时调用）。catalog 是
// run_code 描述里那段目录（/code 展示用），不是脚本内容的一部分。
func (a *Agent) recordRunCode(code, catalog string, at time.Time) {
	a.lastRunCode.Store(&lastScript{Code: code, Catalog: catalog, At: at})
}

// runCodeState 最近一次脚本留档；nil = 本会话还没跑过脚本。
func (a *Agent) runCodeState() *lastScript {
	return a.lastRunCode.Load()
}

// clockState 当前时间感知档位（D317）：cfg 初值 + /clock 的会话内切换。
func (a *Agent) clockState() string {
	if v, ok := a.clockMode.Load().(string); ok && v != "" {
		return v
	}
	return modeClockOff
}

// setClockMode /clock 的会话内切换（不写配置，D317 决策 5）。
func (a *Agent) setClockMode(v string) { a.clockMode.Store(v) }

// thinkState 取三态开关（wire 规则）：nil = 未显式设置（不发 enable_thinking）。
func (a *Agent) thinkState() *bool { return a.think.Load() }

// ThinkOn 展示规则的开关状态（D34：键缺失视为"开"）。
func (a *Agent) ThinkOn() bool {
	v := a.think.Load()
	return v == nil || *v
}

// setEffort 切换推理档位（/effort，D34）；空串 = 清除（不发送）。
func (a *Agent) setEffort(v string) { a.effort.Store(v) }

// Effort 当前推理档位（"" = 未设，交服务端默认）。
func (a *Agent) Effort() string {
	v, _ := a.effort.Load().(string)
	return v
}

// Sampling 当前生效的采样参数（按当前模型合并了逐模型覆盖，D204）。
//
// SamplingFor 由装配根注入并读装配根自己的原子快照——设置窗「保存并应用」后换掉那份
// 快照即可热生效，不需要重建 Agent。
func (a *Agent) Sampling() port.Sampling {
	if a.cfg.SamplingFor != nil {
		return a.cfg.SamplingFor(a.modelName())
	}
	return a.cfg.Sampling
}

// CurrentEffort 状态行规则（D34）：think off 时 effort 不发送，故显示空。
func (a *Agent) CurrentEffort() string {
	if v := a.think.Load(); v != nil && !*v {
		return ""
	}
	return a.Effort()
}

// modelName 当前生成模型。
func (a *Agent) modelName() string {
	v, _ := a.model.Load().(string)
	return v
}

// CurrentModel 当前生成模型（/model 热切换后的运行值；TUI 状态行经装配根回调读取）。
func (a *Agent) CurrentModel() string { return a.modelName() }

// Run 从当前 Head 出发执行一轮 Turn（§7.1 / §10）：
//   - 流式增量只经 Presenter 进 UI；**一次 Turn（可含多轮"生成+工具"循环）只提交一个
//     不可变节点**（D3/D95 Turn 粒度）：多轮的思考/正文/工具分片按到达序交错累积，
//     Turn 收场（正常/取消/失败/MaxTurns 用尽）时一次性 AppendCommitted。
//   - 节点 ID 在 Turn 开始时预分配，作全部流事件的关联 ID；第 2 轮起构造请求时把
//     未提交缓冲投影为合成消息追加在 Path 之后（模型能看到前几轮的调用与结果）。
//   - 工具级失败转 OK=false 照常回填，不中断 Turn；装配级错误（确认器缺失/报错）
//     为剩余调用补失败结果后随 Turn 节点提交并中止。
//   - 取消 = 已生成部分以 Outcome: cancelled 随 Turn 节点提交后返回 nil（可 /edit 重试）；
//     工具阶段取消 = 补齐中断结果后同样收场（树可装配，主循环经 ctx 收尾）。
//     模型/网络错误 = Outcome: error 提交并返回错误（ErrorEvent 由装配根统一上抛）。
func (a *Agent) Run(ctx context.Context, c *conversation.Conversation) error {
	if c == nil {
		return errors.New("agent: nil conversation")
	}
	if len(c.Path()) <= 1 { // 仅 Root = 空会话
		return errors.New("agent: " + i18n.T("agent.err_empty_conversation"))
	}
	// 工具执行上下文：会话 ID（port，memory_* 会话作用域）+ 会话对象（app 内部，context_compact）。
	ctx = port.WithSessionID(ctx, c.ID)
	ctx = port.WithTurnScope(ctx) // PLGIN：插件注入的每轮配额需要知道当前第几轮
	ctx = withConversation(ctx, c)
	runStart := len(c.Path()) // 任务单次预算只算本轮新增节点（RequestBoundary 闸门用）
	autoTried := false        // 自动压缩轨每次 Run 至多尝试一次（D21 轨2）

	mid := a.ids.MessageID() // 段预分配关联 ID（一段一节点，D95 由 D273 修订）
	buf := newTurnBuffer(mid)
	buf.turnStart = a.clock.Now() // D317：时钟段的「已跑多久」从 Turn 起点起算

	for turn := 0; turn < a.maxTurns; turn++ {
		port.AdvanceTurn(ctx)
		// 单次运行预算（任务 limits.budget_per_run_usd）：在请求边界按本轮已花累计判断。
		if berr := a.runBudgetGateChecked(ctx, c, buf, runStart); berr != nil {
			return berr
		}
		// 请求边界先过每日预算闸门（BUDGET）：到线就在发请求前停，收场并落可见记录。
		if berr := a.budgetGateChecked(ctx, c, buf); berr != nil {
			return berr
		}
		// 工具批之后、下一次请求之前：这里取引导（D273）。有引导才真的切——切了就是
		// 「当前段提交成 assistant 节点 + 引导按到达序写成 user 节点 + 新缓冲」。
		if turn > 0 {
			var cut bool
			var cerr error
			if mid, buf, cut, cerr = a.cutSegment(ctx, c, mid, buf); cerr != nil {
				return fmt.Errorf("%s: %w", i18n.T("agent.err_segment"), cerr)
			}
			_ = cut
		}
		// 请求边界（INJECT）：取当前会话全部待发 steer 注入写进当前 assistant 缓冲。
		// 不判断 Trigger、不记 owedTurn、不起新 Turn。
		took, ierr := a.takeTurnInjects(ctx, mid, buf)
		if ierr != nil {
			if _, cerr := a.finishTurn(ctx, c, buf, conversation.OutcomeError); cerr != nil {
				return fmt.Errorf("%s: %w (commit failed: %v)", i18n.T("agent.err_assemble"), ierr, cerr)
			}
			return fmt.Errorf("%s: %w", i18n.T("agent.err_assemble"), ierr)
		}
		req, marks, err := a.buildRequestTracked(withPromptInfo(ctx, port.InboundPromptInfo{
			Request:  turn + 1,
			Tools:    a.tools != nil && a.cfg.Caps.Tools,
			LastUser: lastUserText(c.Path()),
		}), c, buf)
		if err != nil {
			if buf.onlyInjects() {
				_, _ = a.finishTurn(ctx, c, buf, conversation.OutcomeError) // 退回队列，不提交空节点
			} else {
				a.rollbackTurnInjects(buf, took)
				if _, cerr := a.finishTurn(ctx, c, buf, conversation.OutcomeError); cerr != nil {
					return fmt.Errorf("%s: %w (commit failed: %v)", i18n.T("agent.err_assemble"), err, cerr)
				}
			}
			return fmt.Errorf("%s: %w", i18n.T("agent.err_assemble"), err)
		}
		// 三级计数链（D26）：估算当前请求，按上下文管理档位分派。
		// none 不碰请求也不碰树；truncate 只改本轮请求；compact 走摘要轨（失败回退截断）。
		sentEstimate, _ := a.est.Estimate(ctx, req)
		req, marks, sentEstimate, blocked, tried := a.applyManagement(ctx, c, req, marks, sentEstimate, buf, autoTried)
		if blocked {
			if buf.onlyInjects() {
				a.dropInjectsNoCommit(buf)
			} else {
				a.rollbackTurnInjects(buf, took)
			}
			return ErrContextBudgetBlocked
		}
		if tried {
			autoTried = true
		}
		// 自动压缩会先花一次摘要生成的钱（BUDGET 已入账）：发出主请求前再查一次台账，
		// 避免压缩本身把额度推过线后仍把主请求发出去。
		if berr := a.budgetGateChecked(ctx, c, buf); berr != nil {
			return berr
		}
		// 留档在压缩之后：`/context last` 要看的是「真正发出去的那份」，
		// 压缩前后的差异正是最容易被误读的地方。
		a.saveLast(a.clock.Now(), c.ID, req, marks)
		stream, err := a.llm.Generate(ctx, req)
		if err != nil {
			// 请求未发出：本轮新增的注入退回队列；段只有注入时不提交空节点。
			// 发起阶段被取消按取消提交（与断流取消同 §10），其余落 error 节点。
			if !buf.onlyInjects() {
				a.rollbackTurnInjects(buf, took)
			}
			if ctx.Err() != nil {
				return a.finishCanceled(ctx, c, buf, "agent.err_commit_cancel")
			}
			return a.finishWithError(ctx, c, buf, err, "agent.err_start")
		}
		// 请求已发出才铺实时注入块：发起失败会退回队列，不应在转写里留下未落树的块。
		a.emitTurnInjects(ctx, mid, buf, took)
		calls, recvErr := a.consume(ctx, stream, buf, mid)
		calls = a.normalizeCalls(calls)
		if recvErr == nil && ctx.Err() != nil {
			recvErr = ctx.Err() // 断流恰好落在取消瞬间：以取消为准
		}
		// 工具执行（D95 先执行后提交）：结果分片入缓冲，随 Turn 节点一次性入树。
		// 非 done 终态不执行——半截调用不进缓冲（§10 取消提交语义）。
		var toolErr error
		if recvErr == nil {
			toolErr = a.runTools(ctx, buf, mid, calls)
		}
		cont, err := a.settleRound(ctx, c, &mid, &buf, calls, recvErr, toolErr, sentEstimate)
		if err != nil {
			return err
		}
		if !cont {
			return nil
		}
		// 仍有调用 → 下一轮：请求构造会把未提交缓冲投影进上下文。
	}
	// MaxTurns 用尽：先提交已累积的 Turn 节点再报错。
	if _, cerr := a.finishTurn(ctx, c, buf, conversation.OutcomeDone); cerr != nil {
		return fmt.Errorf("%w (commit failed: %v)", ErrMaxTurns, cerr)
	}
	// 这条提示必须看得见（Attention=true）：撞线时本轮只做了一半，而错误事件的归宿是折叠条
	// （D323）——用户会以为任务失败，不知道该说一句「继续」。节点终态仍是 done（半截工作
	// 在树里是有效上下文），所以能接着跑的前提只能靠这句话交代。
	_ = a.ui.Emit(ctx, port.NoticeEvent{
		Text:      i18n.Tf("agent.notice.max_turns", "n", a.maxTurns),
		Attention: true,
	})
	return &maxTurnsError{n: a.maxTurns}
}

// finishTurn 提交 Turn 节点并广播（每 Turn 恰一次，D95）：parent 取提交时的 Head
// （mid-turn 的 compact 摘要可能已前移 Head，节点挂到最新 Head 之下保持路径线性）。
// INJECT：段内只有注入分片、没有任何模型产出时不提交空节点，注入退回队列。
func (a *Agent) finishTurn(ctx context.Context, c *conversation.Conversation, buf *turnBuffer, outcome conversation.Outcome) (conversation.Message, error) {
	if buf.onlyInjects() {
		a.dropInjectsNoCommit(buf)
		return conversation.Message{}, nil
	}
	node := buf.commit(c.Head, a.clock.Now(), outcome, a.modelName())
	if err := c.AppendCommitted(node); err != nil {
		if a.injects != nil && len(buf.injects) > 0 {
			a.injects.requeueTurnInjections(buf.injects)
			buf.injects = nil
		}
		return conversation.Message{}, err
	}
	// 会话标题（D309）：Turn 收场才交出去——标题跟着一整轮的回答到齐，而写回会话元数据
	// 是 Session 的事（Agent 不改会话的标题）。
	if buf.title != "" {
		a.genTitle.Store(buf.title)
	}
	_ = a.ui.Emit(ctx, port.CommittedEvent{Message: node})
	// INJECT：含注入分片的段提交后持久化并确认回执（写盘失败退回队列）。
	if a.injects != nil && len(buf.injects) > 0 {
		items := buf.injects
		buf.injects = nil
		if err := a.injects.segmentCommitted(ctx, node, items); err != nil {
			return node, err
		}
	}
	return node, nil
}

// takeTurnInjects 请求边界取 steer 注入写进缓冲（INJECT）。返回本次新增枚数，供请求
// 未发出时撤回。Agent 未接会话桥时为空操作。
func (a *Agent) takeTurnInjects(ctx context.Context, mid conversation.MessageID, buf *turnBuffer) (int, error) {
	if a.injects == nil {
		return 0, nil
	}
	items, err := a.injects.takeTurnInjections(ctx)
	if err != nil {
		return 0, err
	}
	if len(items) == 0 {
		return 0, nil
	}
	buf.addInjects(items)
	return len(items), nil
}

// emitTurnInjects 向界面广播本批进入缓冲的注入分片（非持久化实时事件）。
func (a *Agent) emitTurnInjects(ctx context.Context, mid conversation.MessageID, buf *turnBuffer, n int) {
	if n <= 0 || len(buf.injects) == 0 {
		return
	}
	start := len(buf.injects) - n
	if start < 0 {
		start = 0
	}
	for _, it := range buf.injects[start:] {
		_ = a.ui.Emit(ctx, port.InjectPartEvent{
			MessageID: mid,
			Part: conversation.InjectPart{
				Source: it.source,
				Trust:  it.trust,
				Parts:  append([]conversation.Part(nil), it.parts...),
			},
		})
	}
}

// rollbackTurnInjects 撤回本次请求边界新增的 n 枚注入并放回队列（不确认回执）。
func (a *Agent) rollbackTurnInjects(buf *turnBuffer, n int) {
	if n <= 0 || a.injects == nil {
		return
	}
	dropped := buf.dropLastInjects(n)
	a.injects.requeueTurnInjections(dropped)
}

// dropInjectsNoCommit 把缓冲里的注入分片全部退回队列并清掉（不提交节点）。
func (a *Agent) dropInjectsNoCommit(buf *turnBuffer) {
	if len(buf.injects) == 0 {
		return
	}
	dropped := buf.dropLastInjects(len(buf.injects))
	if a.injects != nil {
		a.injects.requeueTurnInjections(dropped)
	}
}

// TakeTitle 取走本轮服务端生成的会话标题并清空（D309）。没有则返回空串——
// 空不是错误：被拒答、端点没开、或回答结束时也没等到标题，都走这条回落路径。
func (a *Agent) TakeTitle() string {
	s, _ := a.genTitle.Swap("").(string)
	return strings.TrimSpace(s)
}

// UsageReport /usage 的用量汇总（§7.3，三级计数链 D26 的展示面）。
type UsageReport struct {
	Estimate  int     // 当前上下文占用（②精确 / ③估算）
	Exact     bool    // 是否精确计数（适配器 TokenCounter 生效）
	MaxCtx    int     // 上下文预算 tokens
	CompactAt int     // 自动压缩阈值 tokens
	Ratio     float64 // ③的服务端 usage 校准比值
	SumIn     int     // Path 内累计输入 tokens（服务端实测）
	SumOut    int     // Path 内累计输出 tokens（服务端实测）
	// Money Path 内累计费用（D205/D392；单价未声明的回合不计入），**按币种分桶**、
	// 金额降序。不同币种的钱不相加，也不换算。
	Money []port.UsageMoney
	// Mixed 金额跨了币种的生成次数：那几次的钱有一部分不在 Money 里（另一种币）。
	Mixed   int
	Gen     int // Path 内带用量的生成次数
	LastIn  int // 最近一次实测输入 tokens
	LastOut int // 最近一次实测输出 tokens
	// 分项累计（D308）：端点没报的项恒为 0，展示时整行省略。
	SumCacheRead  int // Path 内累计命中缓存的输入 tokens（已含在 SumIn 里）
	SumCacheWrite int // Path 内累计写入缓存的输入 tokens（已含在 SumIn 里）
	SumThinking   int // Path 内累计推理 tokens（已含在 SumOut 里）
	SumSafety     int // Path 内累计审核 tokens（独立计费，不含在 SumIn/SumOut 里）
	// Lore 本轮世界书激活情况（D294）：条数、token 与被预算挡掉的条数。
	Lore LoreActivation
	// Budget 当日花费与预算状态（BUDGET）：nil = 未接预算台账（直接构造的 Agent）。
	Budget *port.BudgetStatus
}

// CachePct 输入侧的缓存命中占比（0–100 的整数，四舍五入）；没有输入时返回 0。
func (r UsageReport) CachePct() int {
	if r.SumIn <= 0 || r.SumCacheRead <= 0 {
		return 0
	}
	return int(float64(r.SumCacheRead)*100/float64(r.SumIn) + 0.5)
}

// UsageReport 汇总当前上下文估算与树上实测用量（估算走三级链，实测直接读节点）。
func (a *Agent) UsageReport(ctx context.Context, c *conversation.Conversation) (UsageReport, error) {
	if c == nil {
		return UsageReport{}, errors.New("agent: nil conversation")
	}
	req, err := a.buildRequest(ctx, c, nil)
	if err != nil {
		return UsageReport{}, fmt.Errorf("%s: %w", i18n.T("agent.err_assemble"), err)
	}
	est, exact := a.est.Estimate(ctx, req)
	rep := UsageReport{
		Estimate:  est,
		Exact:     exact,
		MaxCtx:    a.maxCtxNow(),
		CompactAt: a.compactAtNow(),
		Ratio:     a.est.ratio,
		Lore:      a.loreActivation(ctx, c, c.Path()),
	}
	money := map[string]float64{} // 币种桶（D392）：先攒桶，出参再排成切片
	for _, m := range c.Path() {
		if m.Usage.InputTokens == 0 && m.Usage.OutputTokens == 0 {
			continue
		}
		rep.SumIn += m.Usage.InputTokens
		rep.SumOut += m.Usage.OutputTokens
		if m.Usage.CostUSD != 0 {
			money[m.Usage.Currency()] += m.Usage.CostUSD
		}
		if m.Usage.CostMixed {
			rep.Mixed++
		}
		rep.SumCacheRead += m.Usage.CacheRead
		rep.SumCacheWrite += m.Usage.CacheWrite
		rep.SumThinking += m.Usage.Thinking
		rep.SumSafety += m.Usage.Safety
		rep.Gen++
		rep.LastIn, rep.LastOut = m.Usage.InputTokens, m.Usage.OutputTokens
	}
	rep.Money = moneyOf(money)
	if a.dayBudget != nil {
		if st, berr := a.dayBudget.Status(c.ID); berr == nil {
			rep.Budget = &st
		}
	}
	return rep, nil
}

// moneyOf 币种桶 → 展示用的金额切片：金额降序，同额按币种代码（顺序不随 map 抖动）。
// 空桶给 nil——「一次都没折算」与「折算结果是 0」是两件事（D205）。
func moneyOf(buckets map[string]float64) []port.UsageMoney {
	if len(buckets) == 0 {
		return nil
	}
	out := make([]port.UsageMoney, 0, len(buckets))
	for cur, v := range buckets {
		out = append(out, port.UsageMoney{Currency: port.NormalizeCurrency(cur), Amount: v})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Amount != out[j].Amount {
			return out[i].Amount > out[j].Amount
		}
		return out[i].Currency < out[j].Currency
	})
	return out
}

// assembleOpts 本轮装配规则（§7.1）：附件库 + 思考回传（D42）+ 视觉能力（D173）。
func (a *Agent) assembleOpts() assembleOpts {
	m := a.clockState()
	return assembleOpts{blobs: a.blobs, echoThinking: a.cfg.EchoThinking, vision: a.cfg.Caps.Vision,
		files: a.cfg.ServerCaps.Files, clockTree: m == modeClockTree}
}

// buildRequest 装配本轮请求：一条 system 提示 + Path 全量 + 记忆 + 工具清单（§7.1）。
// Turn 粒度（D95）：buf 非空时把未提交缓冲投影为合成 assistant 消息追加在 Path 尾部——
// 第 2 轮起模型能看到本 Turn 前几轮的调用与结果（合成节点不进树，仅本次请求可见）。
func (a *Agent) buildRequest(ctx context.Context, c *conversation.Conversation, buf *turnBuffer) (port.GenerateRequest, error) {
	req, _, err := a.buildRequestTracked(ctx, c, buf)
	return req, err
}

// buildRequestTracked 与 buildRequest 同一套装配，多回一张「哪一段是什么」的清单
// （/context 用，§7.1）。清单在追加处顺手记下，不从成品反推——反推只能靠位置猜。
func (a *Agent) buildRequestTracked(ctx context.Context, c *conversation.Conversation, buf *turnBuffer) (port.GenerateRequest, []sectionMark, error) {
	// 会话 ID 进 ctx（D340/TSC-4）：工具源按会话给声明，折叠的激活集合也按会话算。
	// Run 路径本来就带（Agent.Run 设一次）；命令面（/context）从外部拿到的 ctx 没有，
	// 这里补齐——否则同一份装配在命令视图里会少掉已激活的折叠工具。
	if _, ok := port.SessionIDFrom(ctx); !ok {
		ctx = port.WithSessionID(ctx, c.ID)
	}
	treePath := c.Path()
	if buf != nil && !buf.empty() {
		treePath = append(treePath, buf.inFlight())
	}
	labeled, err := assemblePathLabeled(ctx, treePath, a.assembleOpts())
	if err != nil {
		return port.GenerateRequest{}, nil, err
	}
	msgs := make([]port.PromptMessage, 0, len(labeled)+1)
	var marks []sectionMark
	// persona 恒回传（D20）：树内 persona 在位则由该 persona 充当 system；否则按人格模块树兜底注入（D144）。
	var personaText string
	if len(treePath) > 1 && treePath[1].Role == conversation.RoleSystem {
		personaText = messageContentText(treePath[1])
	} else {
		sysText, _ := a.persona.Compose()
		personaText = sysText
		msgs = append(msgs, port.PromptMessage{
			Role:    port.PromptSystem,
			Content: []port.PromptPart{{Kind: port.PromptText, Text: sysText}},
		})
		marks = append(marks, sectionMark{Msg: 0, Part: 0, Kind: labelPersona})
	}
	base := len(msgs)
	for i, am := range labeled {
		msgs = append(msgs, am.Msg)
		marks = append(marks, sectionMark{Msg: base + i, Part: -1, Kind: am.Label, Detail: am.Detail})
	}
	// 插件静态提示词段（PLGIN）：persona 之后、历史之前的前缀区；关掉 plugin_prompt 不调用。
	msgs, marks = a.attachPluginSections(ctx, msgs, marks)
	msgs, marks = a.attachLore(ctx, c, treePath, msgs, marks)
	msgs, marks = a.attachSystemNotes(ctx, c, msgs, marks)
	// 会话尾部指令（§5.17/D243）：角色卡的 post_history_instructions 展开稿存在会话元数据
	// `Tail` 里，开关打开且非空时在**历史之后**追加一条 system。这条展开稿是元数据不是节点——不进
	// 水位、不进树，只影响本次请求；位置放在最末是尾部指令的语义（"历史之后"）所要求的。
	if a.cfg.ApplyPostHistory && strings.TrimSpace(c.Tail) != "" {
		msgs = append(msgs, port.PromptMessage{
			Role:    port.PromptSystem,
			Content: []port.PromptPart{{Kind: port.PromptText, Text: c.Tail}},
		})
		marks = append(marks, sectionMark{Msg: len(msgs) - 1, Part: 0, Kind: labelTail})
	}
	// 时间感知（D317）：尾部一条**临时 user 注记**（D394），装配时生成——每个工具轮拿到
	// 当下时刻，且永远排在最后一个缓存断点之后。
	msgs, marks = a.appendClockTail(buf, msgs, marks)
	// 人格尾注入（PRESET）：[[tail]] 展开稿存在会话元数据 PersonaTail，每轮排在时间注记之后、
	// 档位之前作为临时 system 发出（不进树、不进水位，永远在缓存断点之后）。
	msgs, marks = a.appendPersonaTail(c, msgs, marks)
	// 工作档位（MODE-1）：尾部 system，位置在所有缓存前缀之后；人格不带 `@mode` 时不发。
	msgs, marks = a.appendModeTail(personaText, msgs, marks)
	// 无人值守说明：同样是尾部 system（所有缓存前缀之后），仅无人值守且未被配置关掉时发。
	msgs, marks = a.appendUnattendedTail(msgs, marks)

	req := port.GenerateRequest{
		Model:    a.modelName(),
		Messages: msgs,
		Params:   a.Sampling(),
		Budget:   a.cfg.Budget,
		// 会话标题（D309）：只在这一轮问——用户的第一条消息、标题还没被 /title 改过、
		// 整条降级链都认这一项。拿到就关：下一条消息起路径上不止一条 user，条件自然不成立。
		Title: a.cfg.TitleEnabled && a.cfg.ServerCaps.Title &&
			(buf == nil || buf.empty()) && firstUserTurn(c) && titleEditable(c),
	}
	// 服务端阅读（D310）：本地抓取只拿到壳子时，这一轮把请求交给服务端读链接。
	//
	// 代价必须写在明处：服务端工具与本地工具在协议里不能同时声明，所以**这一轮没有
	// function tools**——模型只能读链接、然后回答。也正因如此只切一次（retryURLs
	// 消费即清），撞了墙再撞第二次没有意义。
	if buf != nil && len(buf.retryURLs) > 0 {
		urls := buf.retryURLs
		buf.retryURLs = nil
		if a.cfg.ReadURL && a.cfg.ServerCaps.ReadURL && urlInLastUserMessage(c, urls) {
			req.ServerTools = []string{port.ServerCapReadURL}
		}
	}
	// 思考参数（D34 + D173）：两道闸门。`/think` 是总开关，off 时 reasoning_effort
	// 与 enable_thinking 一律不发（覆盖 /effort）；整条链没有思考能力时两个参数同样
	// 不发——发了也只会换来一次 400 与一次剥离重试。
	// 键缺失（nil）不发布尔：缺省零字段变化。
	if a.cfg.Caps.Reasoning {
		think := a.thinkState()
		if think != nil {
			req.Params.Thinking = think
		}
		if think != nil && !*think {
			req.Params.ReasoningEffort = ""
		} else {
			req.Params.ReasoningEffort = a.Effort()
		}
	}
	// 插件每请求尾注（PLGIN）：在缓存断点之后（时间注记同槽位），Trust 缺省围栏。
	msgs, marks = a.appendPluginNotes(ctx, req, msgs, marks)
	req.Messages = msgs
	// 工具清单（D173）：链上没有工具能力就整份不发。只省声明不够——模型会因为
	// 看到工具而尝试调用，而那条路本来就走不通。
	//
	// 服务端工具在位的这一轮同样不发：协议里两类工具不能同时声明（D310）。
	if msgs, marks, err = a.attachToolsAndCatalog(ctx, &req, msgs, marks); err != nil {
		return port.GenerateRequest{}, nil, err
	}
	return req, marks, nil
}

// attachToolsAndCatalog 工具清单与隐藏工具目录（D173 / TSC-4）：两件事用同一个判据
// （本轮发不发工具面），所以放在一处算，免得「声明发了、目录没发」这类半截状态。
//
// 目录放在工具清单求取之后，位置仍是所有缓存前缀之后（尾部 system）。
func (a *Agent) attachToolsAndCatalog(ctx context.Context, req *port.GenerateRequest, msgs []port.PromptMessage, marks []sectionMark) ([]port.PromptMessage, []sectionMark, error) {
	toolsOn := len(req.ServerTools) == 0 && a.tools != nil && a.cfg.Caps.Tools
	var specs []tool.Spec
	if toolsOn {
		var err error
		specs, err = a.tools.Specs(ctx)
		if err != nil {
			return msgs, marks, fmt.Errorf("%s: %w", i18n.T("agent.err_tools"), err)
		}
		// none 档摘掉模型侧的自助压缩工具；/compact 是用户动作，不在这里。
		req.Tools = dropCompactTool(specs, a.manageMode())
	}
	// 本轮回传给目录的「另行摘掉」名单：折叠之外的摘除（manage none 的 context_compact）
	// 不该出现在隐藏目录里（见 port.ToolCatalog）。
	excluded := make([]string, 0, len(specs))
	declared := make(map[string]bool, len(req.Tools))
	for _, s := range req.Tools {
		declared[s.Name] = true
	}
	for _, s := range specs {
		if !declared[s.Name] {
			excluded = append(excluded, s.Name)
		}
	}
	msgs, marks = a.appendDeferredTail(ctx, toolsOn, excluded, msgs, marks)
	req.Messages = msgs
	return msgs, marks, nil
}

// memoryBlock 构造记忆注入块（§7.1 承载 / D337）：每轮问一次 MemorySource 要注入什么，
// 宿主只加段标题、按软预算硬截断，块内排版原样保留（插件接管后排版归插件）。
// 读取失败静默跳过：记忆坏了不该挡住对话。
func (a *Agent) memoryBlock(ctx context.Context, msgs []port.PromptMessage, id conversation.ID) (string, string) {
	if a.memory == nil {
		return "", ""
	}
	budget := a.memoryBudget(ctx, msgs)
	// 工具面信号（D345）：与本轮是否给模型挂工具同一判据（ServerTools 场景在 tools 为
	// nil 时同样不成立），预算与信号出自同一次装配。
	query := port.MemoryQuery{BudgetTokens: budget, ToolsAvailable: a.tools != nil && a.cfg.Caps.Tools}
	blk, err := a.memory.Recall(ctx, id, query)
	if err != nil || strings.TrimSpace(blk.Text) == "" {
		return "", ""
	}
	// 段标题也占预算：截断留出它的份额，否则「截到预算」之后还是会超。
	if b := budget - estimateTokens(modeltext.MemoryHeading); budget > 0 && b > 0 {
		budget = b
	}
	text, cut := truncateToBudget(blk.Text, budget)
	if cut {
		// 截断点由宿主挑，插件控制不了（所以要自己裁，D337 决策 6）。记在段细目上而不是
		// 写日志：这一段在 /context 里可见，用户能直接看到记忆被砍了。
		blk.Detail = strings.TrimPrefix(blk.Detail+"+truncated", "+")
	}
	return modeltext.MemoryHeading + text, blk.Detail
}

// memoryBudget 本轮记忆段的软预算（D337 决策 6）：窗口上限减去已装配部分与输出预留，
// 且不超过窗口的四分之一——记忆是召回材料，不该把本轮对话挤出去。0 = 不给建议。
func (a *Agent) memoryBudget(ctx context.Context, msgs []port.PromptMessage) int {
	maxCtx := a.maxCtxNow()
	if maxCtx <= 0 {
		return 0
	}
	used, _ := a.est.Estimate(ctx, port.GenerateRequest{Messages: msgs})
	left := maxCtx - used - a.cfg.Budget.MaxOutputTokens
	if left <= 0 {
		return 0
	}
	if limit := maxCtx / 4; left > limit {
		return limit
	}
	return left
}

// truncateToBudget 按预算硬截断（按 token 估算的前缀），返回裁剪后的文本与是否裁过。
// 用估算而不是精确计数：这里是兜底，逐次探测精确计数会让每轮多打几次计数接口。
func truncateToBudget(text string, budget int) (string, bool) {
	if budget <= 0 || estimateTokens(text) <= budget {
		return text, false
	}
	runes := []rune(text)
	lo, hi := 0, len(runes) // 前缀的估算值随长度单调，二分找最长可留前缀
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if estimateTokens(string(runes[:mid])) <= budget {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return string(runes[:lo]), true
}
