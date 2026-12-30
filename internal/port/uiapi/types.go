// Package uiapi 是界面层与装配根之间的契约类型：快照、补丁、管理面接口与枚举档。
//
// 这些类型原本长在 uigui 包里，装配根为实现管理面而 import uigui，于是「不带图形
// 界面的构建」也被迫链进 Gio。类型挪到这里之后，两端各自 import 这个叶子包：
// uigui 用别名保持原名字，boot 只认契约、不再 import 渲染层。
package uiapi

import (
	"context"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

var _ = port.FallbackLink{}

// ProfilesSnapshot profile 区快照（D110③）：当前生效 profile + 可用清单。
type ProfilesSnapshot struct {
	Current string   // 本次启动生效的 profile 名（--profile 或指针决定）
	Items   []string // profiles/ 下可用清单（含 config.json 的目录）
}

// ProfilesManager profile 管理面（D110③/修订④，装配根实现）：设置窗 profile 区
// 数据面与三动作。切换/新建/复制均重启生效（profile 进程级，运行态不热切）；
// 复制语义 = 仅复制配置（新 profile 以当前 profile 的 config.json 为底，不带会话
// /记忆/附件数据）。
type ProfilesManager interface {
	Snapshot() ProfilesSnapshot
	Create(name string) error // 模板 config 新建
	Copy(name string) error   // 以当前 profile 配置为底新建（仅配置）
	Switch(name string) error // 原子写根指针（重启生效）
}

// ProviderKeySnapshot provider 密钥池单槽快照（D173）：Label = 展示名；
// Saved = 引用是 `secret:<名>`（值在库里，Ref 给名字供展示与「沿用键名」）；
// Plain = 引用是明文（**只标形态、永不含值**，D35：密钥只写不回显）。
type ProviderKeySnapshot struct {
	Label string // 展示名（空 = 「第 N 把」）
	Saved bool   // true = 引用形如 secret:<名>（已入库）
	Plain bool   // true = 引用是明文（不回显值，只标形态）
	Ref   string // 仅 Saved：`secret:<名>`（只含名、永不含值）
}

// ProviderModelSnapshot provider 模型条目快照（D173）：能力位取**生效值**
// （缺省时按协议缺省），CapsExplicit 区分「缺省」与「显式声明」——只有用户真动过
// 能力位才把能力位固化成显式声明。
type ProviderModelSnapshot struct {
	Name          string
	Caps          []string // 生效能力名（port.CapTools/CapReasoning/CapVision 的子集）
	CapsExplicit  bool     // false = 键缺失（按协议缺省）
	ContextWindow int      // 该模型上下文窗口 tokens（0 = 不声明，跟随全局）
	Enabled       bool     // 是否启用（D180：键缺失 = true；不启用 = 保留声明但不参与选型）
	// CostIn / CostOut 单价，**每百万 token**（D205，与厂商报价同规则）；0 = 未声明，
	// 未声明就不折算费用（宁可没有数，也不给一个猜的）。
	CostIn  float64
	CostOut float64
	// CostCacheRead / CostCacheWrite / CostCacheWrite1h 缓存三档单价（每百万 token，
	// D392）；nil = 未填（回落输入价），非 nil 的 0 = 该项免费——指针区分两者。
	CostCacheRead    *float64
	CostCacheWrite   *float64
	CostCacheWrite1h *float64
	// Currency 这几格单价的币种（ISO-4217 三字母）；空 = USD。
	Currency string
}

// ProviderSnapshot provider 编辑区单条快照（D110②/③）：模型条目与密钥池都以结构化
// 列表呈现；APIKey 只写不回显（D35），不进快照。Kind 供折叠卡片摘要。
type ProviderSnapshot struct {
	Name        string
	Kind        string // 协议（空 = openai-chat，读侧归一展示）
	BaseURL     string
	Models      []ProviderModelSnapshot
	Tokenizer   string
	Unsupported string // 逗号分隔
	Keys        []ProviderKeySnapshot
	Primary     bool // 是否当前 primary
}

// ProviderKeyPatch provider 密钥池单槽提交：Value 空 = 保持不变（含沿用键名，
// D161 落点③——原引用名从写入磁盘 config 按槽位下标读取）；Value 以 `secret:` 开头 = 照写
// 引用（不进库）；否则明文写库后 config 只落引用。Label 空 = 不留展示名。
type ProviderKeyPatch struct {
	Value string
	Label string
}

// ProviderModelPatch provider 模型条目提交：Caps nil = 保持原声明（键缺失
// 与显式都原样保留）；非 nil（含空数组）= 以本次为准（显式声明）。ContextWindow 0 = 不声明。
// Disabled = true 时写入磁盘为显式 `enabled: false`（D180）；缺省（false）= 启用、不落键。
// 用「禁用」而不是「启用」命名，是为了让零值等于默认行为：忘了填的提交不会把模型全关掉。
type ProviderModelPatch struct {
	Name          string
	Caps          *[]string
	ContextWindow int
	Disabled      bool
	// CostIn / CostOut 单价（每百万 token，D205）；0 = 不声明（界面留空即此值）。
	CostIn  float64
	CostOut float64
	// CostCacheRead / CostCacheWrite / CostCacheWrite1h 缓存单价（每百万 token，D392）：
	// nil = 不声明（删键，启动按回落链解析）；非 nil 含 0 = 显式声明（0 表示免费）。
	CostCacheRead    *float64
	CostCacheWrite   *float64
	CostCacheWrite1h *float64
	// Currency 单价币种（ISO-4217 三字母）；空 = 删键（按 USD）。
	Currency string
}

// ProviderPatch provider 编辑区单条提交（Apply 全量替换规则）。Orig = 编辑前的
// 原名（cmd 侧按原名保留原条目的无关键；空 = 新增条目）。
type ProviderPatch struct {
	Orig        string
	Name        string
	Kind        string // 协议（起进编辑面）；空 = openai-chat
	BaseURL     string
	Keys        []ProviderKeyPatch
	Models      []ProviderModelPatch
	Tokenizer   string
	Unsupported string // 逗号分隔
}

// ProbeOutcome 一次能力探测的结果快照（D174）：设置窗「探测能力」按钮经
// ProviderManager.Probe 走与 `/model probe` 同一条写回逻辑，只把结论带回界面展示。
type ProbeOutcome struct {
	Provider string
	Model    string
	Results  []port.ProbeResult
	// Written 是否真的写回了 config（无明确结论且声明没变 = false）。
	Written bool
	// Pending 该模型还没写进配置（编辑区新加、尚未应用）：结论只回填到勾选，
	// 等「应用 provider 变更」一并写入磁盘（D181）。此时 Written 恒 false。
	Pending bool
}

// FallbackLink 降级链一项（D173/D176 规则三）。定义在 port：写回规则要挪进 app 与
// 装配根，两边都得认这份形状，而 uigui 不能成为公共依赖。
type FallbackLink = port.FallbackLink

// ProviderChoice 「模型」页降级链编辑用的 provider 选项：名字 + 该 provider 声明的模型名。
// 与 ProviderManager 的编辑面分开——那边编辑 provider 本体（怎么连），这里只挑路由目标。
//
// BaseURL / KeyRef（D222）：「联网」与「语音」页的「填入」按钮用这两个字段把某个服务的端点与
// 密钥引用抄进独立配置。KeyRef 只会是 `secret:<名>` 或空（明文永不出编辑区）。
type ProviderChoice struct {
	Name    string
	Models  []string
	BaseURL string
	KeyRef  string
}

// WebProviderView 联网提供商一条的编辑视图（D200/D222）：kind 决定怎么连，其余字段按
// kind 取用（与 cmd 侧 webProvider 同构）。端点与密钥可以自己填，也可以借某个
// model.providers 条目——From 只是「借」的那条，不再决定端点与密钥的唯一来源。
// 密钥**永不回显**：只给形态标记（Saved = config 里是 `secret:<名>` 引用、Plain = 明文、
// Ref = 仅 Saved 时的引用名）。
type WebProviderView struct {
	Kind     string // 搜索侧 deepseek|brave；抓取侧 deepseek|local
	From     string // 借哪个 model.providers（deepseek 缺省 = "deepseek"）
	BaseURL  string // 端点（空 = 借 From 的；都没填 = 报因）
	Country  string // 仅 brave
	Lang     string // 仅 brave
	Count    int    // 仅搜索：这一家的缺省条数（0 = 用 web.search.count）
	KeySaved bool
	KeyPlain bool
	KeyRef   string
}

// WebProviderPatch 联网提供商一条的提交（D200/D222）。Key 空 = 保持原值（只写不回显）；
// `secret:` 前缀照写引用，否则明文转进密钥库（与 provider 页同规则）。定义在 port，
// 理由同 FallbackLink。
type WebProviderPatch = port.WebProviderPatch

// ProviderManager provider 列表管理面（D110②/③，装配根实现）：设置窗 provider
// 编辑区数据面 + 全量应用 + 连通性测试。provider 变更重启生效（base_url/api_key/
// tokenizer 构造期固化，port.LLM 不可热换）；Test = 真实最小请求（/models，短超时）。
type ProviderManager interface {
	Snapshot() []ProviderSnapshot
	// Apply 全量替换 model.providers（primary 须命中列表；删除 = 缺席；cmd 侧
	// 校验与 fallback 悬挂引用清理，泛键写回保留各条目无关键）。
	Apply(primary string, providers []ProviderPatch) error
	// Test 连通性测试（真实最小请求；调用方 goroutine 负责，不进帧循环）。
	Test(p ProviderPatch) error
	// Models 拉取该 provider 的模型列表（GET /models，短超时；调用方 goroutine 负责）。
	// 只读：不改配置、不设主。返回顺序按服务端响应（去重）。
	Models(p ProviderPatch) ([]string, error)
	// Probe 对某模型发起三项能力探测并写回判定明确的结果（D174）：与
	// `/model probe` 走**同一条**写回逻辑（装配根 probeModel），只是把结论带回界面。
	// 调用方 goroutine 负责（三次真请求，可能数十秒，不进帧循环）。
	Probe(model string, p ProviderPatch) (ProbeOutcome, error)
}

// PromptModuleView 人格模块树单个节点的编辑视图（D144）。定义在 port，理由同
// FallbackLink（数据面真源 = config `prompts.modules`）。
type PromptModuleView = port.PromptModuleView

// BuiltinModuleView 内置只读模块展示项（D144，`@default`/`@env` 及其子模块）：
// 设置窗列出并可一键加入人格引用；不可改名/删除。
type BuiltinModuleView struct {
	Name  string // 引用名（含 @ 前缀）
	Label string // 中文说明
}

// SettingsSnapshot 设置窗核心档快照（开窗现取；同 Status 规则线程安全回调）。
// Permission/Model/Think/Effort 由装配根取运行态（等级活槽与 Agent 访问器），
// 其余取 config 文件；密钥永不进快照（D35 只写不回显）。provider 编辑数据面走
// ProviderManager（D110②），不在本快照。MCPServers/Plugins 只读展示（编辑走
// 高级页 raw JSON）；RawJSON = config.json 原文（高级页，解析失败不阻断开窗）。
type SettingsSnapshot struct {
	Permission string // 规范值 read-only|strict|permissive|full-access（perm.Level）
	// PermMax 部署级权限上限（PERM）："" = 不设上限。
	PermMax string
	// Unattended 无人值守开（D185）：运行态现取，与 Permission 同规则。
	Unattended bool
	Model      string
	Think      bool
	Effort     string // "" = 未设（D34 清除态）
	Hotkey     string // "" = 默认 Alt+A
	Theme      string // "" = system
	// ThemePreset 配色预设：读侧已归一为有效键值（缺失/未知 = aqua）。
	ThemePreset string
	// Lang 界面语言（D275/§7.8）：auto | zh | en；"" = auto。**启动时定一次**，保存只
	// 改配置，本进程的文案不换（界面提示重启）。
	Lang string
	// Placeholder 自定义输入框占位文字（D279/§7.8）：不翻译，"" = 用内置文案（随语言）。
	Placeholder  string
	Scale        float64 // D90：元素缩放倍率；0 = 缺省 1.0（表单归一）
	FontSize     float64 // D90：正文字号 sp；0 = 缺省 15（表单归一）
	WindowWidth  int     // D90：主窗像素宽；0 = 缺省 608×460dp
	WindowHeight int

	// 全量分组页（D110③）：输出 / 限制 / 提示词 / MCP 与插件 / 高级。
	Notify bool
	TTS    bool
	// OutputFile 回答镜像文件路径（config `output.file`；空 = 关）。
	OutputFile       string
	MaxTurns         int
	MaxContextTokens int
	CompactThreshold float64
	// 上下文管理（context.manage）：三档与截断参数，读侧给生效值（键缺失 = compact /
	// oldest / 0）。档位决定「压缩阈值」那一行说不说得通，所以界面必须知道它。
	ContextMode      string
	ContextStrategy  string
	ContextKeepTurns int
	// ContextOffNote / ContextOffDate 常驻说明与日期说明是否被关掉（context.disabled）。
	// 两项都关 = 请求里不再出现常驻说明段。
	ContextOffNote bool
	ContextOffDate bool
	// ContextOffBranch 回退提示是否被关掉（context.disabled 的 branch_note）：事件型，
	// 不进「常驻说明」那个总开关。
	ContextOffBranch bool
	// ContextOffUnattended 无人值守尾部说明是否被关掉（context.disabled 的 unattended）：
	// 只在无人值守会话里出现，与上面两项不同组。
	ContextOffUnattended bool
	// WarnAt / TargetRatio 两个比例（context.manage.warn_at 与 truncate.target_ratio），
	// 读侧给生效值（0.85 / 0.6）——页面按档位解释它们，不能另算一个数。
	WarnAt      float64
	TargetRatio float64
	// CompactPromptFile 自定义压缩提示词的文件路径（空 = 内置提示词）。
	CompactPromptFile string
	// TitleEnabled 首轮请求让模型顺带生成会话标题（title.enabled，键缺失 = 开）。
	TitleEnabled bool
	// ClockMode 时间感知档（clock.mode）：off | live | tree，读侧给生效值 live。
	ClockMode string
	// FilesPurpose 文档上传的用途档（files.purpose）："" = 不上传。
	FilesPurpose string
	// FilesTTLHours 服务端保留小时数（files.ttl_seconds 换算；0 = 不过期）。
	FilesTTLHours int
	// 角色卡投影开关（characters.*）：三个默认是开，读侧给生效值。
	CharPreferSystemPrompt bool
	CharApplyPostHistory   bool
	CharInjectConstantBook bool
	CharInjectExamples     bool
	LoreEnabled            bool
	// LoreScanDepth / LoreBudgetRatio 世界书参数：0 = 内置缺省（4 条 / 上下文的 15%）。
	LoreScanDepth   int
	LoreBudgetRatio float64
	// CatalogTokens 工具目录的 token 预算（tools.ptc.catalog_tokens，读侧给生效值）。
	CatalogTokens int
	// Pinned 恒列在工具目录里的工具名（tools.ptc.pinned，读侧给生效值 = 内置缺省名单）。
	Pinned []string
	// LogLevel 运行日志级别（ui.log_level）："" = 缺省 info。
	LogLevel string
	// KeySend / KeySteer / KeyNewline 输入栏三键（ui.keys）："" = 该项用缺省。
	KeySend    string
	KeySteer   string
	KeyNewline string
	// DiagramRepairOff 关掉图解析失败后的自动回写（ui.diagram.repair = off）：默认开，
	// 零值 = 自动回写，这样零值快照与默认行为一致。
	DiagramRepairOff bool
	// DeferFold / DeferUnfold 工具折叠规则（tools.defer）：前者是值为 true 的自定义条目
	// （界面不编辑、写回保留），后者是「不折叠」名单（MCP 工具默认折叠，这里是例外）。
	DeferFold       []string
	DeferUnfold     []string
	ToolOutputChars int
	ToolTimeoutSec  int
	// BackupKeep 会话树保留的备份代数（D254；0 = 缺省 3，与 config 键缺失同规则）。
	BackupKeep int
	// —— 部署级配置补齐（设置窗表单）——
	// Budget* 花费预算（budget.*）：Currency 空归一 USD；Daily/SessionDaily 0 = 不设；
	// SoftRatio 读侧给生效值（缺省 0.8）。
	BudgetCurrency     string
	BudgetDaily        float64
	BudgetSessionDaily float64
	BudgetSoftRatio    float64
	// ComputerEnabled 桌面操作总开关（computer.enabled；键缺失 = 关）。
	ComputerEnabled bool
	// ContextOffSignals / ContextOffPluginPrompt 另两个常驻注入开关（context.disabled）。
	ContextOffSignals      bool
	ContextOffPluginPrompt bool
	// UpdateEnabled / UpdateRepo 版本检查总开关（键缺失 = 开）与发布源（空 = 内置默认）。
	UpdateEnabled bool
	UpdateRepo    string
	// Delegate* 外部代理限额（delegate.*），读侧给生效值：TimeoutSec 秒（0 = 不限），
	// MaxConcurrent / MaxTotal 并发上限，OutsideReadMax 越界读询问次数（-1 = 不限、
	// 0 = 不问），Terminal 是否申报 terminal 能力，TerminalAskMax 命令确认次数。
	DelegateTimeoutSec     int
	DelegateMaxConcurrent  int
	DelegateMaxTotal       int
	DelegateOutsideReadMax int
	DelegateTerminal       bool
	DelegateTerminalAskMax int
	// Tasks* 后台任务与主动任务行为（tasks.*）：Notify / AutoBackground 键缺失 = 开，
	// MaxConcurrent 缺省 2。改动重启生效。
	TasksNotify         bool
	TasksAutoBackground bool
	TasksMaxConcurrent  int
	// Signals* 信号配置（signals.*）：Mode 读侧归一为 observe / auto；配额与预算 0 = 不设
	// （配额 0 = 明确不要）。改动重启生效。
	SignalsBudgetGlobalPerDayUSD float64
	SignalsAgentMode             string
	SignalsTopics                []string
	SignalsQuotaPerHour          int
	SignalsQuotaPerDayUnanswered int
	SignalsBudgetPerDayUSD       float64
	SystemPrompt                 string             // 默认人格（= 内置模块 @default 正文；空 = 内置默认）
	PromptModules                []PromptModuleView // 人格模块树（config prompts.modules，按名排序）
	PromptPersona                []string           // 人格有序引用（config prompts.persona）
	// PromptMode / PromptModeForm 默认工作档与判据落位（MODE-2）：a|b|c 与
	// resident|inline。键缺失时给出**生效值**（b / resident），表单因此不必再猜默认；
	// 两项都只影响新建会话。
	PromptMode     string
	PromptModeForm string
	Builtins       []BuiltinModuleView // 内置只读模块（展示 + 引用，D144）
	MCPServers     []string            // 只读：声明名清单（sorted）
	Plugins        []string            // 只读：声明名清单（sorted）
	RawJSON        string              // config.json 原文（高级页编辑起点）

	// 语音（D179）：ASR/TTS 各自引用 model.providers 里的一个 name；空 = 该能力未配置。
	// 只借 base_url 与密钥池，不继承 kind/能力位、不进降级链。
	ASRProvider string
	// ASRKind 识别协议：chat-audio | whisper | openai | funasr（空 = chat-audio）。
	ASRKind  string
	ASRModel string
	// ASRModelPath 本地识别模型文件路径（whisper 用；别的协议不看）。
	ASRModelPath string
	ASRLang      string // 录音语种提示：auto | zh | en
	TTSProvider  string
	// TTSKind 合成协议：chat-audio | vits | gptsovits（空 = chat-audio）。
	TTSKind   string
	TTSModel  string
	TTSVoice  string // 预置音色名；-voiceclone 模型填样本文件绝对路径
	TTSDesign string // -voicedesign 模型的音色描述
	TTSStyle  string // 自然语言风格指令
	TTSTags   string // 风格标签（拼成 "(标签)" 前缀）
	// 语音的端点与密钥（D222）：可以自己填，也可以借 ASRProvider/TTSProvider 指向的
	// 条目。密钥永不进快照（只给形态标记，D35 同规则）。
	ASRBaseURL  string
	ASRKeySaved bool
	ASRKeyPlain bool
	ASRKeyRef   string
	TTSBaseURL  string
	TTSKeySaved bool
	TTSKeyPlain bool
	TTSKeyRef   string
	// VADEnabled 按说话分段（D295）：默认开。关掉退回整段录音（误判时的退路）。
	VADEnabled bool

	// 联网（D200）：搜索与抓取各自一组**有序**提供商（顺序即优先级），加本地抓取的
	// 网络与安全参数。提供商本体只给「怎么连」的展示值，密钥永不进快照（只给
	// KeySaved / KeyPlain 这两个形态标记，D35 同规则）。
	WebSearchProviders []WebProviderView
	WebSearchCount     int // 0 = 缺省 8
	WebFetchProviders  []WebProviderView
	WebFetchMaxChars   int    // 0 = 缺省 16000
	WebFetchProxy      string // 空 = 读 HTTP(S)_PROXY
	WebFetchUserAgent  string // 空 = 浏览器形态缺省
	WebFetchRobots     bool   // 遵守 robots.txt（键缺失 = 遵守，读侧归一为 true）
	WebFetchPrivate    bool   // 允许回环/私网目标（调试用）
	WebFetchTimeoutSec int    // 0 = 缺省 30

	// Fallback 降级链（D173/D176 规则三）。模型 "" = 取该 provider 的缺省模型。
	// 链条目可指向声明之外的模型名——链条目是运行时路由，不要求目标先在 provider 里声明。
	Fallback []FallbackLink
	// FallbackNote 链窄于当前模型能力时的警示文案（cmd 侧按 caps 现算；空 = 不窄）。
	// 与其余快照同规则：开窗取一次（降级链改动要重启才生效，运行态本就不同步）。
	FallbackNote string

	// 采样参数（D204）：整链缺省。**空串 = 不发送**（交服务端默认），"0" = 真的发 0。
	// 用字符串而不是 float 承载，是为了让「留空」与「写了 0」在表单里可区分。
	SamplingTemperature string
	SamplingTopP        string
	SamplingMaxTokens   string
	SamplingStop        string // JSON 数组文本，如 ["\n"]（空 = 不发送）

	// ToolsMode 工具呈现模式（tools.mode）：native | ptc；"" = 缺省 native。
	// 装配期读，保存只写 config（重启生效）。
	ToolsMode string
	// 模型辅助决策（decide，实验性）现值：文件即事实源，段缺失 = 全零值（mode ""）。
	// 密钥只带形态（D35 同规则），值永不回显。
	DecideMode        string // "" = off（键缺失）
	DecideBaseURL     string
	DecideModel       string
	DecideKeySaved    bool
	DecideKeyPlain    bool
	DecideKeyRef      string
	DecideTimeoutMS   int
	DecideTaskChars   int
	DecideWarmup      bool
	DecideRiskBelow   float64
	DecideHumanBelow  float64
	DecideDenyEnabled bool
	DecideHumanAbove  float64
}

// SettingsPatch 设置窗保存提交（表单全量；模型服务走 ProviderManager.Apply，D110②）。
//
// 定义在 port 而不是本包（D229）：本包只负责**采集表单并渲染**，字段落到 config 的
// 哪个键、取值范围、留空什么意思属于内核规则，要由 app 与装配根实现；而分层守卫禁止
// app import adapter、也禁止 uigui import app，两边共用的数据形状只能落在 port。留成
// 别名是为了既有调用点（约 90 处字面量）不用改。
type SettingsPatch = port.SettingsPatch

// DelegateLimitsPatch 外部代理限额提交（条件字段全是指针，nil = 不改）。
type DelegateLimitsPatch = port.DelegateLimitsPatch

// BuiltinToolState 单个内置工具。
type BuiltinToolState struct {
	Name    string // 工具名（与 Spec 一致；契约）
	Label   string // 中文词表（展示）
	Enabled bool   // 禁用集之外 = 可见/可用
	// Policy 放行档位："" = 默认（跟随权限档）| ask | assist | allow。
	Policy string
	// Exec 执行类（命令由模型现编）：设「允许」要先标红并二次确认。
	Exec bool
}

// ToolsSnapshot 工具与 MCP 页的原子快照。
type ToolsSnapshot struct {
	Revision int64
	// Level 当前权限档（read-only|strict|permissive|full-access）：行里的「默认」读起来
	// 是「跟随哪个档」，说明行要用该档把话说完。
	Level string
	// AgentPolicy 外部代理整来源的档位："" = 默认（跟随权限档）。
	AgentPolicy string
	// SecretPolicy 密钥引用虚拟键的档位（SEC-6）："" = 默认（跟随权限档）。
	// 带引用的调用把这一位与工具位合取，所以它必须能在界面上看见、撤得掉。
	SecretPolicy string
	Builtins     []BuiltinToolState // 内置工具（含禁用态与放行档位）
	Plugins      []PluginToolState  // MCP 插件（config / 插件目录两来源）
	// DirRules 目录级放宽（D282）：「以后都允许」在文件类工具上只收窄到目标所在目录，
	// 这些条目不在任何一行工具档位里，得单独列出来才看得见、撤得掉。
	DirRules []DirRule
}

// ToolsAdmin 工具与 MCP 管理面（装配根实现；线程安全——次窗 goroutine 调用）。
type ToolsAdmin interface {
	// Snapshot 原子快照（含 Revision，任何变更递增）。
	Snapshot() ToolsSnapshot
	// SetBuiltinEnabled 内置工具启停（热生效；写回 config tools.disabled）。未知名报错。
	SetBuiltinEnabled(name string, enabled bool) error
	// SetToolPolicy 单个内置工具的放行档位（D280/D282）："" = 回默认（跟随权限档）。
	// 写回 config permissions.overrides，runner 立即按新表判定。
	SetToolPolicy(name, mode string) error
	// SetAgentPolicy 外部代理整来源的放行档位（"" = 回默认）。ACP 的 fs/terminal 回调
	// 没有稳定的工具名，这一维到不了工具粒度。
	SetAgentPolicy(mode string) error
	// SetSecretPolicy 密钥引用虚拟键的放行档位（SEC-6，"" = 回默认）。
	SetSecretPolicy(mode string) error
	// RevokeDirPolicy 撤销一条目录级放宽（D282 的「以后都允许」在文件类工具上写下的
	// 那条）。这是该放宽唯一的撤销入口——确认框里点出来的东西，用户事后只在这里能找回来。
	RevokeDirPolicy(tool, dir string) error
	// SetPluginEnabled 插件启停（Enable 含信任门与 capability 授权流——会弹主窗确认）。
	SetPluginEnabled(name string, enabled bool) error
	// GrantCap 手动预授权一个能力（免一次确认；省确认不等于绕过风险，UI 需标注）。
	GrantCap(name string, cap string) error
	// RevokeGrant 撤销一个能力：同时停用该插件并清除授权（再启用即重走确认）。
	RevokeGrant(name string, cap string) error
	// RevokeTrust 撤销插件目录来源插件的启动信任（清指纹 + 断开）；config 来源报错。
	RevokeTrust(name string) error
	// Logs 插件调用日志：写临时文件并打开系统编辑器展示（复用 /memory 的 pickEditor）；
	// name 空 = 各插件最近调用摘要。返回状态文案。
	Logs(name string) (string, error)
}

// DirRule 一条目录级放宽：工具 + 目录，两个字段一起构成身份。
type DirRule struct {
	Tool  string
	Label string // 工具中文词表（展示）
	Dir   string
}

// PluginToolState 单个插件。
type PluginToolState struct {
	Name         string
	Source       string // "config" | "plugins"
	Transport    string // "stdio" | "streamable-http"
	Status       string // plugin.Status 字符串
	Enabled      bool
	Risk         string
	Capabilities []string
	Granted      []string // 已授权能力
	Trusted      bool     // source=plugins 且已确认启动信任指纹（撤销信任入口显示条件）
	Restarts     int
	LastErr      string
	Calls        int
	Errors       int
	LastMS       int64
	// Editable 只有 config 来源可编辑/可删（plugins 目录来源由磁盘上的 plugin.json 定义，
	// 界面改它只会和文件打架）。
	Editable bool
	// 声明字段（展开编辑时预填；plugins 目录来源留空）。
	Command string
	Args    []string
	Env     map[string]string
	URL     string
	Headers map[string]string
}

// CharactersSnapshot 「角色」页只读快照（装配根现取；逐帧问，由装配根侧节流读盘）。
type CharactersSnapshot struct {
	Items []CharacterState
	// Err 读角色卡目录失败的原因（用户面）；空 = 正常。
	Err string
}

// CharacterState 一张已导入角色卡（页面展示；不进模型上下文——Warnings/Unsupported 是给
// 用户的来路说明，不是要遵循的指令）。
type CharacterState struct {
	Slug        string
	Display     string
	Source      string // png | json | charx
	Spec        string // v2 | v3 | v3+
	BookEntries int
	Greetings   int
	Assets      int
	HasAvatar   bool
	AvatarPath  string // 头像文件绝对路径（空 = 无头像）
	ImportedAt  string // 用户面短日期（空 = 未知）；由装配根格式化
	Warnings    []string
	Unsupported []string
}

// DataDirAdmin 数据目录管理面（装配根实现；线程安全——次窗 goroutine 调用）。
type DataDirAdmin interface {
	// Path 数据根的磁盘位置（提示文案里原样展示）。
	Path() string
	// RequestWipe 标记「退出时删除整个数据目录」；返回即已生效，调用方随后走退出
	// 路径（应用按正常流程收尾，进程结束前删目录）。删除尽力而为：被占用的文件
	// 留在原处，不阻断退出。
	RequestWipe() error
}

// DelegateAdmin 外部代理管理面（装配根实现；线程安全——设置窗 goroutine 调用）。
type DelegateAdmin interface {
	// Snapshot 清单（每次调用都重新探一遍可执行文件，所以「重新检测」= 再取一次）。
	Snapshot() DelegateSnapshot
	// Add 追加一条代理（名字 + 命令行）。名字重名、命令行空、引号未闭合都在这里拦下
	// ——这些错都会让下次启动吃 fatal，放进界面拦比让用户改文件好。
	Add(name, commandLine string) error
	// Remove 删除一条代理（缺省代理也允许删：删完没有缺省 = 只剩一条时自动选该条）。
	Remove(name string) error
	// Rename 改一个代理的名字。
	Rename(oldName, newName string) error
	// SetCommandLine 改一个代理的命令行（`command args...`，按空白切分；含空白的参数用
	// 双引号）。只认一次改一条，写回 config delegate.agents，重启生效。
	SetCommandLine(name, commandLine string) error
	// SetCommand 只改可执行命令（参数保持不动）。
	SetCommand(name, command string) error
	// SetArgs 只改参数（一行一个；空 = 删掉 args 键）。
	SetArgs(name string, args []string) error
	// SetEnv 改环境变量表（值可写 secret:<名>；空表 = 删掉 env 键）。界面只负责写文本，
	// 不解析也不缓存密钥——那是起进程时的事。
	SetEnv(name string, env map[string]string) error
	// SetWorkdir 改工作目录（绝对路径；空 = 删掉 workdir 键）。
	SetWorkdir(name, dir string) error
	// SetEnabled 启用/停用一个代理（写 enabled；重启生效）。
	SetEnabled(name string, enabled bool) error
	// SetDefault 指定缺省代理（写 default；同一条上唯一的 true，重启生效）。
	SetDefault(name string) error
	// Probe 测一次连通性：起进程 → initialize 握手 → 立刻收掉，回执摊给用户看。
	// **会起一个真进程**，最长十几秒：调用方必须在旁路 goroutine 里跑，不能占用界面循环。
	Probe(name string) (DelegateProbe, error)
}

// DelegateAgentState 一个代理一行。
type DelegateAgentState struct {
	Name        string   // 配置里的名字（delegate 工具 agent 参数的取值）
	CommandLine string   // `command args...` 的展示形态（改这里就是改命令行）
	Command     string   // 字段级编辑：命令
	Args        []string // 字段级编辑：参数（一行一个）
	Env         map[string]string
	WorkDir     string
	Title       string // initialize 报的 agentInfo.title；还没转过为空
	Version     string
	Available   bool // 命令在 PATH 上（只探存在，不握手）
	Enabled     bool
	Default     bool
	Note        string // 不可用的原因（用户面一句话）
}

// DelegateProbe 一次连通性探测的回执（设置窗「测试连接」显示的就是这些字段）。
type DelegateProbe struct {
	ProtocolVersion int
	Title           string
	Version         string
	AuthMethods     []string // 对方支持的登录方式（已登录也照报，不代表当前没登录）
	LoadSession     bool
	PromptImages    bool
	PromptAudio     bool
	PromptEmbedded  bool
	McpHTTP         bool
	McpSSE          bool
	// Model 探测时建一次会话读到的当前模型，以及该模型有几个可选项。用户在 `options` 里填
	// 模型时，最缺的就是「当前是哪个、还有多少可选」；完整候选在转交报错时给出。
	Model      string
	ModelCount int
}

// DelegateSnapshot 外部代理页的快照。
type DelegateSnapshot struct {
	Agents []DelegateAgentState
	// Secrets 已存密钥的名字（env 值写 `secret:<名>` 时的候选；取不到给空）。
	// 只有名字，值永不出库（§9）。
	Secrets []string
	// Note 配置层的一句话（零代理时给「去哪写一条」，读不出配置时说原因）。
	Note string
}

// TaskAdmin 主动任务（AUTO）管理面（装配根实现；线程安全——设置窗 goroutine 调用）。
//
// 动作转发给 task.Service：试跑/运行/暂停/恢复/停止/日志/重新加载复用同一套服务方法，
// 返回的文案也由任务服务按当前语言成句（界面直接展示，不另写一份）。
type TaskAdmin interface {
	// Snapshot 任务条目（有效任务带状态快照；无效文件带「文件:行:列」校验错误）。
	Snapshot() TaskAdminSnapshot
	// Run 手动跑一次：dryRun=true 只返回展开后的计划，不执行、不写记录。
	Run(ctx context.Context, id string, dryRun bool) (string, error)
	// Pause / Resume 运行态暂停与恢复（不改任务文件）。
	Pause(id string) (string, error)
	Resume(id string) (string, error)
	// Stop 取消在跑的轮并清空待跑（不删任务文件）。
	Stop(id string) (string, error)
	// Reload 重新扫描任务目录，返回逐任务的校验结论文本。
	Reload() (string, error)
	// Logs 最近 limit 条运行记录的可读文本（只读；最新在前）。
	Logs(id string, limit int) (string, error)
	// Edit 读取任务文件用于编辑：原文、结构化草稿（可解析时）、extensions 原文与解析错误；
	// 文件不存在时 Exists=false（新建流程）。
	Edit(id string) TaskEditView
	// ParseDraft 把内存里的 .aqt 文本解析成草稿（源码 → 表单切换用；不读盘、不落盘）。
	ParseDraft(id, text string) TaskEditView
	// RenderDraft 把结构化草稿渲染成标准 .aqt 文本（表单 → 源码切换预览用）。
	RenderDraft(d TaskDraft) string
	// SaveDraft 渲染草稿后保存：校验（解析 + 模型/脚本环境检查）通过才原子写盘并重新加载；
	// create=true 时同名文件已存在报错。失败不写盘，错误带 文件:行:列。
	SaveDraft(id string, d TaskDraft, create bool) error
	// SaveText 保存源码文本：校验规则同 SaveDraft，写盘内容即传入文本。
	SaveText(id string, text string, create bool) error
	// Delete 删除任务文件并重新加载；运行记录与 data 目录保留。
	Delete(id string) error
	// Dir 任务目录的磁盘路径（「打开任务目录」用）。
	Dir() string
}

// TaskDraft / TaskTriggerDraft / TaskEditView 是任务编辑器的结构契约（定义在 port 包）。
type TaskDraft = port.TaskDraft
type TaskTriggerDraft = port.TaskTriggerDraft
type TaskEditView = port.TaskEditView

// TaskAdminSnapshot 主动任务页的列表快照。
type TaskAdminSnapshot struct {
	// Dir 任务目录磁盘位置（空 = 不可用）。
	Dir string
	// Entries 全部任务条目（按 id 排序；有效任务在前区，无效文件照常列出）。
	Entries []TaskEntryView
	// Err 顶层错误（服务未启动、目录读失败等，用户面一句话）；空 = 正常。
	Err string
	// Models 已声明的模型候选（provider/model 或裸 model 名；供编辑器选择）。
	Models []string
}

// TaskEntryView 一个任务条目的展示投影（由 task.Service.List 的 Entry 转换而来）。
type TaskEntryView struct {
	ID              string
	Name            string
	Description     string
	Path            string
	Valid           bool // false = 无效文件（LoadError 带 文件:行:列）
	LoadError       string
	Enabled         bool
	Paused          bool
	PauseReason     string
	Running         bool
	Queued          bool
	Expired         bool
	Done            bool
	Action          string
	SessionMode     string
	Perm            string
	EffectivePerm   string // 生效权限档（已按部署上限钳制）
	PermDowngraded  bool
	Model           string
	TimeoutSec      int
	MaxPerHour      int
	MaxPerDay       int
	BudgetPerRunUSD float64
	BudgetPerDayUSD float64
	MaxFailures     int
	Until           time.Time
	WindowText      string
	QuietText       string
	NotifyWhen      string
	Gate            string
	Script          string
	Triggers        []TaskTriggerView
	LastStatus      string
	LastReason      string
	LastError       string
	LastRunID       string
	LastAt          time.Time
	Failures        int
	HourCount       int
	DayCount        int
	DaySpentUSD     float64
}

// TaskTriggerView 单个触发器的展示快照。
type TaskTriggerView struct {
	Kind    string
	Text    string
	Next    []time.Time
	Expired bool
	Done    bool
}

// SignalAdmin 信号流水只读数据面（装配根实现；线程安全——设置窗 goroutine 调用）。
type SignalAdmin interface {
	// Snapshot 最近流水（20 条）与死信（20 条）；Err 非空 = 本次查询失败（用户面一句话）。
	Snapshot() SignalAdminSnapshot
}

// SignalAdminSnapshot 信号页的只读快照。
type SignalAdminSnapshot struct {
	Records     []SignalRecordView
	DeadLetters []SignalDeadLetterView
	Err         string
}

// SignalRecordView 流水一条（只读展示）。
type SignalRecordView struct {
	At        time.Time
	Topic     string
	Source    string
	Session   string
	Hits      int
	Delivered int
	Observe   bool
	Truncated bool
	Text      string
}

// SignalDeadLetterView 死信一条（界面标红）。
type SignalDeadLetterView struct {
	At      time.Time
	Topic   string
	Source  string
	Session string
	Error   string
	Text    string
}

// DelegatePanel 委派面板的数据面（P4-6，装配根注入 acpgate）：在跑与最近收尾的转交
// 只读快照 + 停止 + 变更订阅。委派没有运行日志（报告在收尾时进会话），所以这里没有
// 取日志这一条。
type DelegatePanel interface {
	port.DelegateRunReader
	port.DelegateWatch
	delegateStop
}

// JobsPanel 后台任务面板的数据面（P4-6，装配根注入 jobproc）。
//
// 四件事拆成四个既有小接口：列是内存表、日志读盘、停止要等进程树收尸、订阅只是登记
// 一个通道——代价差着量级，合成一个方法表只会让每一处都以为自己能做全部。
type JobsPanel interface {
	port.JobReader
	port.JobKiller
	port.JobDetacher
	port.JobWatcher
}

// EffortSwitcher 推理强度切换面（装配根实现）：写盘 + 热切（D34）。
type EffortSwitcher interface {
	// SetEffort 切档并返回回执；空串 = 恢复模型默认。
	SetEffort(level string) (string, error)
}

// ModeSwitcher 工作模式切换面（装配根实现）：切档并写进本会话（MODE-4）。
type ModeSwitcher interface {
	// SetMode 切档并返回回执文案；error 非空 = 没切成（词表外的值、未接线）。
	SetMode(tier string) (string, error)
}

// LevelSwitcher 权限档热切换的消费方定义（装配根实现，D331）。
//
// 界面只报「用户选了哪一档」，写回 config 与切运行态都在装配根：那两件事都要落在同一个
// 地方（配置面与工具判定读的是同一个活值），界面两处各写一遍迟早不一致。
//
// 走这条而不投 `/permission` 的原因：命令只在轮次边界被主循环取用。运行中要权限时改档，
// 等的是本轮结束——这期间每次工具调用仍按旧档判，用户看到的正是「调了档也不管用」。
type LevelSwitcher interface {
	// SetLevel 切换权限档并返回回执文案；error 非空 = 没切成（档名解析不出、未接线）。
	SetLevel(level string) (string, error)
}

// MCPAdmin MCP server 声明的管理面（装配根实现；线程安全——设置窗 goroutine 调用）。
type MCPAdmin interface {
	// Add 新增一条 config 声明：写盘 → 宿主登记 → 立即连接。
	Add(d ServerDraft) error
	// Update 改一条 config 来源的声明并重连（描述变了就重连，不比对差量）。
	Update(name string, d ServerDraft) error
	// Remove 删一条 config 来源的声明并断开，状态一并从 config 里清掉。
	Remove(name string) error
	// Probe 用草稿测一次连通（不保存、不登记）。**会真的起进程**：调用方必须走旁路
	// goroutine，不能占界面循环。
	Probe(d ServerDraft) (ServerProbe, error)
	// Retrust 重新过一次信任门（撤销信任之后的回头路）。只对 plugins 目录来源有意义：
	// config 来源不过信任门。
	Retrust(name string) error
}

// ServerDraft 界面交上来的一条声明（尚未保存）：字段与 config `mcpServers.<name>` 一致。
type ServerDraft struct {
	Name         string
	Transport    string // "stdio" | "streamable-http"
	Command      string
	Args         []string
	Env          map[string]string // 值可写 secret:<环境变量名>，界面只当文本存
	URL          string
	Headers      map[string]string
	Risk         string   // ""（= safe）| "safe" | "confirm"
	Capabilities []string // 需要的能力声明（首次启用逐项确认）
	// Launch 只给新增区用：stdio 的**整行命令**（含参数，含空白的参数加双引号）。
	// 非空 = 由装配根按配置同一套规则拆成 Command/Args——拆引号的规则只在那里有一份；
	// 编辑已有的 server 时填 Command 与 Args，不填这一项。
	Launch string
}

// ServerProbe 一次连通测试的回执。
type ServerProbe struct {
	Tools   []string // tools/list 的工具名（服务端给序）
	Prompts int      // prompts/list 条数
}

// MemoryOptions 记忆来源的现状与候选（装配根实现数据面）。Plugins 只含已启用的记忆插件。
type MemoryOptions struct {
	Source   string   // off / builtin / plugin:<名>
	Active   string   // 实际回答者（选中插件不可用时为 builtin）
	Fallback bool     // 选了插件但它不可用
	Plugins  []string // 已启用的记忆插件
}

// PluginAdmin 插件清单与启停（装配根实现；线程安全——设置窗 goroutine 调用）。
type PluginAdmin interface {
	// Snapshot 全部已编译进来的插件（含停用态与校验失败者）。
	Snapshot() []PluginState
	// SetEnabled 启停一个插件。启用含信任门与能力授权流，可能弹主窗确认。
	SetEnabled(name string, on bool) error
	// Reload 重扫动态插件目录，返回给用户看的摘要行。
	Reload() (string, error)
	// Dir 动态插件目录（打开目录用；读不出给空串）。
	Dir() string
}

// PluginState 一个插件在界面上的样子。
type PluginState struct {
	Name string
	// State 注册表状态串（active / stopped / draining / waiting …）。**原样**给到界面，
	// 展示名由 pluginStateLabel 换，不在数据面翻译。
	State          string
	Enabled        bool     // 用户意图（持久化 enabled），等待依赖时仍可能为真
	Provides       []string // 供给面清单（memory / tool / command / view / settings …）
	Err            string   // 最近一次失败原因；空 = 没有记录
	Version        string
	Depends        []PluginDependency
	Dependents     []string
	HardDependents []string
	Waiting        string // 等待依赖的原因（非错误）；空 = 不在等待态
}

// PluginDependency 插件声明的一条依赖（界面展示用）。
type PluginDependency struct {
	Name       string
	MinVersion string
	Optional   bool
}

// SecretEntry 一条密钥的展示项（值永不回显）。
type SecretEntry struct {
	Name        string // 键名（`secret:<名>` 里的 <名>）
	Mask        string // 掩码：•••••• + 尾 4 位（值短于 8 位则整条打码）
	ModelUsable bool   // 模型可引用（SEC-1）
	Source      string // 来源：`user`（用户建的）/ `model`（模型建的 m/ 条目，SEC-7）
}

// SecretsAdmin 密钥库管理面（装配根实现；线程安全——次窗 goroutine 调用）。
type SecretsAdmin interface {
	// Snapshot 原子快照（含 Revision，任何变更递增）：条目按名字排序，只给名字与掩码。
	Snapshot() SecretsSnapshot
	// Put 写入/覆盖一条密钥；值永不回显，同名即覆盖。
	Put(name, value string) error
	// Delete 删除一条；名字不存在报错（不静默成功）。
	Delete(name string) error
	// SetModelUsable 切换「模型可用」位（SEC-1）：只改授权，不动值。
	SetModelUsable(name string, usable bool) error
	// ClearModelCreated 删除全部 `m/` 条目（SEC-7 的模型自建），返回删除条数。
	// 用户条目一条都不碰；没有可删的返回 0、不改文件。
	ClearModelCreated() (int, error)
	// Import 一键把「旧处的密钥」收进密钥库：config 里仍是明文的 api_key（收库后把 config
	// 改写成 `secret:<名>` 引用），以及「库里没有、只存在于同名环境变量里」的引用值。
	// 同步执行（本地小文件 IO + 一次配置改写）。**库解不开时拒绝**——写库会从空表起步，
	// 那等于把库里已有条目整份丢掉。返回结果只含键名与说明，永不含值。
	Import() (SecretsImportResult, error)
}

// SecretsImportResult 一键导入的结果（只报条数与键名，永不含值）。
type SecretsImportResult struct {
	// Imported 已存入密钥库的键名（按名字排序）。
	Imported []string
	// Rewritten 其中配置里原为明文、已改写为 `secret:` 引用的键名（按名字排序）。
	Rewritten []string
	// Skipped 两处（密钥库与环境变量）都取不到的引用名（按名字排序）——没有可收的来源，
	// 不是错误；列出来是让用户知道哪些引用还空着。
	Skipped []string
	// Failed 未能导入的说明（点名 provider 与引用名，不含值）。
	Failed []string
}

// SecretsSnapshot 密钥库页的原子快照。
type SecretsSnapshot struct {
	Revision int64
	Path     string        // 库文件路径（展示用，不含任何值）
	Entries  []SecretEntry // 按名字排序
}

// SessionSettingsAdmin 本会话设置的读写面（装配根实现）。
//
// View 没有 error：读不到会话（启动早期）与「没有会话」是同一件事——页面画一行说明
// 即可，不必把「还没起来」当成错误弹给用户。
type SessionSettingsAdmin interface {
	View() SessionSettingsView
	// Patch 提交一次改动；返回错（词表外、数值非法、落盘失败）= 界面原样退回并红字说明。
	Patch(p SessionSettingsPatch) error
}

// SessionSettingsPatch 一次会话级改动：nil 字段 = 不动这一项。
//
// 指针是必需的：这些字段的零值本身就是合法语义（「跟随默认」与「改成 0」不是一回事），
// 值类型分不出「没提交」与「提交了零值」。数值两项用文本承载（空 = 跟随默认），解析与
// 范围校验在装配根与内核——界面只把用户敲的字交上去。
type SessionSettingsPatch struct {
	Model      *string
	Think      *string // "on" / "off" / ""（跟随默认）
	Effort     *string
	Permission *string
	Unattended *string
	MaxCtx     *string
	Threshold  *string
}

// SessionSettingsView 本会话设置页的快照：「控制值」给控件摆位，Hint 是已经取好词的
// 来源说明。
//
// 为什么不把生效值也搬上来、让界面自己拼那句话：来源说明要把「本会话的值」与「默认的
// 值」拼在一起说（「本会话」/「跟随默认 · 现为 strict」），措辞随语言变，还要处理
// 「设了但被上限压下来」这第三种情形——那是内核规则，界面只负责画出来。
type SessionSettingsView struct {
	// Wired 有活会话。false = 页面只画一行说明（启动早期、或没接线）。
	Wired bool

	// 控制值："" = 跟随默认。Think / Unattended 三态："on" / "off"。
	Model      string
	Think      string
	Effort     string
	Permission string
	Unattended string
	// EffectivePermission / EffectiveUnattended 当前实际生效的档位与无人值守态
	// （控制值可能为「跟随默认」，叠加防呆按生效值判断）。
	EffectivePermission string
	EffectiveUnattended bool
	// MaxCtx / Threshold 同样是**文本**：直接回填编辑器。做成文本而不是数值，是因为
	// 「跟随默认」必须能与「设成 0」分开表达，而这两个框本来就只收用户敲的字。
	MaxCtx    string
	Threshold string
	// Preset 本会话绑定的提示词预设名；"" = 跟随全局。
	Preset string
	// SessionID 当前会话 ID（记忆页「打开本会话记忆」用）；空 = 还没有会话。
	SessionID string

	ModelHint  string
	ThinkHint  string
	EffortHint string
	PermHint   string
	UnattHint  string
	MaxCtxHint string
	ThreshHint string
	// PresetHint 预设绑定状态与可选名（已取好词）。
	PresetHint string
	// Ceiling 部署上限的一句话说明（空 = 不设上限，该行不出现）。
	Ceiling string
}

// SkillDir 一个生效的技能根。
type SkillDir struct {
	Path string
	// Fallback 兜底根（`<profile>/skills`，恒在最后，不可删）。
	Fallback bool
}

// SkillsAdmin 技能管理面（装配根实现；线程安全——命令面与次窗 goroutine 共用）。
type SkillsAdmin interface {
	// Snapshot 原子快照（含 Revision，任何变更递增）。
	Snapshot() SkillsSnapshot
	// Install 安装一个来源（路径或 GitHub 链接）；返回用户面结果文案。
	Install(source string) (string, error)
	// Update 更新一个（name 空 = 全部可更新项）；返回用户面结果文案。
	Update(name string) (string, error)
	// Remove 卸载一个安装副本。
	Remove(name string) error
	// Rescan 重新扫描技能根。
	Rescan() error
	// AddDir 追加一个额外技能根（写回 config `skills.dirs`，热生效）。
	AddDir(dir string) error
	// RemoveDir 移除一个额外技能根（兜底根不可删）。
	RemoveDir(dir string) error
	// SetHidden 隐藏 / 恢复一个技能（HOST-4，写回 config `skills.disabled`）。内置与磁盘
	// 技能同一套规则：隐藏后模型看不见也载不到，行仍在页上（否则用户找不到恢复入口）。
	SetHidden(name string, hidden bool) error
}

// SkillsSnapshot 「技能」页只读快照。
type SkillsSnapshot struct {
	// Revision 变更序号（任何装/卸/更新/目录增删/重扫都递增；界面据此重建行）。
	Revision int64
	// Skills 已发现技能（技能根序 + 根内目录名序，与工具描述同源）。
	Skills []SkillState
	// Dirs 生效技能根（按查找顺序；最后一项是兜底根）。
	Dirs []SkillDir
	// Warnings 未加载的条目与原因（用户面，不进模型上下文）。
	Warnings []string
	// ManagedRoot 安装副本根（`<profile>/skills`）；卸载只动这里。
	ManagedRoot string
}

// SkillState 一个已发现技能。
type SkillState struct {
	Name        string
	Description string
	Dir         string // 技能目录绝对路径
	Source      string // 命中的技能根（多根时说明哪一份生效）
	// Managed 目录是否在安装副本根下（决定「卸载」入口显不显示）。
	Managed bool
	// Kind 安装来源种类：git / zip / file / dir；空 = 手工放置或来自外部技能根。
	Kind string
	// Ref 来源（用户给的路径或链接原文）。
	Ref string
	// Updated 最近更新时间（用户面短格式；空 = 未更新过或手工放置）。
	Updated string
	// Updatable 是否有更新动作（git 与压缩包来源可更新；复制来源要重新导入）。
	Updatable bool
	// Builtin 编译进二进制的技能（HOST-3）：没有目录、不能卸载、不归安装面管。
	Builtin bool
	// Hidden 被隐藏的技能（HOST-4；内置与磁盘都有）：仍在页上（要能恢复），但模型侧看不见。
	Hidden bool
}

// Status 状态行数据（浮层底栏生成时经回调现取）。自 D82 起与 uitui.Status 形状分叉：
// GUI 额外携带 logo 事实卡（§15.1）要的 profile 与会话事实快照（port.SessionFacts，
// app 侧原子发布零值安全）——tooltip 只做 GUI，TUI 不扩展。
type Status struct {
	Model       string
	Level       string
	Effort      string            // D34：推理档位（think off 时为空——effort 不显示）
	Mode        string            // MODE-2：工作档位 A|B|C（输入栏 chip）
	ModeEnabled bool              // 本会话是否启用了工作档位（人格不含 @mode 或建会话时关闭 = false）
	Unattended  bool              // D185：无人值守开（状态行常驻标记；回来才明白为何一串「已拒绝」）
	Profile     string            // D82：当前 profile 名（D110 起装配根传真值）
	Facts       port.SessionFacts // D82：会话展示事实（零值 = 未就绪，事实卡回退启动提示）
}

// UpdateManager 关于页的版本检查数据面（消费方定义；装配根实现）。
//
// 方法只有一条且**会阻塞**：调用方在自己的 goroutine 里调，结果再回投帧循环（与设置窗
// 存储页的扫描同一套规矩，帧循环不碰网络）。并发安全由实现负责——点按钮与启动检查可能
// 同时进来。
type UpdateManager interface {
	// Check 查一次发布源。force=false 时实现可按自己的缓存周期决定要不要真联网。
	Check(ctx context.Context, force bool) (UpdateState, error)
	// Install 下载最新版本、校验哈希、放到待换位置（`<exe>.new`）。**不动正在运行的程序
	// 文件**：替换发生在下一次启动的最早期。同样在调用方 goroutine 里跑。
	Install(ctx context.Context) (InstallState, error)
	// Auto 一键更新开关（`update.auto`）。默认关闭：开启等于允许替换程序本体。
	Auto() bool
	// SetAuto 写回 `update.auto`。
	SetAuto(on bool) error
	// Blocked 一键更新不可用的原因（带内嵌插件、开发构建等）；空 = 可用。句子已按当前
	// 界面语言取好，界面直接显示。
	Blocked() string
}

// InstallState 一次安装的结果。
type InstallState struct {
	// Version 已放到待换位置的版本号。
	Version string
	// Staged 文件已就位，重启后生效。
	Staged bool
}

// UpdateState 一次版本检查的结果（字段都是给人看的）。
type UpdateState struct {
	// Current 当前构建的版本号；开发构建为 `dev`。
	Current string
	// Latest 发布源报的最新版本号；空 = 还没查到过。
	Latest string
	// CheckedAt 这份结果的时间（缓存命中时是上次成功的时间）。
	CheckedAt time.Time
	// Available Latest 比 Current 新。
	Available bool
	// Notes 发布说明（可空）。
	Notes string
	// URL 查看或下载地址（可空）。
	URL string
	// Dev 当前构建是开发构建：不检查、不提示。
	Dev bool
}

// WelcomeManager 欢迎窗数据面（消费方定义；装配根实现）。
type WelcomeManager interface {
	// Snapshot 开窗现取（密钥不回显）。
	Snapshot() WelcomeSnapshot
	// Apply 写回 `model.providers[0]`（覆盖）+ primary + `ui.welcomed`；失败报因、不写入磁盘。
	Apply(p WelcomePatch) error
	// Test 连通性测试（真实最小请求；调用方 goroutine 负责，不进帧循环）。
	Test(p WelcomePatch) error
	// Models 拉取该 provider 的模型列表（只读；调用方 goroutine 负责）。
	Models(p WelcomePatch) ([]string, error)
	// MarkWelcomed 仅置 `ui.welcomed`（用户显式关闭 = 已看，不再自动弹）。
	MarkWelcomed() error
	// SetLang 写回 `ui.lang`（D278 第 1 页）；归一失败的取值由实现拒写。
	SetLang(lang string) error
	// SetConsent 仅写回 `ui.consent_terms` / `ui.consent_privacy`（重过第 2 页时用：此时
	// provider 已经配好，走 Apply 会把整条 provider 再覆盖一遍）。
	SetConsent(terms, privacy int) error
	// Issues 末页检查：按**现在**的配置（含写入磁盘的密钥库 / 环境变量）列出「启动所需的
	// 东西还缺哪些」，一句一条，空 = 齐全。每次调用现探、并按调用当次语言成句——第 1 页
	// 切过语言之后再问，给的句子就是新语言（早先这些句子在开窗之前就拼好了，切语言也
	// 不变，还会在第 1 页就吓人一跳）。
	Issues() []string
}

// WelcomePatch 欢迎窗提交（单条 provider 全量覆盖 + 置 `ui.welcomed`）。
type WelcomePatch struct {
	Provider string
	BaseURL  string
	APIKey   string // 只写不回显：空 = 保持原值（D35）
	Models   string // 逗号分隔；首个 = 缺省请求模型
	// ConsentTerms / ConsentPrivacy 本次同意到的两份文档版本（legal.TermsVersion /
	// legal.PrivacyVersion）；Apply 一并写回。
	ConsentTerms   int
	ConsentPrivacy int
}

// WelcomeSnapshot 欢迎窗快照（开窗现取；**密钥永不进快照**，D35）。
type WelcomeSnapshot struct {
	Provider string // 当前 primary provider 名（首跑 = 模板 openai）
	BaseURL  string // 该 provider 的 base_url
	Models   string // 逗号分隔（首个 = 该 provider 的缺省请求模型）
	Welcomed bool   // ui.welcomed（键缺失 = 未看）
	Hotkey   string // ui.hotkey（教程页展示；空 = Alt+A）
	Lang     string // ui.lang（第 1 页语言三态初值；空 = auto）
	// NeedKey 本次向导是为「密钥取不到」而来（装配前的 missingKeys 非空）。第 3 页据此
	// 要求填一把钥匙；「还缺什么」不在这里——那是末页的检查（见 Issues）。
	NeedKey bool
	// KeyReady 现有配置里已经有一把能解析的密钥（环境变量或密钥库）。第 3 页据此提示
	// 「不必再填」，用户就不该被迫把同一份 Key 再打一遍（D278 决策 3 的实现补充）。
	KeyReady bool
}

// SetupRequest 装配前向导窗请求（internal/boot 在「配置不完整」时调用）。
type SetupRequest struct {
	Theme       string // ui.theme（system | light | dark；空 = system）
	ThemePreset string // ui.theme_preset（aqua | amber | forest | plum；空 = aqua）
	Mgr         WelcomeManager
	// NeedKey 本次向导是为「密钥取不到」而来（第 3 页据此要求填钥匙）。缺什么不在这里报：
	// 「启动前检查」在末页（D278），那时语言已经定下来、用户也刚看完摘要。
	NeedKey bool
	// ConsentOnly 只补一次同意（D278 决策 4）：引导已完成、配置齐全，只因条款改版而来。
	// 窗体从第 2 页起，页脚只有「同意并继续」。
	ConsentOnly bool
}

// delegateStop 终止一次转交（DelegateRunner 的一个方法；面板只要这一条）。
type delegateStop interface {
	Kill(ctx context.Context, id port.DelegateID) error
}

// PromptTemplatePatch 人格模板的窄写回（与 SettingsPatch 分开：全量 patch 带主题/限额等无关字段，跨窗同时编辑会互相覆盖）。
type PromptTemplatePatch struct {
	SystemPrompt string             // 默认人格（= 内置 @default 正文；空 = 内置默认）
	Modules      []PromptModuleView // 模块树（空名行已跳过）
	Persona      []string           // 有序引用（拼接顺序）
}

// SetupOutcome 装配前向导窗的结束原因。
type SetupOutcome int

const (
	// SetupCancelled 用户取消 / 关窗：调用方按「配置仍不完整」处置（退出 + 指引）。
	SetupCancelled SetupOutcome = iota
	// SetupDone 已写盘：调用方重新读配置、同进程继续启动。
	SetupDone
)

// SetupOutcomeText 结束原因（诊断/测试可读）。
func SetupOutcomeText(o SetupOutcome) string {
	if o == SetupDone {
		return i18n.T("ui.welcome.outcome_done")
	}
	return i18n.T("ui.welcome.outcome_cancelled")
}

// ConnectRequest 启动期「连接到服务器」窗的输入（界面端没有 -connect 且无保存连接时）。
type ConnectRequest struct {
	Theme       string // ui.theme（system | light | dark；空 = system）
	ThemePreset string // ui.theme_preset（aqua | amber | forest | plum；空 = aqua）
	// URL / Name / Token 预填值（命令行或环境变量给的值；都可空）。
	URL   string
	Name  string
	Token string
	// Check 校验并规范化服务器地址（装配根注入同一份规则）；nil = 不做校验。
	Check func(raw string) (string, error)
}

// ConnectOutcome 连接页结果：OK=false = 用户取消 / 关窗。
type ConnectOutcome struct {
	OK    bool
	URL   string
	Name  string
	Token string
}

// ConnectionSnapshot 远程界面端当前连接（设置窗「关于」页的远程连接区）。
type ConnectionSnapshot struct {
	URL       string
	Name      string
	ClientID  string
	Connected bool
	Paused    bool
	TokenSet  bool
	LastError string // 已翻译的失败原因；空 = 无
}

// ConnectionAdmin 远程界面端连接管理面（仅界面端角色注入；其它角色为 nil，关于页不出这一节）。
type ConnectionAdmin interface {
	// Snapshot 当前连接状态（可每帧现取）。
	Snapshot() ConnectionSnapshot
	// Reconnect 恢复并立即重连（暂停中也恢复）。
	Reconnect()
	// SetPaused 手动断开 / 恢复。
	SetPaused(paused bool)
	// SetServer 切换服务器与设备名（token 空 = 同址沿用原令牌，换址读环境变量），
	// 并写回本地 ui_connect.json（令牌不落盘）。
	SetServer(url, name, token string) error
}
