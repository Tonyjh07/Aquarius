package uigui

// 设置窗表单状态 settingsForm：字段、按快照无关的骨架构造与按快照填表。
// 页模型与行渲染见 settings_rows.go；provider 编辑组见 settings_provider_form.go。

import (
	"fmt"
	"strconv"
	"strings"

	"gioui.org/app"
	"gioui.org/layout"
	"gioui.org/widget"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

// settingsForm 设置窗表单状态（次窗事件循环 goroutine 独占；控件即状态，不跨窗
// 共享）。D142 起内容分页：page = 当前页、pages = 每页各自的 material.List
// （滚动位置按页保留）、navBtns = 导航栏点击件；控件事先常驻表单对象，**切页只是换
// 渲染**——跨页编辑天然保留。行模型为动态行计划（pageRows）：行数随 provider 数量
// 变化（D110② 编辑区）。
type settingsForm struct {
	// 分页（D142；D162 起按注册表长度构造——页数不再是编译期常量）。
	page    int                // 当前页（pageGeneral..pageAbout）
	pages   []widget.List      // 每页一个滚动列表（构造处定轴向）
	navBtns []widget.Clickable // 左侧导航栏项（按页缓存）
	// navList 左栏滚动（页数多到一个窗装不下时，靠该列表把下面的页滚进视口）。与 pages 同款
	// widget.List：页数按注册表长度长，导航项本身高度还是由 navItem 算。
	navList widget.List
	// navPage 左栏上一次滚到的页号（-1 = 还没滚过）：页号变了就把选中项滚进视口。
	navPage int

	// 工具与 MCP 页：内置工具逐条开关 + 已连 server 的状态与动作（D143）。
	tools ToolsAdmin // nil = 只读占位（未接线）
	// 记忆页（D372）：来源选择器。候选随已启用的记忆插件变，每帧向管理面现取。
	mem            MemoryAdmin
	memSeg         segmented
	memStatus      string
	memErr         bool
	memOpenGlobal  widget.Clickable             // 打开全局 memories.md（经 /memory global）
	memOpenSession widget.Clickable             // 打开本会话记忆（经 /memory <会话 ID>）
	toolsSnap      ToolsSnapshot                // 每帧原子快照（本窗 goroutine 独占）
	toolsRev       int64                        // 上帧 Revision（变了才重建行/按钮）
	toolBtns       map[string]*widget.Clickable // 动作按钮（get-or-create 按 key）
	toolRes        chan toolActionResult        // 异步动作结果（回灌状态行）
	toolWait       int                          // 在途异步动作数（UI goroutine 增减）
	toolsStatus    string                       // 反馈文案（状态行）
	toolsErr       bool                         // 反馈是否为错误

	// MCP server 声明管理（v1.2.0）：数据面见 settings_mcp.go。动作要拨号（最长十几秒），
	// 与工具页共用同一条异步通道，结果回灌 mcpStatus。
	mcp        MCPAdmin            // nil = 只读清单（未接线）
	mcpOpen    string              // 展开编辑的 server 名（"" = 全部收起）
	mcpForms   map[string]*mcpForm // 编辑档（按名字 get-or-create）
	mcpAddN    widget.Editor       // 新增：名字
	mcpAddT    selectField         // 新增：传输方式
	mcpAddC    widget.Editor       // 新增：启动命令 / 端点地址
	mcpConfirm string              // 待删除的 server 名（"" = 无；行内二次确认）
	mcpStatus  string              // 反馈文案
	mcpErr     bool                // 反馈是否为错误

	// 放行档位（D280/D282）：挂在工具行上，所以状态与工具页共用一张表。
	// polSegs 按工具名缓存分段控件（外部代理用空串）；polConfirm 是执行类待二次确认
	// 的工具名（"" = 无）——确认态不落快照，故不随 Revision 走。
	polSegs    map[string]*segmented
	polConfirm string
	// risk 危险档确认卡（MODE-3）：权限选择器里选到 full-access 时先过它。
	risk riskDialog

	// 外部代理页（D270/A1）：清单 / 可用性 / 缺省 / 字段级编辑。改配置与探 PATH 同步做；
	// 「测试连接」要起一个真进程，走异步通道（delegateRes），不卡窗口。
	delegates     DelegateAdmin                   // nil = 只读占位（未接线）
	delegateSnap  DelegateSnapshot                // 每次动作后重取（可用性按 PATH 现算）
	delegateOpen  string                          // 展开编辑的代理名（"" = 全部收起）
	delegateForms map[string]*delegateForm        // 字段编辑档（按代理名 get-or-create）
	delegateBtns  map[string]*widget.Clickable    // 动作按钮（get-or-create 按 key）
	delegateAddN  widget.Editor                   // 新增条目的名字
	delegateAddC  widget.Editor                   // 新增条目的命令行
	delegateAddB  widget.Clickable                // 「添加」按钮
	delegateConfr string                          // 待删除的代理名（"" = 无；行内二次确认）
	delegateProbe map[string]delegateProbeOutcome // 上次探测回执（按代理名）
	delegateBusy  map[string]bool                 // 探测在途（按钮显示「正在连接」）
	delegateRes   chan delegateProbeOutcome       // 探测结果通道（旁路 goroutine 回灌）
	delegateWait  int                             // 在途探测数
	delegateStat  string                          // 反馈文案（状态行）
	delegateErr   bool                            // 反馈是否为错误

	// 自动化页（tasks.* / signals.* 配置 + 主动任务与信号流水管理面，见
	// settings_page_automation.go / settings_automation.go）。
	tasksAdmin     TaskAdmin   // nil = 任务区只读占位
	signalsAdmin   SignalAdmin // nil = 流水区只读占位
	tasksSnap      TaskAdminSnapshot
	signalsSnap    SignalAdminSnapshot
	tasksLoaded    bool
	signalsLoaded  bool
	tasksNotify    widget.Bool
	tasksAutoBg    widget.Bool
	tasksMaxConc   widget.Editor
	sigGlobal      widget.Editor
	sigModeVal     string // observe | auto（模式分段控件当前值）
	sigModeSeg     segmented
	sigTopicsAll   []string // 可订阅话题的标准顺序 + 配置里的额外自定义话题
	sigTopicChecks map[string]*widget.Bool
	sigQuotaHour   widget.Editor
	sigQuotaDay    widget.Editor
	sigBudgetDay   widget.Editor
	taskOpen       string                       // 展开详情的任务 id（"" = 全部收起）
	taskBtns       map[string]*widget.Clickable // 任务区按钮（get-or-create 按 key）
	taskStatus     string                       // 任务动作反馈（行内状态行）
	taskErr        bool
	sigStatus      string // 信号流水查询失败/加载反馈
	sigErr         bool
	sigRefresh     widget.Clickable
	viewer         readOnlyViewer  // 只读查看弹层（试跑结果 / 任务日志）
	taskEd         taskEditorState // 任务编辑器浮层（新建 / 编辑 / 源码；见 settings_task_editor.go）

	// 技能页（D202/D203）：数据面见 settings_skills.go。安装/更新会联网与拉起 git，
	// 故与工具页同款异步（旁路 goroutine + 结果通道 + Invalidate）；卸载走行内二次确认。
	skills        SkillsAdmin                  // nil = 只读占位（未接线）
	skillsSnap    SkillsSnapshot               // 每帧原子快照（Revision 变了才重建）
	skillsRev     int64                        // 上帧 Revision（起点 −1 = 首帧必采纳）
	skillBtns     map[string]*widget.Clickable // 动作按钮（get-or-create 按 key）
	skillSource   widget.Editor                // 安装来源（路径或链接；选择框只填这里）
	skillInstall  widget.Clickable             // 「安装」按钮
	skillPickFile widget.Clickable             // 「选择文件…」
	skillPickDir  widget.Clickable             // 「选择文件夹…」
	skillDirAdd   widget.Clickable             // 「＋ 添加技能目录」
	skillDirInput widget.Editor                // 新增技能目录输入档
	skillRescan   widget.Clickable             // 「重新扫描」
	skillRes      chan skillActionResult       // 异步动作结果（回灌状态行）
	skillWait     int                          // 在途异步动作数（UI goroutine 增减）
	skillsStatus  string                       // 反馈文案（状态行）
	skillsErr     bool                         // 反馈是否为错误
	skillConfirm  string                       // 待卸载的技能名（"" = 无；行内二次确认）

	// 角色页（§5.17）：清单经 Options.Characters 现取（装配根节流读盘），动作经
	// `/character` 命令通道（不直连管理面）；头像异步解码（缓存实例本窗独占，见 avatar_cache.go）。
	charWired      bool                         // Options.Characters 已接线（未接线 = 只读占位）
	charactersSnap CharactersSnapshot           // 本页快照（进入本页时现取）
	charBtns       map[string]*widget.Clickable // 动作按钮（get-or-create 按 key）
	charSource     widget.Editor                // 卡文件来源（路径；选择框只填这里）
	charImport     widget.Clickable             // 「导入」按钮
	charPick       widget.Clickable             // 「选择文件…」
	charConfirm    string                       // 待删除的 slug（"" = 无；行内二次确认）
	charStatus     string                       // 反馈文案（状态行）
	charErr        bool                         // 反馈是否为错误
	charAvatars    *avatarCache                 // 头像缓存（本窗独占；结果经通道回灌）

	// 预设页（PRESET）：预设表、行内新建/编辑表单、从当前会话存为预设（经 /preset save 命令）。
	presets        PresetsAdmin                 // nil = 只读占位（未接线）
	presetsSnap    PresetsSnapshot              // 进入本页/刷新/动作后现取
	presetsWired   bool                         // Options.Presets 是否已接线
	presetsLoaded  bool                         // 本次进入本页是否已取过快照
	presetBtns     map[string]*widget.Clickable // 动作按钮（get-or-create 按 key）
	presetOpen     string                       // 展开编辑的预设名；"\x00new" = 新建表单
	presetName     widget.Editor                // 表单：名字（仅新建可编辑）
	presetUser     widget.Editor                // 表单：称呼
	presetRefs     widget.Editor                // 表单：persona 引用（逗号/空格分隔）
	presetSaveName widget.Editor                // 存为预设：名字
	presetConfirm  string                       // 待删除的预设名（"" = 无；行内二次确认）
	presetStatus   string                       // 反馈文案（状态行）
	presetErr      bool                         // 反馈为错误态

	// 备份页（BACKUP）：目标编辑、状态、快照与恢复向导。
	backup            BackupManager
	backupSnap        BackupSnapshot
	backupWired       bool
	backupLoaded      bool
	backupBtns        map[string]*widget.Clickable
	backupOpen        string
	backupName        widget.Editor
	backupDir         widget.Editor
	backupURL         widget.Editor
	backupUser        widget.Editor
	backupPass        widget.Editor
	backupPassphrase  widget.Editor
	backupPrefix      widget.Editor
	backupExtra       widget.Editor
	backupKind        selectField
	backupSchedPreset selectField
	backupSchedEvery  widget.Editor
	backupSchedAt     widget.Editor
	backupSchedDay    widget.Editor
	backupSchedCron   widget.Editor
	backupSchedTZ     widget.Editor
	backupSchedJitter widget.Editor
	backupKeepN       widget.Editor
	backupEnabled     widget.Bool
	backupAllowHTTP   widget.Bool
	backupItems       map[string]*widget.Bool
	backupConvs       map[string]*widget.Bool
	backupStatus      string
	backupErr         bool
	backupConfirmDel  string
	backupShowSnaps   string
	backupSnaps       []BackupSnapshotView
	backupSnapTitle   string
	backupRes         chan backupActionOutcome // 备份页异步动作回投（检查/快照/恢复探测）

	restoreKind       selectField
	restoreDir        widget.Editor
	restoreURL        widget.Editor
	restoreUser       widget.Editor
	restorePass       widget.Editor
	restorePrefix     widget.Editor
	restorePassphrase widget.Editor
	restoreInto       widget.Editor
	restoreAllowHTTP  widget.Bool
	restoreSnaps      []BackupSnapshotView
	restoreSnapID     string
	restoreNeedsPass  bool
	restoreEnc        string
	restoreProbed     bool
	restoreStatus     string
	restoreErr        bool

	// 密钥库页（D161）：数据面见 settings_secrets.go。动作**同步**（本地小文件 IO），
	// 故没有工具页那套结果通道；`secretBtns` 按键名分派（动作按钮 + 行内二次确认）。
	secrets       SecretsAdmin                 // nil = 只读占位（未接线）
	secretsSnap   SecretsSnapshot              // 每帧原子快照（Revision 变了才重建）
	secretsRev    int64                        // 上帧 Revision
	secretBtns    map[string]*widget.Clickable // 动作按钮（get-or-create 按 key）
	secretAdd     widget.Clickable             // 「＋ 存入」按钮
	secretImport  widget.Clickable             // 「收进存量明文」按钮（D304）
	secretName    widget.Editor                // 新增/覆盖的键名（单行）
	secretValue   widget.Editor                // 新增/覆盖的值（单行；动作后恒清空）
	secretsStatus string                       // 反馈文案（状态行；不含值）
	secretsErr    bool                         // 反馈是否为错误
	secretConfirm string                       // 待删目标名（"" = 无；行内二次确认）
	secretClear   bool                         // 「清除全部模型创建」的行内二次确认（SEC-7）
	// importStatus/importErr 一键导入的反馈（D304：入口在「从旧处收进来」那一块，反馈同行
	// 摆在按钮右侧）。
	importStatus string
	importErr    bool

	// 数据目录删除（常规页存储区末行）：动作面见 settings_datadir.go。armed = 已点
	// 「删除」进展开态；确认词是字面量 DELETE（settings_datadir.go），不进文案表。
	dataDir    DataDirAdmin     // nil = 按钮禁用（未接线）
	wipeArm    widget.Clickable // 初始态的「删除…」（点击展开确认区）
	wipeGo     widget.Clickable // 展开态的「确认删除」
	wipeCancel widget.Clickable // 展开态的「取消」
	wipeInput  widget.Editor    // 确认词输入档（单行）
	wipeArmed  bool
	wipeStatus string // 反馈文案（不匹配 / 已确认 / 失败）
	wipeErr    bool

	// 核心档控件（模型名/思考/档位/外观；provider 编辑走 provs）。
	model    widget.Editor
	hotkey   widget.Editor
	fontSize widget.Editor // D90：正文字号 sp（数值，空 = 不改）
	winW     widget.Editor // D90：主窗像素宽（数值，空 = 不改）
	winH     widget.Editor // D90：主窗像素高
	profName widget.Editor // D110③：profile 名（新建/复制/切换共用输入档）
	// placeholder 自定义输入框占位文字（D279/§7.8）：单行，空 = 用内置文案（随界面语言）。
	placeholder widget.Editor
	think       widget.Bool
	unattend    widget.Bool // D185：无人值守开关（常规页权限区）
	perm        selectField
	// permMax 部署级权限上限（PERM）：首项 "" = 不设上限，运行期保存即热更。
	permMax selectField
	effort  selectField
	// 默认工作档与其判据落位（MODE-2，「系统提示词」页）：分段控件直接落值，保存时随
	// 整个表单一次写盘。存的是表单当前选择（不从快照每帧现算），点一下即是用户的新答案。
	promptMode     string
	promptModeForm string
	promptModeSeg  segmented
	promptModeFSeg segmented
	theme          selectField
	// themePreset 配色预设（§15.4/THEME）：与深浅主题正交，保存后热生效。
	themePreset selectField
	// uiLang 界面语言（D275/§7.8）：保存只写 config，本进程的文案不换（提示重启）。
	// 与 asrLang（录音语种）是两个字段，两者不互相推断。
	uiLang selectField
	scale  selectField // D90：元素缩放（cycle 百分比档）
	save   widget.Clickable
	// D141：欢迎 / 首次运行引导入口（设置窗是唯一入口——托盘与球右键菜单都不带此项）。
	welcomeOpen widget.Clickable

	// 全量分组页控件（D110③）：输出 / 限制 / 提示词 / 高级 raw JSON。
	notify     widget.Bool
	tts        widget.Bool
	outputFile widget.Editor // output.file：回答镜像文件路径（空 = 关）
	maxTurns   widget.Editor
	maxCtx     widget.Editor
	compact    widget.Editor
	toolChars  widget.Editor
	toolTo     widget.Editor
	backupKeep widget.Editor // D254：会话树保留的备份代数（「常规」页存储区）
	rawCfg     widget.Editor // 多行：config.json 原文

	// 花费预算（budget.*，「模型」页）：四个字段随全局保存写回（重启生效）。
	budgetCurrency     widget.Editor
	budgetDaily        widget.Editor
	budgetSessionDaily widget.Editor
	budgetSoftRatio    widget.Editor
	// 桌面操作总开关（computer.enabled，「工具与 MCP」页）：需二次点击确认后生效。
	compOn       widget.Bool
	compArm      bool
	compArmBtn   widget.Clickable
	compCancelBt widget.Clickable
	// 版本检查（update.enabled / update.repo，「关于」页）：随全局保存写回（重启生效）。
	updEnabled widget.Bool
	updRepo    widget.Editor
	// 另外两个常驻注入开关（context.disabled，「对话」页）。
	ctxSignalsOn    widget.Bool
	ctxPlugPromptOn widget.Bool
	// 外部代理限额（delegate.*，「外部代理」页）：随全局保存写回（重启生效）。
	dlTimeout  widget.Editor
	dlConc     widget.Editor
	dlTotal    widget.Editor
	dlOutside  widget.Editor
	dlTerminal widget.Bool
	dlAsk      widget.Editor

	// 上下文管理（context.manage）与常驻注入开关（context.disabled）：「对话」页。
	// ctxAllOn 是「常驻说明」的总开关，语义 = 至少一项开；它与两个子项的不变量每帧在
	// chatPage.Events 里归一（见该函数）。
	ctxMode     selectField
	ctxStrategy selectField
	ctxTurns    widget.Editor
	ctxAllOn    widget.Bool
	ctxNoteOn   widget.Bool
	ctxDateOn   widget.Bool
	// ctxBranchOn 回退提示（REWIND）：事件型开关，与上面两项不同组（不进 ctxAllOn）。
	ctxBranchOn widget.Bool
	// ctxUnattendedOn 无人值守说明：只在无人值守会话里出现，同样不进 ctxAllOn。
	ctxUnattendedOn widget.Bool
	ctxAllPrev      bool // 上一帧的总开关状态（区分「刚打开」与「子项刚全关」）

	// 图错回写（ui.diagram.repair，「常规」页外观区）：解析失败时是否让模型重画。
	diagramRepair widget.Bool

	// 会话与文档（「对话」页）：标题生成 / 时间感知 / 文档上传的用途档与保留时长，
	// 以及上下文管理的两个比例与自定义压缩提示词。
	titleOn       widget.Bool
	clock         selectField
	filesPurpose  selectField
	filesTTL      widget.Editor
	ctxWarn       widget.Editor
	ctxTarget     widget.Editor
	compactPrompt widget.Editor

	// 角色页：投影开关（characters.*）与世界书激活参数（characters.lore.*）。
	charPrefer  widget.Bool
	charPost    widget.Bool
	charConst   widget.Bool
	charExample widget.Bool
	loreOn      widget.Bool
	loreScan    widget.Editor
	loreBudget  widget.Editor

	// 工具页：工具目录预算与恒列名单（tools.ptc.*）。
	catalogTokens widget.Editor
	pinnedTools   widget.Editor

	// 日志页：运行日志级别（ui.log_level；启动时定一次，重启生效）。
	logLevel selectField

	// 常规页：输入栏三键（ui.keys；空 = 该项用缺省）。
	keySend    widget.Editor
	keySteer   widget.Editor
	keyNewline widget.Editor

	// 工具折叠例外名单（tools.defer，「工具与 MCP」页）：多行，一行一个工具名。
	deferUnfold widget.Editor

	// 人格模块树（D144，D145 独立成页）：编辑区实现收在 promptEditor 里，
	// 与历史窗遮罩的「默认模板」页签共用（D154）——字段仍按原名提升，设置页侧
	// 代码不必改称。
	promptEditor

	// provider 编辑区（D110②）：每条一组控件 + 测试/设主/删除；provApply 全量应用。
	// 按卡片折叠（D176 规则二）：每张卡片一行摘要，同一时刻只展开一张
	// （provOpen = 展开的下标；-1 = 全收起）。
	provs       []*providerForm
	primaryIdx  int // 当前 primary（provs 下标；应用时取该条名字）
	provOpen    int // 展开的卡片下标（-1 = 全收起；界面状态，不进 config）
	provAdd     widget.Clickable
	provApply   widget.Clickable
	provStatus  string // provider 区反馈（"" = 默认提示）
	provErr     bool
	provFetched bool             // 本窗会话已自动拉过一轮服务端清单（D181：一窗一次）
	testResults chan testOutcome // 连通性测试异步结果（测试 goroutine 写、帧循环排空）
	win         *app.Window      // 结果回灌的 Invalidate（headless = nil）

	// 降级链（D176 规则三）：链是列表不是文本框——每项 provider / model，可上移/下移/删除/
	// 添加。chain/snapChain 以「磁盘快照」为基线（保存 diff + 未改动判定），链改动随
	// 「保存并应用」写回（重启生效，与 provider 变更同规则）。
	chain     []*fallbackForm
	snapChain []FallbackLink
	chainAdd  widget.Clickable
	// chainChoices 每项的 provider 下拉选项（快照现取：provider 列表可能被「模型服务」页改过，
	// 但那一改要重启才生效，故以开窗快照为准，不每帧重取）。
	chainChoices []ProviderChoice

	// 枚举选择器弹层：全窗唯一的模态，画在 settingsFrame 最后一层。
	pick pickerState

	// 搜索具体设置项（D384）：左栏顶部一个过滤框，结果按「页 · 设置项」列出。
	// searchAll 只在索引趟里置位——让各页把折叠容器按展开出行（见 settings_search.go）。
	// searchAll / capLabel 只在索引趟里置位——前者让各页把折叠容器按展开出行，后者让
	// 字段行只交出标签（见 settings_search.go）。
	search    searchState
	searchAll bool
	capLabel  *string

	// 模型候选与分组选择器（D383）：候选面由装配根实现（Options.ModelCands），弹层
	// 与枚举选择器并列画在最后一层。mpBtns 是各行「选」按钮（按用途 key 常驻）。
	cand   port.ModelCandidateSource
	mp     modelPickState
	mpBtns map[string]*widget.Clickable
	pickCh chan modelPickResult

	// 语音页（D179/D222）：识别/合成各是一份完整配置——服务可借（选择器，选项同
	// chainChoices），端点与密钥也能自己填；音色与风格是自由文本；试听在后台合成一句，
	// 结果经 voiceRes 回灌行内状态。
	asrProv     selectField
	asrKind     selectField
	asrBaseURL  widget.Editor
	asrKey      widget.Editor // 只写不回显（空 = 保持 / 借所选服务的）
	asrKeyUse   widget.Clickable
	asrModel    widget.Editor
	asrPath     widget.Editor // 本地模型文件路径（whisper 用）
	asrLang     selectField
	ttsProv     selectField
	ttsKind     selectField
	ttsBaseURL  widget.Editor
	ttsKey      widget.Editor
	ttsKeyUse   widget.Clickable
	ttsModel    widget.Editor
	ttsVoice    widget.Editor
	ttsDesign   widget.Editor
	ttsStyle    widget.Editor
	ttsTags     widget.Editor
	voiceTry    widget.Clickable
	voiceRes    chan error
	voiceBusy   bool   // 试听合成在途
	voiceStatus string // 试听反馈（成功/失败）
	voiceErr    bool
	// vadOn 按说话分段开关（D295）：默认开，关掉退回整段录音。
	vadOn widget.Bool

	// 联网页（D200）：搜索与抓取各自一组有序提供商（顺序即优先级），加本地抓取的
	// 网络与安全参数。密钥只写不回显（空 = 保持），与 provider 密钥池同规则。
	webSearch    []*webProviderForm
	webFetch     []*webProviderForm
	webSearchAdd widget.Clickable
	webFetchAdd  widget.Clickable
	webCount     widget.Editor // 缺省条数（空 = 不改）
	webMaxChars  widget.Editor // 正文上限（空 = 不改）
	webProxy     widget.Editor
	webUA        widget.Editor
	webTimeout   widget.Editor
	webRobots    widget.Bool // 遵守 robots.txt
	webPrivate   widget.Bool // 允许私网/回环目标（调试）

	// profile 区：新建 / 复制 / 切换配置档，切换须重启才生效（D110③）。
	profCreate widget.Clickable
	profCopy   widget.Clickable
	profSwitch widget.Clickable

	// 采样参数（D204）：整链缺省的四项（空 = 不发送）。
	samplingTemp widget.Editor
	samplingTopP widget.Editor
	samplingMax  widget.Editor
	samplingStop widget.Editor

	// 工具页三件（v1.0.0）：呈现模式选择行 + decide 全键表单。decide 数值空 = 不改
	// （同 maxTurns 规则）；密钥只写不回显（D35 同一套规则）。toolsFold 是内置工具
	// 分组的展开态（界面状态，不进 config；缺省收起）。
	toolsMode       selectField
	decideMode      selectField
	decideBase      widget.Editor
	decideKey       widget.Editor
	decideModel     widget.Editor
	decideTimeout   widget.Editor
	decideTaskChars widget.Editor
	decideRisk      widget.Editor
	decideHuman     widget.Editor
	decideDenyAbove widget.Editor
	decideWarmup    widget.Bool
	decideDeny      widget.Bool
	toolsFold       map[string]bool

	// 关于页（D208）：纯信息页——没有配置项，不进快照也不会进 patch。aboutVersion 取
	// 装配根注入的 Options.Version；图标缓存与两个动作件、反馈文案挂在这里（本窗独占）。
	aboutVersion string
	aboutIcon    aboutIconCache
	aboutOpen    widget.Clickable
	aboutCopy    widget.Clickable
	aboutStatus  string
	aboutErr     bool

	// 关于页的版本检查（UPDATE）：数据面取 Options.Update，nil = 不给检查入口。
	// 检查走后台 goroutine、结果回投帧循环（与存储页扫描同一套规矩）；aboutPlugins
	// 是编译进本二进制的插件名，非空时页面要提示「更新会丢掉它们」。
	aboutUpdate  UpdateManager
	aboutPlugins []string
	upd          updateState

	// 关于页「远程连接」区（仅界面端角色注入 Options.Connection 时出现）：当前状态与
	// 动作按钮、内联的更换服务器表单（地址 / 设备名 / 访问令牌）与反馈行。
	connection ConnectionAdmin
	connEdit   bool
	connURL    widget.Editor
	connName   widget.Editor
	connToken  widget.Editor
	connOpen   widget.Clickable // 断开 / 连接
	connReconn widget.Clickable // 重新连接
	connChange widget.Clickable // 更换服务器（展开 / 收起表单）
	connApply  widget.Clickable // 保存并连接
	connCancel widget.Clickable // 取消编辑
	connStatus string
	connErr    bool

	// 日志页（D305）：logs 取 Options.Logs；文件清单在进入本页时现取（logsLoaded 去重，
	// 刷新按钮重取）。动作按钮按文件名缓存，点击时读那一份的末尾。
	logs       port.LogReader
	logsLoaded bool
	logsFiles  []port.LogFile
	logsBtns   map[string]*widget.Clickable
	logRefresh widget.Clickable
	logOpenDir widget.Clickable
	logStatus  string
	logErr     bool
	// logDiagBtns 诊断与审计按钮组（与 logDiagActions 同下标）；点击经命令通道投递。
	logDiagBtns []widget.Clickable

	// plugRes 插件页异步动作结果（重新扫描动态插件目录；回灌状态行并重建清单）。
	plugRes chan plugActionResult

	// 存储页（BLOBGC）：storage 取 Options.Storage；扫描与清理都走后台 goroutine
	// （结果按代数认领，见 settings_page_storage.go）。
	storage port.AttachmentAdmin
	stor    storageState

	// 插件页（D347）：参数表由插件给，快照在开窗与每次保存成功后现取（见
	// settings_page_plugins.go）。nil = 本页只显示一行「未接线」。
	plugins port.PluginSettings
	plug    pluginSettingsState

	// 本会话页（CFGSC）：数据面是活的（每帧现取），所以状态自带一份 view 与反馈，
	// 与上面那份 deploy 侧快照互不影响。
	sess sessionState

	snap     SettingsSnapshot // 开窗快照（保存 diff 基准 + 变更提示）
	profiles ProfilesSnapshot // profile 区数据面（动作后刷新，D110③）
	status   string           // 保存反馈（本 goroutine 独占；"" = 默认提示）
	err      bool             // 反馈为错误态（红字）
	readOnly bool             // 无写回调：保存仅报只读占位
	focused  bool             // 首帧焦点入首档（其余点击自聚焦，editor.go FocusCmd）
}

// newSettingsFormState 表单控件与固定档的构造骨架（快照无关：列表轴向 / 枚举档 /
// 单行档 / 结果通道）。与快照填表分开 = 开窗路径与测试共用同一构造规则
// 列表轴向属构造不变量——轴向错配会让 material.List 按视口**宽**迭代，只画首行）。
func newSettingsFormState() *settingsForm {
	f := &settingsForm{
		provOpen:       -1, // 开窗全收起（第一张也不自动展开——展开是用户的动作）
		navPage:        -1, // 左栏首帧把选中页对齐进来（等价于滚到顶）
		perm:           selectField{displays: permLevels, values: permLevels},
		permMax:        selectField{displays: permMaxLevels(), values: permMaxValues},
		effort:         selectField{displays: effortLevels(), values: effortValues},
		theme:          selectField{displays: themeLevels(), values: themeValues},
		themePreset:    selectField{displays: themePresetLevels(), values: port.ThemePresetValues()},
		uiLang:         selectField{displays: uiLangLevels(), values: uiLangValues},
		scale:          selectField{displays: zoomLevels, values: zoomValues},
		asrLang:        selectField{displays: langLevels(), values: langValues},
		asrKind:        selectField{displays: asrKindLevels(), values: asrKindValues},
		ttsKind:        selectField{displays: ttsKindLevels(), values: ttsKindValues},
		toolsMode:      selectField{displays: toolsModeLevels(), values: toolsModeValues},
		decideMode:     selectField{displays: decideModeLevels(), values: decideModeValues},
		ctxMode:        selectField{displays: contextModeLevels(), values: contextModeValues},
		ctxStrategy:    selectField{displays: contextStrategyLevels(), values: contextStrategyValues},
		clock:          selectField{displays: clockLevels(), values: clockValues},
		filesPurpose:   selectField{displays: filesPurposeLevels(), values: filesPurposeValues},
		logLevel:       selectField{displays: logLevelLevels(), values: logLevelValues},
		toolsFold:      map[string]bool{},
		testResults:    make(chan testOutcome, 8),
		toolRes:        make(chan toolActionResult, 16),
		skillRes:       make(chan skillActionResult, 16),
		plugRes:        make(chan plugActionResult, 4),
		logDiagBtns:    make([]widget.Clickable, len(logDiagActions)),
		voiceRes:       make(chan error, 2),
		toolBtns:       map[string]*widget.Clickable{},
		delegateBtns:   map[string]*widget.Clickable{},
		taskBtns:       map[string]*widget.Clickable{},
		sigTopicChecks: map[string]*widget.Bool{},
		delegateRes:    make(chan delegateProbeOutcome, 8),
		delegateBusy:   map[string]bool{},
		skillBtns:      map[string]*widget.Clickable{},
		secretBtns:     map[string]*widget.Clickable{},
		// 密钥库快照「上次 Revision」起点 −1：**首帧必采纳**。若起点取 0，库
		// Revision 恰为 0（空库、或本进程 provider 写路径直接写进密钥库未经过本管理面）
		// 时会被当「没变」而跳过，窗口打开即显示空列表。
		secretsRev: -1,
		// 技能页快照同理：起点 −1 让首帧必采纳（空安装面 Revision 常为 0）。
		skillsRev: -1,
		polSegs:   map[string]*segmented{},
		mpBtns:    map[string]*widget.Clickable{},
		// 角色页头像异步解码的结果通道与记账（§5.17）。
		charBtns:   map[string]*widget.Clickable{},
		presetBtns: map[string]*widget.Clickable{},
	}
	// 头像缓存：异步结果回灌后催本窗重绘。回调**调用时**现取 f.win（次窗在
	// newSettingsForm 返回后才赋值 runSecondary 的 w），故闭包捕获 f 而非 win 本身。
	f.charAvatars = newAvatarCache(charAvatarPx, func() {
		if f.win != nil {
			f.win.Invalidate()
		}
	})
	f.promptEditor.init()
	// 防线按页复制：行列表轴向恒纵向（material.List 未设轴向 = Horizontal，
	// 按视口**宽**迭代 → 只画首行、其余空白窗底）。页数按注册表长度给（D162）。
	f.pages = make([]widget.List, settingsPageCount)
	f.navBtns = make([]widget.Clickable, settingsPageCount)
	for i := range f.pages {
		f.pages[i].Axis = layout.Vertical
	}
	f.navList.Axis = layout.Vertical     // 左栏同款：未设轴向会按视口宽迭代，只画第一项
	f.search.list.Axis = layout.Vertical // 搜索结果列表同款（D384）
	f.viewer.list.Axis = layout.Vertical // 只读查看弹层行列表（试跑结果 / 运行日志）
	f.taskEd.init()                      // 任务编辑器浮层的列表轴向与单行编辑档
	for _, ed := range []*widget.Editor{&f.model, &f.hotkey, &f.fontSize, &f.winW, &f.winH, &f.profName, &f.placeholder,
		&f.budgetCurrency, &f.budgetDaily, &f.budgetSessionDaily, &f.budgetSoftRatio,
		&f.updRepo, &f.dlTimeout, &f.dlConc, &f.dlTotal, &f.dlOutside, &f.dlAsk,
		&f.tasksMaxConc, &f.sigGlobal, &f.sigQuotaHour, &f.sigQuotaDay, &f.sigBudgetDay,
		&f.connURL, &f.connName, &f.connToken} {
		ed.SingleLine = true // 表单单行档（Enter 无提交语义，保存走按钮）
	}
	f.connToken.Mask = '•' // 访问令牌不回显明文
	// 自动化页两段配置的缺省（与 config 键缺失同义；快照来了再由 fillExtras 覆盖）。
	f.tasksNotify.Value, f.tasksAutoBg.Value = true, true
	f.tasksMaxConc.SetText("2")
	f.sigModeVal = "observe"
	f.sigQuotaHour.SetText("0")
	f.sigQuotaDay.SetText("0")
	f.setSignalTopics(nil)
	// 密钥库页：键名与值都是单行档；值档掩码显示（肩上可视读，写入磁盘/日志仍不回显）。
	f.secretName.SingleLine = true
	f.secretValue.SingleLine = true
	f.secretValue.Mask = '•'
	f.wipeInput.SingleLine = true // 确认词单行档（Enter 无提交语义，执行走按钮）
	return f
}

// initAbout 关于页的注入点：构建版本、版本检查面、内嵌插件清单。
//
// 一键更新开关的初值在这里取一次（配置里默认关）；帧内只在用户改动时写回。
func (f *settingsForm) initAbout(u *UI) {
	f.aboutVersion = u.opts.Version // 空 / dev = 开发构建
	f.aboutUpdate = u.opts.Update   // nil = 不给检查入口
	f.aboutPlugins = u.opts.BuildPlugins
	f.connection = u.opts.Connection // 远程界面端连接管理面（普通角色 nil）
	if f.aboutUpdate != nil {
		f.upd.auto.Value = f.aboutUpdate.Auto()
		f.upd.autoSaved = f.upd.auto.Value
	}
}

// newSettingsForm 开窗现取快照填表：读回调缺失 = 空表单，写回调缺失 = 只读占位。
func newSettingsForm(u *UI) *settingsForm {
	f := newSettingsFormState()
	f.initAbout(u)             // 关于页：构建版本、版本检查与一键更新开关
	f.logs = u.opts.Logs       // 日志页的读侧（D305；nil = 只读占位）
	f.storage = u.opts.Storage // 存储页的占用与清理面（nil = 本页只读占位）
	f.readOnly = u.opts.ApplySettings == nil
	if u.opts.Profiles != nil {
		f.profiles = u.opts.Profiles.Snapshot() // D110③：profile 区数据面
	}
	if u.opts.ProviderMgr != nil {
		snap := u.opts.ProviderMgr.Snapshot()
		f.loadProviders(snap)    // D110②：provider 编辑区
		f.loadChainChoices(snap) // D176 规则三：降级链的 provider 选项
	}
	f.tools = u.opts.Tools          // D143：工具与 MCP 管理面（nil = 只读占位）
	f.mem = u.opts.Memory           // D372：记忆来源选择面（nil = 只读说明）
	f.mcp = u.opts.MCP              // v1.2.0：MCP 声明管理面（nil = 只读清单）
	f.mcpAddT = mcpTransportField() // 新增区的传输方式选择器（选项随语言走，构造时才定）
	f.mcpAddN.SingleLine = true
	f.mcpAddC.SingleLine = true
	f.delegates = u.opts.Delegates // D270：外部代理管理面（nil = 只读占位）
	f.syncDelegateSnapshot()       // 开窗即取一次（含一次 PATH 探测）
	f.delegateAddN.SingleLine = true
	f.delegateAddC.SingleLine = true
	f.tasksAdmin = u.opts.Tasks     // 自动化页：主动任务管理面（nil = 只读占位）
	f.signalsAdmin = u.opts.Signals // 自动化页：信号流水只读快照（nil = 只读占位）
	// 字段档不在这里预填：展开是用户的动作，展开那一刻才把草稿对齐回快照。
	f.secrets = u.opts.Secrets // 密钥库管理面（nil = 只读占位）
	f.syncSecretsSnapshot()    // 开窗即取一次（帧首同款；动作后再取）
	f.dataDir = u.opts.DataDir // 数据目录删除入口（nil = 按钮禁用；动作面见 settings_datadir.go）
	f.skills = u.opts.Skills   // D202/D203：技能管理面（nil = 只读占位）
	f.cand = u.opts.ModelCands // D383：模型候选面（nil = 不出现「选」按钮）
	f.syncSkillsSnapshot()     // 开窗即取一次（帧首同款；动作后再取）
	f.skillSource.SingleLine = true
	f.skillDirInput.SingleLine = true
	// 插件页（D347）：开窗现取一次分区表与插件清单；未接线时页面显示一行说明。
	f.plugins = u.opts.PluginSettings
	f.plug.wired = f.plugins != nil
	f.plug.admin = u.opts.PluginAdmin
	f.reloadPluginSettings()
	f.initCharacters(u)
	f.charSource.SingleLine = true // §5.17：角色卡清单（nil = 只读占位）
	f.initPresets(u)               // PRESET：设置窗预设页管理面（nil = 只读占位）
	f.initBackup(u)                // BACKUP：设置窗备份页管理面（nil = 只读占位）
	f.wireSession(u.opts.Session)  // CFGSC：本会话页数据面（细节见 settings_session.go）
	if u.opts.Settings == nil {
		return f
	}
	s := u.opts.Settings()
	if s.Permission == "" {
		s.Permission = "strict" // 快照未就绪（Agent 晚于 UI 构造）对齐默认档 perm.DefaultLevel，防误发切换
	}
	if s.Scale == 0 {
		s.Scale = 1.0 // D90：config 未配 = 缺省（表单显示 100%）
	}
	if s.FontSize == 0 {
		s.FontSize = fontSpBase
	}
	f.initSnapshotEditors()
	f.asrKey.Mask = '•' // 只写不回显（D35 同一套规则）
	f.ttsKey.Mask = '•'
	f.decideKey.Mask = '•'
	// f.sysPrompt / f.rawCfg 保持多行（表单仅有的多行档）。
	f.snap = s
	f.model.SetText(s.Model)
	// api_key 只写不回显（D35）：字段恒空，留空 = 保持不变。
	f.hotkey.SetText(s.Hotkey)
	f.think.Value = s.Think
	f.unattend.Value = s.Unattended
	f.perm.setValue(s.Permission)
	f.permMax.setValue(s.PermMax)
	f.effort.setValue(s.Effort)
	// MODE-2：默认档与判据落位。空/词表外归生效默认（b / resident），表单因此永远有
	// 一个选中项；写回侧按启动期同一套词表再校验一遍。
	f.promptMode = promptModeNorm(s.PromptMode)
	f.promptModeForm = promptModeFormNorm(s.PromptModeForm)
	f.theme.setValue(s.Theme)                                        // "" 未命中 → 首项 = 跟随系统
	f.themePreset.setValue(port.NormalizeThemePreset(s.ThemePreset)) // 缺失/未知 → 首项 aqua
	f.uiLang.setValue(s.Lang)                                        // "" 未命中 → 首项 = 跟随系统（与 config 键缺失同义）
	f.placeholder.SetText(s.Placeholder)
	f.scale.setValue(fmt.Sprintf("%g", s.Scale))
	f.fontSize.SetText(fmt.Sprintf("%g", s.FontSize))
	if s.WindowWidth > 0 {
		f.winW.SetText(strconv.Itoa(s.WindowWidth))
	}
	if s.WindowHeight > 0 {
		f.winH.SetText(strconv.Itoa(s.WindowHeight))
	}
	f.fillDeploySnapshotA(s)
	f.fillDeploySnapshotB(s)
	return f
}

// initSnapshotEditors 给表单里的单行编辑档统一设 SingleLine 并处理密钥框掩码。
func (f *settingsForm) initSnapshotEditors() {
	for _, ed := range []*widget.Editor{&f.maxTurns, &f.maxCtx, &f.compact, &f.toolChars, &f.toolTo, &f.backupKeep, &f.outputFile,
		&f.ctxTurns, &f.ctxWarn, &f.ctxTarget, &f.compactPrompt, &f.filesTTL,
		&f.loreScan, &f.loreBudget, &f.catalogTokens,
		&f.keySend, &f.keySteer, &f.keyNewline,
		&f.asrModel, &f.asrPath, &f.asrBaseURL, &f.asrKey, &f.ttsModel, &f.ttsBaseURL, &f.ttsKey,
		&f.ttsVoice, &f.ttsDesign, &f.ttsStyle, &f.ttsTags,
		&f.webCount, &f.webMaxChars, &f.webProxy, &f.webUA, &f.webTimeout,
		&f.samplingTemp, &f.samplingTopP, &f.samplingMax, &f.samplingStop,
		&f.decideBase, &f.decideKey, &f.decideModel, &f.decideTimeout, &f.decideTaskChars,
		&f.decideRisk, &f.decideHuman, &f.decideDenyAbove} {
		ed.SingleLine = true
	}
}

// fillDeploySnapshotA 快照 → 表单回填（通用页 / 工具 / 上下文 / 会话 / 角色 / 目录 / 输入键）。
func (f *settingsForm) fillDeploySnapshotA(s SettingsSnapshot) {
	// 通用页与分组页的开关/数值项填表（D110③ 起 config 全量字段都在设置窗可见）。
	f.notify.Value, f.tts.Value = s.Notify, s.TTS
	f.outputFile.SetText(s.OutputFile)
	if s.MaxTurns > 0 {
		f.maxTurns.SetText(strconv.Itoa(s.MaxTurns))
	}
	if s.MaxContextTokens > 0 {
		f.maxCtx.SetText(strconv.Itoa(s.MaxContextTokens))
	}
	if s.CompactThreshold > 0 {
		f.compact.SetText(fmt.Sprintf("%g", s.CompactThreshold))
	}
	if s.ToolOutputChars > 0 {
		f.toolChars.SetText(strconv.Itoa(s.ToolOutputChars))
	}
	if s.ToolTimeoutSec > 0 {
		f.toolTo.SetText(strconv.Itoa(s.ToolTimeoutSec))
	}
	if s.BackupKeep > 0 {
		f.backupKeep.SetText(strconv.Itoa(s.BackupKeep))
	}
	f.sysPrompt.SetText(s.SystemPrompt)
	f.rawCfg.SetText(s.RawJSON)
	f.fillExtras(s)
	f.builtins = s.Builtins
	f.fillToolsSnapshot(s)
	// 上下文管理（「对话」页）：档位与截断参数按生效值回填；保留轮数为 0 时留空
	// （空 = 按 token 目标自动裁剪，与填 0 同义，留空读起来才是「没设」）。
	f.ctxMode.setValue(contextModeNorm(s.ContextMode))
	f.ctxStrategy.setValue(contextStrategyNorm(s.ContextStrategy))
	if s.ContextKeepTurns > 0 {
		f.ctxTurns.SetText(strconv.Itoa(s.ContextKeepTurns))
	}
	f.ctxNoteOn.Value = !s.ContextOffNote
	f.ctxDateOn.Value = !s.ContextOffDate
	f.ctxBranchOn.Value = !s.ContextOffBranch
	f.ctxUnattendedOn.Value = !s.ContextOffUnattended
	f.ctxSignalsOn.Value = !s.ContextOffSignals
	f.ctxPlugPromptOn.Value = !s.ContextOffPluginPrompt
	f.ctxAllOn.Value = f.ctxNoteOn.Value || f.ctxDateOn.Value
	f.ctxAllPrev = f.ctxAllOn.Value
	// 图错回写（「常规」页）：默认开。
	f.diagramRepair.Value = !s.DiagramRepairOff
	// 工具折叠例外（「工具与 MCP」页）：一行一个名字。
	f.deferUnfold.SetText(strings.Join(s.DeferUnfold, "\n"))
	// 上下文管理的两个比例与压缩提示词（「对话」页）：比例按生效值回填，
	// 提示词路径原样（空 = 内置）。
	if s.WarnAt > 0 {
		f.ctxWarn.SetText(fmt.Sprintf("%g", s.WarnAt))
	}
	if s.TargetRatio > 0 {
		f.ctxTarget.SetText(fmt.Sprintf("%g", s.TargetRatio))
	}
	f.compactPrompt.SetText(s.CompactPromptFile)
	// 会话与文档（「对话」页）：标题默认开；时间感知与用途档按生效值归一。
	f.titleOn.Value = s.TitleEnabled
	f.clock.setValue(clockNorm(s.ClockMode))
	f.filesPurpose.setValue(filesPurposeNorm(s.FilesPurpose))
	if s.FilesTTLHours > 0 {
		f.filesTTL.SetText(strconv.Itoa(s.FilesTTLHours))
	}
	// 角色页：投影开关与世书参数（0 = 内置缺省，留空即可表达）。
	f.charPrefer.Value = s.CharPreferSystemPrompt
	f.charPost.Value = s.CharApplyPostHistory
	f.charConst.Value = s.CharInjectConstantBook
	f.charExample.Value = s.CharInjectExamples
	f.loreOn.Value = s.LoreEnabled
	if s.LoreScanDepth > 0 {
		f.loreScan.SetText(strconv.Itoa(s.LoreScanDepth))
	}
	if s.LoreBudgetRatio > 0 {
		f.loreBudget.SetText(fmt.Sprintf("%g", s.LoreBudgetRatio))
	}
	// 工具页：目录预算与恒列名单（预算 0 是有效取值「只列命名空间」，照实回填）。
	f.catalogTokens.SetText(strconv.Itoa(s.CatalogTokens))
	f.pinnedTools.SetText(strings.Join(s.Pinned, "\n"))
	// 日志页：级别按 info 归一（空串在配置里等价于 info）。
	f.logLevel.setValue(logLevelNorm(s.LogLevel))
	// 常规页：输入栏三键（空 = 该项用缺省）。
	f.keySend.SetText(s.KeySend)
	f.keySteer.SetText(s.KeySteer)
	f.keyNewline.SetText(s.KeyNewline)
}

// fillToolsSnapshot 工具页（呈现模式 + decide）回填：数值/阈值按「有值才回填」
// （空 = 保持现值的表单规则）；密钥框恒空。
func (f *settingsForm) fillToolsSnapshot(s SettingsSnapshot) {
	f.toolsMode.setValue(toolsModeNorm(s.ToolsMode))
	f.decideMode.setValue(decideModeNorm(s.DecideMode))
	f.decideBase.SetText(s.DecideBaseURL)
	f.decideModel.SetText(s.DecideModel)
	if s.DecideTimeoutMS > 0 {
		f.decideTimeout.SetText(strconv.Itoa(s.DecideTimeoutMS))
	}
	if s.DecideTaskChars > 0 {
		f.decideTaskChars.SetText(strconv.Itoa(s.DecideTaskChars))
	}
	if s.DecideRiskBelow > 0 {
		f.decideRisk.SetText(fmt.Sprintf("%g", s.DecideRiskBelow))
	}
	if s.DecideHumanBelow > 0 {
		f.decideHuman.SetText(fmt.Sprintf("%g", s.DecideHumanBelow))
	}
	if s.DecideHumanAbove > 0 {
		f.decideDenyAbove.SetText(fmt.Sprintf("%g", s.DecideHumanAbove))
	}
	f.decideWarmup.Value = s.DecideWarmup
	f.decideDeny.Value = s.DecideDenyEnabled
}

// fillDeploySnapshotB 快照 → 表单回填（语音 / 人格 / 降级链 / 联网 / 采样）。
func (f *settingsForm) fillDeploySnapshotB(s SettingsSnapshot) {
	// 语音页填表（D179/D222）：provider 选项来自本窗的 provider 快照；未配置 = 首项。
	// 端点原样回填；密钥框恒空（只写不回显）。
	f.setAudioProviderChoices(s.ASRProvider, &f.asrProv)
	f.setAudioProviderChoices(s.TTSProvider, &f.ttsProv)
	f.asrLang.setValue(s.ASRLang)
	f.asrKind.setValue(s.ASRKind)
	f.ttsKind.setValue(s.TTSKind)
	f.asrBaseURL.SetText(s.ASRBaseURL)
	f.ttsBaseURL.SetText(s.TTSBaseURL)
	f.asrModel.SetText(s.ASRModel)
	f.asrPath.SetText(s.ASRModelPath)
	f.ttsModel.SetText(s.TTSModel)
	f.ttsVoice.SetText(s.TTSVoice)
	f.ttsDesign.SetText(s.TTSDesign)
	f.ttsStyle.SetText(s.TTSStyle)
	f.ttsTags.SetText(s.TTSTags)
	f.vadOn.Value = s.VADEnabled // D295：默认开
	f.loadPrompts(s.PromptModules, s.PromptPersona)
	f.loadFallback(s.Fallback, f.chainChoices) // D176 规则三：降级链
	f.loadWeb(s)                               // D200：联网提供商与本地抓取参数
	// D204：采样参数填表（空串 = 不发送，保持空）。
	f.samplingTemp.SetText(s.SamplingTemperature)
	f.samplingTopP.SetText(s.SamplingTopP)
	f.samplingMax.SetText(s.SamplingMaxTokens)
	f.samplingStop.SetText(s.SamplingStop)
}

// splitRefList 逗号/分号/空白分隔的引用名列表（去空、去重且保序）。
func splitRefList(s string) []string {
	fields := strings.FieldsFunc(s, func(r rune) bool {
		switch r {
		case ',', '，', ';', '；', '\n', '\r', '\t', ' ':
			return true
		}
		return false
	})
	out := make([]string, 0, len(fields))
	seen := map[string]bool{}
	for _, name := range fields {
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	return out
}
