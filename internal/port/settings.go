package port

import "strings"

// 设置窗的提交与视图 DTO（D229）。
//
// 这些类型为什么在 port 而不在 uigui：设置窗的**语义规则**（哪个字段落到 config 哪个
// 键、取值范围、留空是什么意思）属于内核，不属于界面。规则要挪进 app 与装配根，而
// `app` 不得 import `adapter`、`uigui` 不得 import `app`（双向分层守卫），所以两边
// 都要认的那份数据形状只能落在中间层。port 是唯一同时被两侧依赖的包。
//
// 另一条约束是「界面适配器不能成为公共依赖」：`uigui` 只允许装配根引用。DTO 若留在
// 那里，规则实现方就得反过来依赖界面，拆包时整条设置逻辑都被钉在 uigui 上。
//
// uigui 侧保留同名类型别名（`type SettingsPatch = port.SettingsPatch`），所以既有的
// 约 90 处 `uigui.SettingsPatch{...}` 字面量不用改。

// 主题配色预设（§15.4/THEME）：与深浅档分开的第二个维度，每套预设自带浅色与深色版。
// 键值写在 config `ui.theme_preset`；这里集中维护枚举，写回校验与界面选项共用一份。
const (
	ThemePresetAqua    = "aqua"
	ThemePresetAmber   = "amber"
	ThemePresetForest  = "forest"
	ThemePresetPlum    = "plum"
	ThemePresetDefault = ThemePresetAqua
)

// ThemePresetValues 有效配色预设的稳定顺序（设置窗选项顺序同此）。
func ThemePresetValues() []string {
	return []string{ThemePresetAqua, ThemePresetAmber, ThemePresetForest, ThemePresetPlum}
}

// CanonicalThemePreset 归一配色预设键值；词表外返回 false。
func CanonicalThemePreset(v string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case ThemePresetAqua:
		return ThemePresetAqua, true
	case ThemePresetAmber:
		return ThemePresetAmber, true
	case ThemePresetForest:
		return ThemePresetForest, true
	case ThemePresetPlum:
		return ThemePresetPlum, true
	default:
		return "", false
	}
}

// NormalizeThemePreset 读侧归一：缺失或未知值回落默认预设（不阻断开窗与启动）。
func NormalizeThemePreset(v string) string {
	if n, ok := CanonicalThemePreset(v); ok {
		return n
	}
	return ThemePresetDefault
}

// SettingsPatch 设置窗保存提交（表单全量）。
//
// 数值键 0 = 不改（表单留空 = 保持快照原值的既有规则）；Notify/TTS 恒写（布尔无留空
// 语义）；SystemPrompt 恒写（清空 = 合法语义「内置默认」）；RawJSON 非空 = 高级页整
// 文件替换（保存前由写回方校验 JSON）。
type SettingsPatch struct {
	Permission string
	// PermMax 部署级权限上限（PERM）："" = 不设上限，其余五档。PermMaxSet 说这条写路径
	// 管这一项（窄写回给零值，不能把部署上限静默抹掉——与 VADSet 同规则）。
	PermMax    string
	PermMaxSet bool
	// Unattended 无人值守（D185）：恒写（布尔无留空语义）；与 Permission 一起走内核命令。
	Unattended bool
	Model      string
	Think      bool
	Effort     string
	Hotkey     string
	Theme      string
	// ThemePreset 配色预设：aqua|amber|forest|plum。"" = 本条写路径不改（窄写回与旧
	// 客户端不带这个字段，不能把用户选的预设静默拨回默认）；表单保存恒带有效选项。
	ThemePreset string
	// Lang 界面语言（D275/§7.8）：auto | zh | en；"" = auto。**启动时定一次**，写回只
	// 改配置，进程内不换语言——界面照常提示重启（与 profile 切换同一套规则）。
	Lang string
	// Placeholder 输入框占位文字（D279/§7.8）：用户自己写的一行灰字，**不翻译**——切到
	// 哪套界面语言都用这段占位文字；"" = 清空自定义，回落内置文案（那一条随语言变）。恒写，
	// 不给「空 = 保持原值」的语义：清空是这条设置最常被用到的操作之一。
	// 写回侧归一为单行并按 port.SettingsPlaceholderMax 拒写超限值，界面每帧取词，热生效。
	Placeholder  string
	Scale        float64 // D90：元素缩放倍率（cycle 档，恒非零）
	FontSize     float64 // D90：正文字号 sp；0 = 不改
	WindowWidth  int     // D90：主窗像素宽；0 = 不改（缺省）
	WindowHeight int

	Notify bool
	TTS    bool
	// OutputFile 回答镜像文件路径（config `output.file`）：恒写，空 = 关闭。
	OutputFile       string
	MaxTurns         int
	MaxContextTokens int
	CompactThreshold float64
	ToolOutputChars  int
	ToolTimeoutSec   int
	// BackupKeep 会话树保留的备份代数（D254）：0 = 不改（表单留空 = 保持现值）。
	BackupKeep int
	// Budget* 花费预算（budget.*）：BudgetSet 区分「本保存管这一段」与窄写回。
	BudgetSet          bool
	BudgetCurrency     string
	BudgetDaily        float64
	BudgetSessionDaily float64
	BudgetSoftRatio    float64
	// ComputerEnabled 桌面操作总开关：ComputerSet 同上（零值不得把用户开的开关关掉）。
	ComputerEnabled bool
	ComputerSet     bool
	// UpdateSet 管 update.enabled / update.repo 两项；UpdateEnabled nil = 不改 enabled。
	UpdateSet     bool
	UpdateEnabled *bool
	UpdateRepo    string
	// ContextOffSignals / ContextOffPluginPrompt 两个新增常驻注入开关（随 ContextSet）。
	ContextOffSignals      bool
	ContextOffPluginPrompt bool
	// DelegateLimits 外部代理限额（delegate.*）；nil = 本路径不改这一段。
	DelegateLimits *DelegateLimitsPatch
	// TasksSet 管 tasks 段（后台任务开关与主动任务并发上限）；信号 / 任务两段都在
	// 设置窗「自动化」页随全局保存提交，改动重启生效。
	TasksSet            bool
	TasksNotify         bool
	TasksAutoBackground bool
	TasksMaxConcurrent  int
	// SignalsSet 管 signals 段（全局日预算、agent 模式 / 话题 / 配额 / 预算）。
	SignalsSet                   bool
	SignalsBudgetGlobalPerDayUSD float64
	SignalsAgentMode             string
	SignalsTopics                []string
	SignalsQuotaPerHour          int
	SignalsQuotaPerDayUnanswered int
	SignalsBudgetPerDayUSD       float64
	SystemPrompt                 string
	// PromptModules/PromptPersona 人格模块树与有序引用（D144，恒全量写：空 = 清空）。
	// 空名模块行被跳过；模块名校验（非空/不以 @ 开头/不重复）在写回侧拦截。
	PromptModules []PromptModuleView
	PromptPersona []string
	// PromptMode / PromptModeForm 默认工作档与判据落位（MODE-2，config `prompts.mode` /
	// `prompts.mode_form`）：a|b|c 与 resident|inline。空 = 这条写路径不管这两项——
	// 窄写回（人格模板遮罩等只改人格的路径）给的就是零值，恒写会把它静默拨回默认档。
	// 两项都只影响新建会话（档位与判据在建会话时组合），写回侧按启动期同一套词表校验。
	PromptMode     string
	PromptModeForm string
	RawJSON        string // "" = 不改
	// Fallback 降级链（D176 规则三；恒全量写：空 = 清空）。链条目 {provider, model}，
	// 模型可为空（取该 provider 的缺省模型）；写回侧校验 provider 名存在。
	Fallback []FallbackLink
	// 语音（D179；恒全量写）：provider 空 = 该能力关闭；model 非空且 provider 空时
	// 原样保留（不生效但不丢用户输入）；写回侧校验引用的 provider 存在。
	ASRProvider string
	// ASRKind / TTSKind 协议位（空 = chat-audio）；ASRModelPath 是本地引擎的模型文件。
	ASRKind      string
	ASRModel     string
	ASRModelPath string
	ASRLang      string // auto | zh | en
	TTSProvider  string
	TTSKind      string
	TTSModel     string
	TTSVoice     string
	TTSDesign    string
	TTSStyle     string
	TTSTags      string
	// 语音的端点与密钥（D222）：BaseURL 空 = 借 ASRProvider/TTSProvider 的；Key 空 =
	// 保持原引用（只写不回显），`secret:` 照写引用、其余明文转进密钥库。
	ASRBaseURL string
	ASRKey     string
	TTSBaseURL string
	TTSKey     string
	// VADEnabled 按说话分段（D295）。这一项默认是「开」，所以不能用「零值 = 保持原值」，
	// 也不能无条件写——窄写回（人格模板、provider 应用）给的是零值，恒写会把用户开着的
	// 分段静默关掉。规则与 SamplingSet 一致：VADSet 说「这条写路径管这一项」。
	VADEnabled bool
	VADSet     bool

	// 联网（D200）：两组提供商列表恒全量写（nil = 这条写路径不管联网，空数组 = 清空）。
	// 数值 0 = 不改（留空保持快照原值）；布尔恒写（robots 的「键缺失 = 遵守」在写侧
	// 归一为显式 true/false）。
	WebSearchProviders []WebProviderPatch
	WebSearchCount     int
	WebFetchProviders  []WebProviderPatch
	WebFetchMaxChars   int
	WebFetchProxy      string
	WebFetchUserAgent  string
	WebFetchRobots     bool
	WebFetchPrivate    bool
	WebFetchTimeoutSec int

	// 采样参数（D204；恒全量写）：空串 = 该项不发送（删键），有值 = 照写（含 0）。
	// 与「数值 0 = 不改」的限额规则不同——这里 0 是有效取值，不能被当成「没填」。
	// SamplingSet 区分「设置窗保存（整段替换）」与「窄写回（别动采样）」——窄写回
	// （人格模板、provider 应用等）给的是零值，不该顺手把用户的采样参数抹平。
	SamplingSet         bool
	SamplingTemperature string
	SamplingTopP        string
	SamplingMaxTokens   string
	SamplingStop        string

	// 上下文管理（context.manage，2026-12-03）与常驻注入开关（context.disabled）。
	// ContextSet 区分「设置窗保存确实管这一段」与「窄写回」——窄写回给的是零值，
	// 恒写会把用户选好的档位与开关静默拨回默认（与 VADSet 同一条规则）。
	// 这几项都是装配期读，改后重启生效。
	ContextSet bool
	// ContextMode 上下文管理档：none | truncate | compact。
	ContextMode string
	// ContextStrategy 截断策略：oldest（先删最旧的轮次）| tool_first（先压工具输出）。
	ContextStrategy string
	// ContextKeepTurns 截断时至少保留最近几轮；nil = 不改（0 合法 = 不额外保留）。
	ContextKeepTurns *int
	// ContextOffNote / ContextOffDate / ContextOffBranch / ContextOffUnattended 关掉常驻
	// 说明段、日期说明、回退提示与无人值守说明（写进 context.disabled）。
	ContextOffNote       bool
	ContextOffDate       bool
	ContextOffBranch     bool
	ContextOffUnattended bool

	// 图错回写（ui.diagram.repair）：DiagramSet 同上（零值不得把用户关掉的自动回写打开）。
	// 装配期读，改后重启生效。
	DiagramSet bool
	// DiagramRepairOff 关掉自动回写（true = 解析失败只停在代码卡）；零值 = 自动回写。
	DiagramRepairOff bool

	// 工具折叠（tools.defer，TSC-4）：DeferSet 同上。装配期读，改后重启生效。
	// 界面的口径是「MCP 工具默认折叠 + 例外名单」：DeferUnfold 是例外（值为 false），
	// DeferFold 是用户在高级页写的其它折叠规则（值为 true，界面只展示、写回原样保留）。
	DeferSet    bool
	DeferFold   []string
	DeferUnfold []string

	// 会话与文档（「对话」页，2026-12-07）：标题生成、时间感知、文档上传的用途档与
	// 服务端保留时长。全部装配期读，改后重启生效。
	//
	// TitleEnabled 用指针而不是「值 + Set 位」：默认是开，零值 false 有语义，必须能
	// 区分「不改」与「关掉」（同 DecideWarmup 的写法）。
	TitleEnabled *bool
	// ClockMode 时间感知档（clock.mode）：off | live | tree；"" = 不改。
	ClockMode string
	// FilesSet 这条写路径管整个 files 段（purpose 的 "" 是有效取值「不上传」，不能拿
	// 空串当「不改」，故另设一位）。
	FilesSet bool
	// FilesPurpose 文档上传给服务端解析的用途档："" = 不上传（只本地解析）|
	// text_recognition | rich_layout_recognition。
	FilesPurpose string
	// FilesTTLHours 服务端保留小时数（写回时换算成 files.ttl_seconds）；nil = 不改，
	// 0 = 不过期。
	FilesTTLHours *int

	// 上下文管理的两个比例（「对话」页）：0 = 不改（有效区间是开区间 (0,1)，0 不可能
	// 是用户想要的取值）。
	WarnAt      float64 // context.manage.warn_at：不处理档到这个比例先提醒一次
	TargetRatio float64 // context.manage.truncate.target_ratio：截断裁到上限的多少
	// CompactPromptFile 自定义压缩提示词的文件路径（context.manage.compact.prompt_file）：
	// nil = 不改；空串 = 删键回到内置提示词。
	CompactPromptFile *string

	// 角色卡投影开关与世界书激活（characters.*，「角色」页）。三个开关键默认是开，
	// 零值 false 会静默关掉用户的东西，所以另设 CharacterSet：只有设置窗保存才写。
	CharacterSet           bool
	CharPreferSystemPrompt bool
	CharApplyPostHistory   bool
	CharInjectConstantBook bool
	CharInjectExamples     bool
	// LoreEnabled 世界书按关键词激活（characters.lore.enabled）；nil = 不改。
	LoreEnabled *bool
	// LoreScanDepth 扫描最近多少条消息（0 = 不改，即按内置缺省）。
	LoreScanDepth int
	// LoreBudgetRatio 世界书能占上下文预算的比例（0 = 不改）。
	LoreBudgetRatio float64

	// 工具目录（tools.ptc，TSC-3）：CatalogTokens 是目录的 token 预算，nil = 不改、
	// 0 = 只列命名空间行与 pinned；Pinned 是恒列工具名，nil = 不改、空数组 = 一个都不列。
	CatalogTokens *int
	Pinned        *[]string

	// 运行日志级别（ui.log_level）：debug | info | warn | error；"" = 不改。启动时定
	// 一次，改后重启生效。
	LogLevel string
	// 输入栏三键（ui.keys，§5.19）：空 = 该键用缺省（Enter / Shift+Enter / Ctrl+Enter）。
	// KeysSet 区分「这条写路径管三键」与窄写回（零值不得把用户改过的键抹掉）。
	KeysSet    bool
	KeySend    string
	KeySteer   string
	KeyNewline string

	// ToolsMode 工具呈现模式（tools.mode，实验性；"" = 不改）：native | ptc。
	// 装配期读（决定模型面的工具声明形状），改了只能重启生效。
	ToolsMode string
	// 模型辅助决策（decide，实验性；D290）。DecideSet 区分「设置窗保存且确实改了
	// decide」与「其他页的保存」——decide 段的默认形态是「不存在」（模板不生成），
	// 没改过的保存不得顺手创建这一段。段内字段全部重启生效（decider 启动时构建）。
	// DecideKey 只写不回显（空 = 保持原引用）；其余文本空 = 不写该键（清空走高级页）。
	DecideSet         bool
	DecideMode        string // off | shadow | on；空 = 不改
	DecideBaseURL     string
	DecideKey         string
	DecideModel       string
	DecideTimeoutMS   int     // 0 = 不改
	DecideTaskChars   int     // 0 = 不改（config 显式 0 的「不带」语义走高级页手改）
	DecideWarmup      *bool   // nil = 不改
	DecideDenyEnabled *bool   // nil = 不改
	DecideRiskBelow   float64 // 0 = 不改
	DecideHumanBelow  float64 // 0 = 不改
	DecideHumanAbove  float64 // 0 = 不改
}

// DelegateLimitsPatch 外部代理限额一次提交（delegate.*，全部重启生效）。
// 指针字段 nil = 不改该项；这些值有 0 与 -1 的合法语义，不能用「零值 = 不改」。
type DelegateLimitsPatch struct {
	TimeoutSec     *int
	MaxConcurrent  *int
	MaxTotal       *int
	OutsideReadMax *int
	Terminal       *bool
	TerminalAskMax *int
}

// FallbackLink 降级链一项（D173/D176 规则三）：provider + 模型名。模型可为空
// （= 取该 provider 的缺省模型），也可手填未声明的名字——链是运行时路由，不要求
// 目标模型已写进 provider 的 models 声明（声明只影响能力位与窗口）。
type FallbackLink struct {
	Provider string
	Model    string
}

// WebProviderPatch 联网提供商一条的提交（D200/D222）。Key 空 = 保持原值（只写不回显）；
// `secret:` 前缀照写引用，否则明文转进密钥库（与 provider 页同规则）。
type WebProviderPatch struct {
	Kind    string
	From    string
	Key     string
	BaseURL string
	Country string
	Lang    string
	Count   int
}

// PromptModuleView 人格模块树单个节点的编辑视图（D144）：Name 唯一（用户模块名不以
// `@` 开头，该前缀保留给内置模块）；Text = 叶正文（组亦可带，作组头）；Children = 子模块
// 引用名（有序，可再嵌套 → 多级细分）。数据面真源 = config `prompts.modules`。
type PromptModuleView struct {
	Name     string
	Text     string
	Children []string
}

// 设置项的取值范围（D229）。
//
// 这些数是**内核语义**，不是界面偏好：字号决定正文排版的可读区间，窗口尺寸决定浮窗能
// 贴在哪，搜索条数与抓取上限决定一次请求花多少钱，采样温度决定一次生成有多随机。
//
// 为什么收成一张表：同一个数原先写了两到三份——界面表单填一次、启动期配置校验一次、
// 抓取实现再兜一次——改一处忘一处就是「设置窗能存进去、重启却被拒」这类故障。现在
// 界面只负责照表提示（用户一点保存就看到错误，不必等写入磁盘），装配根与启动校验照表权威
// 判定，两侧引用同一组常量。放在 port 而不是界面包里，是因为内核侧也要用，而反向依赖
// 界面既过不了分层守卫，也会把这张表钉死在界面包里。
const (
	// SettingsFontSizeMin/Max 正文字号（sp）。低于下限正文在 125% 缩放下挤成一团，
	// 高于上限一行放不下几个字。界面侧另据这对上下限做越界夹取（回落正文基准 15sp）。
	SettingsFontSizeMin = 10.0
	SettingsFontSizeMax = 28.0

	// SettingsScaleMin/Max 元素缩放倍率的硬区间。设置窗只提供 100%–200% 五个档，但
	// 手改过 config 的旧值可以落在更宽的范围里，夹取按这一对算（越界回落 1.0）。
	SettingsScaleMin = 0.75
	SettingsScaleMax = 2.5

	// SettingsWindowWidthMin/Max 与 SettingsWindowHeightMin/Max 主窗像素粗界：界面照这组粗界
	// 夹取用户填的尺寸，再叠加布局地板（240dp × DPI × 缩放）抬下限。
	SettingsWindowWidthMin  = 200
	SettingsWindowWidthMax  = 3840
	SettingsWindowHeightMin = 200
	SettingsWindowHeightMax = 2160

	// SettingsCompactMin/Max 自动压缩阈值（占上下文窗口的比例）。
	SettingsCompactMin = 0.0
	SettingsCompactMax = 1.0

	// SettingsKeepTurnsMax 截断时「至少保留最近几轮」的界面上限。配置侧只拒负数，
	// 这里限的是界面入口：保留上千轮的取值等于不截断，用户真这么想该换档而不是填大数。
	SettingsKeepTurnsMax = 200

	// SettingsFilesTTLHoursMax 上传文档在服务端保留的小时上限（30 天）。配置侧收的是
	// 秒（3600–2592000），界面按小时收：整小时是用户唯一会想的单位，秒级的差异没有
	// 意义。0 = 不过期，那是另一档语义，不受这条上限约束。
	SettingsFilesTTLHoursMax = 720

	// SettingsCatalogTokensMax 工具目录 token 预算上限。再往上目录本身比「全列工具」
	// 还贵，预算就失去意义（与启动期 tools.ptc.catalog_tokens 同界）。
	SettingsCatalogTokensMax = 8000

	// SettingsLoreScanMax 世界书扫描深度上限（最近多少条消息）。与启动期
	// characters.lore.scan_depth 同界。
	SettingsLoreScanMax = 100

	// SettingsMaxTurnsMax 单轮"生成 + 工具"循环的界面上限。上限本身是「别让一次手滑把
	// 循环变成不限次」——每轮一次请求，填个 99999 等于把账单交给模型的自我判断。缺省 64
	// 已经覆盖长任务（见 app.defaultMaxTurns 的来历），512 是「明知很长还要跑」的人为上限。
	SettingsMaxTurnsMax = 512

	// SettingsBackupKeepMin/Max 会话树保留的备份代数（D254）。至少一代，否则等于没有
	// 兜底；上限 20 是「够用但不至于把磁盘塞满」的粗界。配置侧只在 `< 1` 时回落默认 3，
	// 手改 config 写更大的值仍按原值走——这里限的是界面入口。
	SettingsBackupKeepMin = 1
	SettingsBackupKeepMax = 20

	// SettingsPlaceholderMax 自定义输入框占位文字的字符上限（D279）。占位是**灰字**，灰字要
	// 和用户真的在打的字区分开：长到能绕两行就不再是提示，而是正文压在输入框里。120 个
	// 字符在 608dp 宽的输入栏里约两行多一点，再长就会把编辑区撑高、把胶囊顶变形。
	SettingsPlaceholderMax = 120

	// SettingsSearchCountMin/Max 一次联网搜索取几条结果。
	SettingsSearchCountMin = 1
	SettingsSearchCountMax = 20
	// SettingsFetchCharsMin/Max 抓取正文上限（字符）。
	SettingsFetchCharsMin = 500
	SettingsFetchCharsMax = 20000
	// SettingsFetchTimeoutMin/Max 抓取超时（秒）。
	SettingsFetchTimeoutMin = 1
	SettingsFetchTimeoutMax = 600

	// SettingsTemperatureMin/Max 采样温度。上限 2 是「还能读」的边界；协议更严的限制
	// （Anthropic 只接 0–1）由启动校验按协议细判，不在这里一刀切。
	SettingsTemperatureMin = 0.0
	SettingsTemperatureMax = 2.0
	// SettingsTopPMin/Max 核采样。三协议规则一致。
	SettingsTopPMin = 0.0
	SettingsTopPMax = 1.0

	// 模型辅助决策（decide，实验性）的界面入口区间：与启动期归一化
	// （config_decide.go 的 decideOptions）同一组数。0 = 不改（留空保持现值）——
	// 「显式 0」的有效取值（task_chars = 不带）走高级页手改，界面入口不提供。
	SettingsDecideTimeoutMin    = 200
	SettingsDecideTimeoutMax    = 10000
	SettingsDecideTaskCharsMax  = 400
	SettingsDecideRiskBelowMax  = 2.0
	SettingsDecideHumanBelowMax = 1.0
	SettingsDecideHumanAboveMax = 1.0
)

// CleanOutputFilePath 归一回答镜像文件路径（output.file）：去首尾空白；含控制字符
// （换行、NUL 等）返回 false——坏路径在写回侧拒收，不交给运行期才发现。
func CleanOutputFilePath(raw string) (string, bool) {
	v := strings.TrimSpace(raw)
	for _, r := range v {
		if r < 0x20 || r == 0x7f {
			return "", false
		}
	}
	return v, true
}
