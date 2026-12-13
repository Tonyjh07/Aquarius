package uigui

// 设置窗（§15.7/D60 核心档 + §15.4/D61 主题档）：跨层契约类型（快照 / 补丁 / 管理者接口）、
// 枚举档与页常量。表单状态与两段构造见 settings_form.go，provider 编辑组见
// settings_provider_form.go，行计划与渲染见 settings_rows.go，保存流见 settings_actions.go。
// 并发规则（§15.7）：表单状态仅次窗事件循环 goroutine 读写、不跨窗共享；持久化经
// ApplySettings 单一写回调（装配根实现），内核命令经 inCh 排队到主循环与键入同路径串行执行。

import (
	"github.com/Tonyjh07/Aquarius/internal/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// ProfilesSnapshot profile 区快照（D110③）：当前生效 profile + 可用清单。
type ProfilesSnapshot struct {
	Current string   // 本次启动生效的 profile 名（--profile 或指针决定）
	Items   []string // profiles/ 下可用清单（含 config.json 的目录）
}

// ProfilesManager profile 管理面（D110③/修订④，装配根实现）：设置窗 profile 区
// 数据面与三动作。切换/新建/复制均重启生效（Q1：profile 进程级，运行态不热切）；
// 复制语义 = 仅复制配置（新 profile 以当前 profile 的 config.json 为底，不带会话
// /记忆/附件数据）。
type ProfilesManager interface {
	Snapshot() ProfilesSnapshot
	Create(name string) error // 模板 config 新建
	Copy(name string) error   // 以当前 profile 配置为底新建（仅配置）
	Switch(name string) error // 原子写根指针（重启生效）
}

// ProviderKeySnapshot provider 密钥池单槽快照（S11-7③/D173）：Label = 展示名；
// Saved = 引用是 `secret:<名>`（值在库里，Ref 给名字供展示与「沿用键名」）；
// Plain = 引用是明文（**只标形态、永不含值**，D35：密钥只写不回显）。
type ProviderKeySnapshot struct {
	Label string // 展示名（空 = 「第 N 把」）
	Saved bool   // true = 引用形如 secret:<名>（已入库）
	Plain bool   // true = 引用是明文（不回显值，只标形态）
	Ref   string // 仅 Saved：`secret:<名>`（只含名、永不含值）
}

// ProviderModelSnapshot provider 模型条目快照（S11-7③/D173）：能力位取**生效值**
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
}

// ProviderSnapshot provider 编辑区单条快照（D110②/③）：模型条目与密钥池都以结构化
// 列表呈现（S11-7③）；APIKey 只写不回显（D35），不进快照。Kind 供折叠卡片摘要。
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

// ProviderKeyPatch provider 密钥池单槽提交（S11-7③）：Value 空 = 保持不变（含沿用键名，
// D161 落点③——原引用名从写入磁盘 config 按槽位下标读取）；Value 以 `secret:` 开头 = 照写
// 引用（不进库）；否则明文写库后 config 只落引用。Label 空 = 不留展示名。
type ProviderKeyPatch struct {
	Value string
	Label string
}

// ProviderModelPatch provider 模型条目提交（S11-7③）：Caps nil = 保持原声明（键缺失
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
}

// ProviderPatch provider 编辑区单条提交（Apply 全量替换规则）。Orig = 编辑前的
// 原名（cmd 侧按原名保留原条目的无关键；空 = 新增条目）。
type ProviderPatch struct {
	Orig        string
	Name        string
	Kind        string // 协议（S11-7③ 起进编辑面）；空 = openai-chat
	BaseURL     string
	Keys        []ProviderKeyPatch
	Models      []ProviderModelPatch
	Tokenizer   string
	Unsupported string // 逗号分隔
}

// ProbeOutcome 一次能力探测的结果快照（S11-7③/D174）：设置窗「探测能力」按钮经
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
	// Probe 对某模型发起三项能力探测并写回判定明确的结果（S11-7③/D174）：与
	// `/model probe` 走**同一条**写回逻辑（装配根 probeModel），只是把结论带回界面。
	// 调用方 goroutine 负责（三次真请求，可能数十秒，不进帧循环）。
	Probe(model string, p ProviderPatch) (ProbeOutcome, error)
}

// PromptModuleView 人格模块树单个节点的编辑视图（S7/D144）。定义在 port，理由同
// FallbackLink（数据面真源 = config `prompts.modules`）。
type PromptModuleView = port.PromptModuleView

// BuiltinModuleView 内置只读模块展示项（S7/D144，`@default`/`@env` 及其子模块）：
// 设置窗列出并可一键加入人格引用；不可改名/删除。
type BuiltinModuleView struct {
	Name  string // 引用名（含 @ 前缀）
	Label string // 中文说明
}

// SettingsSnapshot 设置窗核心档快照（开窗现取；同 Status 规则线程安全回调）。
// Permission/Model/Think/Effort 由装配根取运行态（等级活槽与 Agent 访问器），
// 其余取 config 文件；密钥永不进快照（D35 只写不回显）。provider 编辑数据面走
// ProviderManager（D110②），不在本快照。MCPServers/Plugins 只读展示（编辑走
// 高级页 raw JSON，Q10）；RawJSON = config.json 原文（高级页，解析失败不阻断开窗）。
type SettingsSnapshot struct {
	Permission string // 规范值 read-only|strict|permissive|full-access（perm.Level）
	// Unattended 无人值守开（D185）：运行态现取，与 Permission 同规则。
	Unattended bool
	Model      string
	Think      bool
	Effort     string // "" = 未设（D34 清除态）
	Hotkey     string // "" = 默认 Alt+A
	Theme      string // "" = system
	// Lang 界面语言（D275/§7.8）：auto | zh | en；"" = auto。**启动时定一次**，保存只
	// 改配置，本进程的文案不换（界面提示重启）。
	Lang string
	// Placeholder 自定义输入框占位文字（D279/§7.8）：不翻译，"" = 用内置文案（随语言）。
	Placeholder  string
	Scale        float64 // D90：元素缩放倍率；0 = 缺省 1.0（表单归一）
	FontSize     float64 // D90：正文字号 sp；0 = 缺省 15（表单归一）
	WindowWidth  int     // D90：主窗像素宽；0 = 缺省 608×460dp
	WindowHeight int

	// 全量分组页（S4/D110③）：输出 / 限制 / 提示词 / MCP 与插件 / 高级。
	Notify           bool
	TTS              bool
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
	BackupKeep    int
	SystemPrompt  string             // 默认人格（= 内置模块 @default 正文；空 = 内置默认）
	PromptModules []PromptModuleView // 人格模块树（config prompts.modules，按名排序）
	PromptPersona []string           // 人格有序引用（config prompts.persona）
	// PromptMode / PromptModeForm 默认工作档与判据落位（MODE-2）：a|b|c 与
	// resident|inline。键缺失时给出**生效值**（b / resident），表单因此不必再猜默认；
	// 两项都只影响新建会话。
	PromptMode     string
	PromptModeForm string
	Builtins       []BuiltinModuleView // 内置只读模块（展示 + 引用，S7/D144）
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

// 枚举档的**键值**（config 里的原文，不随语言变）与两列同形的档位（两种语言下写法
// 一样，不必取词）。带人话展示名的那几档见下方各函数。

// permLevelCount 权限档的档数（D282 档位列表的控件数组长度；与 permLevels 同源，
// 由 TestPermLevelCount 锁住）。
const permLevelCount = 4

var (
	// permLevels 权限档（§5/D22，与 domain/perm.Level 对齐）：规范值本身就是展示名。
	permLevels = []string{"read-only", "strict", "permissive", "full-access"}
	// effortValues 推理档位键值（D34）：首项 "" = 未设（清除态）。
	effortValues = []string{"", "minimal", "low", "medium", "high"}
	// themeValues 主题档键值（§15.4/D61：system|light|dark）。
	themeValues = []string{"system", "light", "dark"}
	// zoomLevels 元素缩放档（D90/§15.8）：展示百分比，键值 = 倍率字符串（selectField
	// 键值为 string 的既有规则，表单侧 ParseFloat 换算；%g 往返一致）。百分比与倍率
	// 在两种语言下同形，故展示名与键值共用这一份。
	zoomLevels = []string{"100%", "125%", "150%", "175%", "200%"}
	zoomValues = []string{"1", "1.25", "1.5", "1.75", "2"}
	// langValues 录音语种提示的键值（D179）：只喂给识别，不改变界面语言。
	langValues = []string{"auto", "zh", "en"}
	// uiLangValues 界面语言的键值（D275/§7.8）：与录音语种**是两回事**，两者不互相
	// 推断。键值与 langValues 同形但各占一份——共用一份就会在某天「顺手统一」时把两件
	// 事绑死（改界面语言把识别语种也改掉）。
	uiLangValues = []string{"auto", "zh", "en"}
	// asrKindValues / ttsKindValues 协议档键值：config 里的 kind 原文（展示名是人话）。
	// 首项是缺省（chat-audio）。
	asrKindValues = []string{"chat-audio", "whisper", "openai", "funasr"}
	ttsKindValues = []string{"chat-audio", "vits", "gptsovits"}
	// toolsModeValues / decideModeValues 工具页两台选择器的键值（config 原文；词表冻结）。
	toolsModeValues  = []string{"native", "ptc"}
	decideModeValues = []string{"off", "shadow", "on"}
	// kindLevels 协议档（S11-7③/D173）：展示名短（chat/responses/anthropic），键值为
	// config 里的 kind 原文；空 = openai-chat（读侧归一）。展示名是协议短名，两种语言
	// 下同形，故与键值同为包级档位。
	kindLevels = []string{"chat", "responses", "anthropic"}
	kindValues = []string{"openai-chat", "openai-responses", "anthropic"}
	// capNames 模型能力位三勾选的键名（S11-7③）：顺序与 port.CapNames 一致。
	capNames = []string{port.CapTools, port.CapReasoning, port.CapVision}
)

// 下面几个展示名档**必须是函数**：语言在 main 里才定，包级变量初始化时 i18n 还没选
// 语言，存下来的就永远是本机 locale 那套（与 pageName 同一坑，见 settings_page.go）。
// 键值档一个都不动——下标对应关系是契约。

// effortLevels 推理档位展示名（D34）：首项 = 未设（键值 "" = 清除态）。
func effortLevels() []string {
	return []string{
		i18n.T("ui.common.unset"),
		i18n.T("ui.effort.minimal"), i18n.T("ui.effort.low"),
		i18n.T("ui.effort.medium"), i18n.T("ui.effort.high"),
	}
}

// themeLevels 主题档展示名（§15.4/D61）。
func themeLevels() []string {
	return []string{
		i18n.T("ui.settings.level.theme.system"),
		i18n.T("ui.settings.level.theme.light"),
		i18n.T("ui.settings.level.theme.dark"),
	}
}

// langLevels 录音语种提示的展示名（D179）。
func langLevels() []string {
	return []string{
		i18n.T("ui.settings.level.lang.auto"),
		i18n.T("ui.settings.level.lang.zh"),
		i18n.T("ui.settings.level.lang.en"),
	}
}

// uiLangLevels 界面语言的展示名（D275/§7.8）。首项随当前语言走（「跟随系统」），后两项
// **各用自己的语言写自己**（简体中文 / English）——语言选项的标准写法：用户在一段看不懂
// 的文字里找自己那一项，靠的是那项的字形本身，不是那项的译名。
//
// 后两条刻意不进文案表：endonym 不翻译，进了表就有两份译文各写一遍的风险（而且 en 表
// 里出现中文会被 `TestEnHasNoCJK` 拦下）。后两条因此进 `cjkAllowed` 白名单——这是「文案表
// 之外唯一允许出现中文的地方」这一类，理由写在白名单那条注释里。
func uiLangLevels() []string {
	return []string{
		i18n.T("ui.page.general.lang_auto"),
		"简体中文",
		"English",
	}
}

// toolsModeLevels / decideModeLevels 工具页两台选择器的展示名（i18n 运行时取词）。
func toolsModeLevels() []string {
	return []string{i18n.T("ui.page.tools.mode_native"), i18n.T("ui.page.tools.mode_ptc")}
}

func decideModeLevels() []string {
	return []string{
		i18n.T("ui.page.tools.decide_off"),
		i18n.T("ui.page.tools.decide_shadow"),
		i18n.T("ui.page.tools.decide_on"),
	}
}

// toolsModeNorm / decideModeNorm 快照值 → 选择器键值：键缺失按各自缺省档（native / off），
// 否则 setValue 落不到键值上会把选项错挂到首项。
func toolsModeNorm(v string) string {
	if v == "" {
		return "native"
	}
	return v
}

func decideModeNorm(v string) string {
	if v == "" {
		return "off"
	}
	return v
}

// contextModeValues / contextStrategyValues 上下文管理两台的键值（config 原文，与
// app.ManageConfig 的词表逐字一致；键值不随语言变）。
var (
	contextModeValues     = []string{"none", "truncate", "compact"}
	contextStrategyValues = []string{"oldest", "tool_first"}
)

// contextModeLevels 上下文管理三档的展示名。
func contextModeLevels() []string {
	return []string{
		i18n.T("ui.page.chat.mode_none"),
		i18n.T("ui.page.chat.mode_truncate"),
		i18n.T("ui.page.chat.mode_compact"),
	}
}

// contextStrategyLevels 截断策略的展示名。
func contextStrategyLevels() []string {
	return []string{
		i18n.T("ui.page.chat.strategy_oldest"),
		i18n.T("ui.page.chat.strategy_tool_first"),
	}
}

// clockValues 时间感知档的键值（clock.mode）：键缺失 = live（与启动期同一套词表）。
var clockValues = []string{"off", "live", "tree"}

// clockLevels 时间感知档的展示名。
func clockLevels() []string {
	return []string{
		i18n.T("ui.page.chat.clock_off"),
		i18n.T("ui.page.chat.clock_live"),
		i18n.T("ui.page.chat.clock_tree"),
	}
}

// filesPurposeValues 文档用途档的键值（files.purpose）：首项 "" = 显式不上传。
var filesPurposeValues = []string{"", "text_recognition", "rich_layout_recognition"}

// filesPurposeLevels 文档用途档的展示名。
func filesPurposeLevels() []string {
	return []string{
		i18n.T("ui.page.chat.files_purpose_off"),
		i18n.T("ui.page.chat.files_purpose_text"),
		i18n.T("ui.page.chat.files_purpose_rich"),
	}
}

// logLevelValues 运行日志级别的键值（ui.log_level）。空串在配置里等价于 info，所以
// 档位直接给 info，不再留一个「跟随缺省」的空项——那会让用户看着两个都叫 info 的档。
var logLevelValues = []string{"info", "debug", "warn", "error"}

// logLevelLevels 日志级别的展示名（debug 与 error 两种语言同形，仍走表：同表的键
// 缺失会被「键必须两边都有」的测试拦下）。
func logLevelLevels() []string {
	return []string{
		i18n.T("ui.page.logs.level_info"),
		i18n.T("ui.page.logs.level_debug"),
		i18n.T("ui.page.logs.level_warn"),
		i18n.T("ui.page.logs.level_error"),
	}
}

// clockNorm / filesPurposeNorm / logLevelNorm 快照值 → 选择器键值：词表外按启动期
// 默认归一（live / text_recognition / info），否则 setValue 落不到键值上，选项会错挂首项。
func clockNorm(v string) string {
	switch v {
	case "off", "live", "tree":
		return v
	}
	return "live"
}

func filesPurposeNorm(v string) string {
	switch v {
	case "", "text_recognition", "rich_layout_recognition":
		return v
	}
	return "text_recognition"
}

func logLevelNorm(v string) string {
	switch v {
	case "debug", "warn", "error":
		return v
	}
	return "info"
}

// contextModeNorm / contextStrategyNorm 快照值 → 选择器键值：词表外按启动期默认
// （compact / oldest）。不归一的话 setValue 落不到键值上，选项会错挂到首项。
func contextModeNorm(v string) string {
	switch v {
	case "none", "truncate", "compact":
		return v
	}
	return "compact"
}

func contextStrategyNorm(v string) string {
	if v == "tool_first" {
		return "tool_first"
	}
	return "oldest"
}

// asrKindLevels 识别协议档展示名（首项 = 缺省 chat-audio）。
func asrKindLevels() []string {
	return []string{
		i18n.T("ui.settings.level.chat_audio"),
		i18n.T("ui.settings.level.asr.whisper"),
		i18n.T("ui.settings.level.asr.openai"),
		i18n.T("ui.settings.level.asr.funasr"),
	}
}

// ttsKindLevels 合成协议档展示名（首项 = 缺省 chat-audio）。后两项是协议自己的名字，
// 两种语言下都照原样显示，不进文案表。
func ttsKindLevels() []string {
	return []string{i18n.T("ui.settings.level.chat_audio"), "VITS", "GPT-SoVITS"}
}

// capLabels 模型能力位三勾选的展示名（S11-7③）：顺序与 capNames 一致。
func capLabels() []string {
	return []string{
		i18n.T("ui.settings.level.cap.tools"),
		i18n.T("ui.settings.level.cap.reasoning"),
		i18n.T("ui.settings.level.cap.vision"),
	}
}

// 设置窗页（S4d/D142）：内容分页呈现（左侧 140dp 导航栏 + 右页内容 + 全局底栏）。
// 页序即导航序 = settingsPages 注册序（D162）；页名集与页序为契约（测试锁定）。
// 这里的常量只是**可读的页索引**——加页时必须在 settingsPages 追加一页，并在此加对应常量；
// pageConstCount 与注册表长度的等式由测试锁住，两处漏一处就响亮失败。
const (
	pageGeneral    = iota // 常规：Profile 区 / 欢迎引导 / 权限等级 / 外观与呼出 / 输出
	pageSession           // 本会话：七项会话级设置（CFGSC）——立即生效、只影响本会话
	pageModel             // 模型：当前模型名 / 原生思考与推理档位 / 降级链（D176 规则一）
	pageProviders         // 模型服务：provider 编辑区（协议 / 端点 / 密钥池 / 模型能力表；D176）
	pageSecrets           // 密钥库：已存名字 + 尾 4 位掩码 / 新增覆盖 / 行内二次确认删除（S9-6b/D161）
	pageChat              // 对话：限额
	pageMemory            // 记忆：注入来源选择器（D372）
	pagePrompt            // 系统提示词：人格模块树 / 有序引用 / 内置只读模块 / 组合预览（S7b/D145 独立成页）
	pageTools             // 工具与 MCP：内置工具启停 + MCP 与插件管理（S6/D143 起升级为可交互管理面）
	pagePlugins           // 插件：插件自己声明的参数（D347；字段不由内核定义）
	pageDelegates         // 外部代理：清单 / 可用性 / 缺省 / 命令行编辑（D270）
	pageSkills            // 技能：已装清单 + 四种导入入口 + 更新/卸载 + 额外目录（D202/D203）
	pageCharacters        // 角色：角色卡清单 + 头像 + 导入/删除/开始对话（§5.17）
	pageWeb               // 联网：搜索与抓取提供商、本地抓取参数（D200）
	pageAudio             // 语音：识别 / 合成服务、音色与风格、试听（D179）
	pageAdv               // 高级：config.json 原文
	pageLogs              // 日志：运行日志文件列表 + 末尾查看 + 打开目录（v0.9.0）
	pageStorage           // 存储：附件库占用 / 按会话排行 / 人工清理无引用文件
	pageAbout             // 关于：图标 / 名字与一句话 / 构建版本 / 运行环境 / 项目主页 / 版权与许可
	// pageConstCount 页常量个数（编译期锚；见上方说明）。
	pageConstCount
)
