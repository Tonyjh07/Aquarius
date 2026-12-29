package uigui

// 本文件只留尺寸常量、行种类与行模型（pageRows 的行计划）；帧骨架见 settings_frame.go，
// 行布局计算见 settings_row_layout.go，行体与控件见 settings_row_body.go。

import (
	"gioui.org/unit"
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

// fieldH 文本档高度下限（dp，经 gtx.Dp 消费）：单行编辑器 + 上下留白（material 无
// 内建输入框边框）。实际高由 editorBox 自适应（≥ 编辑器行高 + 留白，D113 验收补充）。
const fieldH = 40

// fieldLabelW 标签列宽（dp，经 gtx.Dp 消费）：对齐各行控件起点。
//
// **按语言取宽**：中文标签多数在四到六字之间（「接口地址」「单会话日预算」），列宽给到
// 108dp 才容得下六字一行；同时留给控件区的宽度仍够（最小窗口下约 500dp）。英文同理，
// 同一意思的文字长得多，单独给 150。这不是 i18n 文案问题，是布局写死的宽度只对一种语言成立。
func fieldLabelW() unit.Dp {
	if i18n.Current() == i18n.LangEn {
		return 150
	}
	return 108
}

// rowKind 表单行类型（动态行计划：provider 编辑区行数随 providers 数量变化，D110②；
// D142 起按页分组——页序与页内容见 pageRows）。
type rowKind int

// rowInsetDp 每行上下左右的行腔留白（各页共用，D148）。
// 原值 14dp 让表单文字几乎贴住卡片描边，抬到 18dp 后行间与卡内都有了呼吸；
// 这是「设置页密度」的唯一旋钮，调 rowInsetDp = 同时调所有页，不要逐页微调。
const rowInsetDp = 18

// rowSectionTopDp 分区标题的**上**留白；下留白用 rowSectionGapDp。
//
// 间距要有亲疏（D209）：标签贴住自己所属的那一组。改前标题上下各 18dp、叠上卡片组界的
// 18dp 后正好浮在两组中间（上下各 36dp），读者分不清标签属于上面还是下面那组——实测
// 在「模型」页「思考与推理」与上下两张卡之间完全对称。现在上留白 > 下留白：标题
// 视觉上归到下面那张卡，组与组之间的空档也明显大于卡内行距。
const (
	rowSectionTopDp = 30 // 标题与**上一组**之间（组间）
	rowSectionGapDp = 6  // 标题与**自己那一组**之间（组内）
)

// cardInnerDp 卡内四边留白（dp）：字段不贴着卡片描边，行距也由 cardInnerDp 承担。
const cardInnerDp = 14

const (
	rowTitle   rowKind = iota // 页标题（页名）
	rowSection                // 分组小标题（text = 分组名）
	rowProfCurrent
	rowProfName
	rowProfBtns
	rowWelcome // D141：欢迎 / 首次运行引导入口（两个菜单都不带，唯此一处 + 首跑自动）
	rowModelName
	rowPerm
	rowPermMax    // PERM：部署级权限上限（权限区内，紧跟权限等级）
	rowUnattended // D185：无人值守开关（权限区内，紧跟权限等级）
	rowThink
	rowEffort
	rowHotkey
	rowLang // D275/§7.8：界面语言（三态；保存只写 config，重启生效）
	// rowPlaceholder D279/§7.8：输入框占位文字（自定义灰字，单行；空 = 内置文案随语言变）。
	// 紧跟在界面语言下面：两者都是「界面长什么样」，且热/冷生效的属性不同，并排才好对比。
	rowPlaceholder
	rowTheme
	rowThemePreset // §15.4/THEME：配色预设（与深浅档正交，保存后热生效）
	rowScale
	rowFontSize
	rowWinSize
	rowNotify
	rowTTS
	rowOutputFile // 回答镜像文件路径（output.file；空 = 关，保存后热生效）
	rowBackupKeep // D254：会话树保留的备份代数（「常规」页存储区）
	rowDataWipe   // 删除整个数据目录（输入确认词 + 退出时删；见 settings_datadir.go）
	rowMaxTurns
	rowMaxCtx
	rowCompact
	rowToolChars
	rowToolTo
	// 上下文管理（context.manage）与常驻注入（context.disabled）：「对话」页。
	rowCtxMode       // 上下文管理档（选择器：none / truncate / compact）
	rowCtxStrategy   // 截断策略（选择器：oldest / tool_first）
	rowCtxTurns      // 截断时至少保留最近几轮（单行档）
	rowCtxWarn       // 预警比例（context.manage.warn_at；不处理档才生效）
	rowCtxTarget     // 截断目标比例（truncate.target_ratio）
	rowCompactPr     // 自定义压缩提示词文件（compact.prompt_file；空 = 内置）
	rowCtxAll        // 常驻说明总开关（两项的子项全开 / 全关）
	rowCtxNote       // 常驻说明子项
	rowCtxDate       // 日期说明子项
	rowCtxBranch     // 回退提示子项（事件型：只在树回退/分叉后出现，不参与总开关）
	rowCtxUnattended // 无人值守说明子项（只在无人值守会话里出现，不参与总开关）
	// 会话与文档（「对话」页）：标题生成 / 时间感知 / 文档上传的用途档与保留时长。
	rowTitleOn      // 首轮请求让模型顺带生成会话标题（title.enabled）
	rowClockMode    // 时间感知档（clock.mode：off / live / tree）
	rowFilesPurpose // 文档上传用途档（files.purpose；首项 = 不上传）
	rowFilesTTL     // 服务端保留小时数（files.ttl_seconds；0 = 不过期）
	// 图错回写（ui.diagram.repair）：「常规」页外观区。
	rowDiagramRepair
	// 输入栏三键（ui.keys）：「常规」页外观区，紧跟在全局快捷键之后。
	rowKeySend    // 发送键（空 = Enter）
	rowKeySteer   // 引导键（空 = Shift+Enter）
	rowKeyNewline // 换行键（空 = Ctrl+Enter）
	// 工具目录（tools.ptc）：预算与恒列名单，「工具与 MCP」页呈现模式之后。
	rowCatalogTokens // 目录 token 预算（0 = 只列命名空间行）
	rowPinnedTools   // 恒列工具名（多行档，一行一个）
	// 运行日志级别（ui.log_level）：「日志」页顶部。
	rowLogLevel
	// 工具折叠（tools.defer）：「工具与 MCP」页内置工具区之后。
	rowDeferNote   // 折叠规则说明
	rowDeferUnfold // 不折叠名单（多行档）
	rowSysPrompt
	rowRaw
	// D176 规则二：「模型服务」页 provider 卡片。
	rowProvSummary // 折叠卡片收起态摘要行（点击展开/收起）
	rowProvName    // 名称（单行档）
	rowProvKind    // 协议（选择器：chat/responses/anthropic）
	rowProvBase    // 接口地址
	rowProvModels  // 「模型列表」块头（标题 + 「获取模型」按钮 + 拉取反馈；D181）
	rowProvTok
	rowProvUnsup
	rowProvHead // 展开区内小标题（text = 分区名，如「密钥池」）
	rowProvKey  // 密钥池单行（field = keyForms 下标）
	rowProvKeyAdd
	rowProvModel      // 模型列表单行（field = modelForms 下标）
	rowProvModelPager // 模型列表分页条（prov = 下标；仅一页装不下时出现）
	rowProvModelAdd
	rowProvBtns
	rowProvAdd
	rowProvApply
	// 模型页·降级链：一项一行，链窄于当前模型能力时顶部出警示行（D176）。
	rowChainNote // 链窄于当前模型能力时的警示（text = 文案）
	rowChainItem // 降级链一项（field = f.chain 下标）
	rowChainAdd  // 「＋ 添加降级项」
	// D204：采样参数（「模型」页），整链缺省 + 逐模型覆盖在「模型服务」页。
	rowSamplingTemp // temperature（单行档；空 = 不发送）
	rowSamplingTopP // top_p（单行档；空 = 不发送）
	rowSamplingMax  // max_tokens（单行档；空 = 不发送）
	rowSamplingStop // stop（JSON 数组文本，如 ["\n"]）
	rowSamplingNote // 说明（0 与留空的区别）
	// 工具与 MCP 页：内置工具逐条开关 + 已连 server 的状态行与动作按钮（D143）。
	rowBuiltin     // 内置工具行（name = 工具名；field = 快照下标；含放行档位分段）
	rowPlugin      // 插件行（name = 插件名；field = 快照下标）
	rowToolsEmpty  // 占位/空态（text = 文案）
	rowToolsStatus // 异步动作反馈状态行
	// D280/D282：放行档位并进工具页——说明、外部代理整来源一行、硬名单、执行类确认。
	rowToolsNote    // 内置工具区说明（默认跟随哪个权限档）
	rowToolsAgent   // 外部代理 · 全部请求（一个档位分段）
	rowToolsSecret  // 密钥引用 · 虚拟键（一个档位分段，SEC-6）
	rowToolsHard    // 硬名单说明（text 忽略；文案在 Body 内）
	rowToolsConfirm // 执行类自动放行的行内二次确认（field = 内置工具下标）
	rowToolsDir     // 目录级放宽一条（field = 快照 DirRules 下标；带撤销钮）
	// MCP server 声明管理（v1.2.0）：config 来源的条目可展开成字段级编辑，页底是新增区。
	// 动作与表单状态在 settings_mcp.go，渲染在 mcp_admin.go。
	rowMCPTools     // 一条 server 的动作行（编辑 / 测试连接 / 删除；field = 快照下标）
	rowMCPConfirm   // 删除行内确认（name = server 名）
	rowMCPTransport // 传输方式（选择器：stdio / streamable-http）
	rowMCPCommand   // 启动命令（stdio；单行）
	rowMCPArgs      // 参数（stdio；多行，一行一个）
	rowMCPEnv       // 环境变量（stdio；多行 KEY=VALUE）
	rowMCPURL       // 端点地址（streamable-http；单行）
	rowMCPHeaders   // 请求头（streamable-http；多行 KEY=VALUE）
	rowMCPRisk      // 风险档（选择器：safe / confirm）
	rowMCPCaps      // 能力声明（逗号分隔）
	rowMCPSave      // 保存 / 测试连接（field = 快照下标）
	rowMCPAdd       // 新增区：名字 + 传输方式 + 启动命令 + 添加
	rowMCPStatus    // 动作反馈（不落卡）
	// 外部代理页（D270）：清单逐条（命令行编辑 + 启用/设缺省）+ 页级「重新检测」。
	// A1 起每条可展开为字段级编辑（命令 / 参数 / 环境 / 工作目录 / 根集 + 测试连接）。
	rowDlgItem    // 一个代理的头部（field = Agents 下标）
	rowDlgCmd     // 展开区：可执行命令（单行档）
	rowDlgArgs    // 展开区：参数（多行档，一行一个）
	rowDlgEnv     // 展开区：环境变量（多行档，一行一个 KEY=VALUE）
	rowDlgWorkdir // 展开区：工作目录（单行档）
	rowDlgSave    // 展开区：保存 / 测试连接（field = Agents 下标）
	rowDlgProbe   // 展开区：上次探测的回执（field = Agents 下标）
	rowDlgAdd     // 新增条目：名字 + 命令行 + 「添加」
	rowDlgEmpty   // 空态/未接线占位（text = 文案）
	rowDlgNote    // 说明（text 忽略；文案在 Body 内）
	rowDlgRefresh // 「重新检测」页级动作
	rowDlgStatus  // 动作反馈状态行
	// 技能页：技能根目录、已装技能（行内更新/卸载）、安装来源输入档（D202/D203）。
	rowSkillItem   // 已安装技能一行（field = Skills 下标；行内更新/卸载）
	rowSkillEmpty  // 空态/未接线占位（text = 文案）
	rowSkillNote   // 说明（text 忽略；文案在 Body 内）
	rowSkillSource // 安装来源输入档（+「安装」按钮）
	rowSkillPick   // 「选择文件…」/「选择文件夹…」（原生选择框只填来源框）
	rowSkillDir    // 技能根一项（field = Dirs 下标）
	rowSkillDirAdd // 新增额外技能根（输入档 + 「添加」）
	rowSkillRescan // 「重新扫描」页级动作
	rowSkillWarn   // 未加载条目一项（field = Warnings 下标）
	rowSkillStatus // 异步动作反馈状态行
	// 角色页（§5.17）：已导入角色卡清单 + 导入入口（动作经 /character 命令通道）。
	rowCharItem   // 已导入角色卡一行（field = Items 下标；行内开始对话 / 删除）
	rowCharEmpty  // 空态/未接线占位（text = 文案）
	rowCharWarn   // 读目录失败提示（text = 文案）
	rowCharNote   // 说明（text 忽略；文案在 Body 内）
	rowCharSource // 卡文件来源输入档（+「导入」按钮）
	rowCharPick   // 「选择文件…」（原生选择框只填来源框）
	rowCharStatus // 动作反馈状态行
	// 角色卡投影开关与世界书激活（characters.*）：「角色」页顶部。
	rowCharPrefer  // 卡里的人格顶掉用户人格引用（prefer_system_prompt；默认关）
	rowCharPost    // 每轮追加卡的尾部指令（apply_post_history；默认开）
	rowCharConst   // 常驻世界书条目进 @char.book（inject_constant_book；默认开）
	rowCharExample // mes_example 落注入节点（inject_examples；默认开）
	rowLoreOn      // 世界书按关键词激活（lore.enabled；默认开）
	rowLoreScan    // 扫描最近多少条消息（lore.scan_depth；0 = 缺省）
	rowLoreBudget  // 世界书能占上下文预算的比例（lore.budget_ratio；0 = 缺省）
	// D144：人格模块树（「系统提示词」页，D145 独立成页）。
	rowPromptNote     // 说明（text = 文案）
	rowPromptMode     // 默认工作档（MODE-2：三档分段）
	rowPromptModeForm // 判据落位（MODE-2：常驻人格 / 每轮注入 + 说明）
	rowPromptGrid     // 模块库三列网格（D148；整块占一行，模块数不影响行数）
	rowPromptRef      // 人格引用行（field = promptRefs 下标）
	rowPromptRefAdd   // 「＋ 添加引用」
	rowPromptBuiltin  // 内置只读模块行（field = builtins 下标）
	rowPromptPreview  // 组合预览（只读全文）
	// D161：密钥库页（名字 + 尾 4 位掩码；值永不回显）。
	rowSecretEntry  // 已存条目行（name = 键名；行内删除/二次确认）
	rowSecretEmpty  // 空态/未接线占位（text = 文案）
	rowSecretNote   // 导入区说明（文案走 i18n，text 忽略）
	rowSecretImport // 「收进存量明文」按钮行（按钮 + 右侧一行导入反馈；D304）
	rowSecretName   // 新增/覆盖的键名（单行编辑档）
	rowSecretValue  // 新增/覆盖的值（单行编辑档；动作后恒清空）
	rowSecretAdd    // 「存入」按钮行
	rowSecretClear  // 「清除全部模型创建」行（SEC-7；行内二次确认）
	rowSecretStatus // 存入/删除反馈状态行
	// D179：语音页（识别 / 合成 / 音色与风格 / 试听）。D222 起每路另有端点与密钥。
	rowAudioASRProvider // 识别服务（选择器选 provider）
	rowAudioASRKind     // 识别方式（选择器：对话接口 / 本地 whisper / OpenAI / FunASR）
	rowAudioASREndpoint // 识别端点（空 = 用所选服务的）
	rowAudioASRKey      // 识别密钥（只写不回显）
	rowAudioASRModel    // 识别模型（单行档）
	rowAudioASRPath     // 本地识别模型文件路径（whisper 用）
	rowAudioLang        // 录音语种提示（选择器）
	rowAudioTTSProvider // 合成服务（选择器选 provider）
	rowAudioTTSKind     // 合成方式（选择器：对话接口 / VITS / GPT-SoVITS）
	rowAudioTTSEndpoint // 合成端点（空 = 用所选服务的）
	rowAudioTTSKey      // 合成密钥（只写不回显）
	rowAudioTTSModel    // 合成模型（单行档）
	rowAudioVoice       // 音色（预置名 / 克隆样本路径）
	rowAudioDesign      // 音色描述（音色设计模型）
	rowAudioStyle       // 风格指令
	rowAudioTags        // 风格标签
	rowAudioPreview     // 试听按钮 + 行内反馈
	rowAudioVAD         // 按说话分段开关（D295）
	rowAudioNote        // 说明（重启生效 / 各字段适用模型）
	// D200：联网页（搜索 / 抓取提供商 + 本地抓取参数）。
	rowWebSearchItem  // 搜索提供商一项（field = webSearch 下标）
	rowWebSearchAdd   // 「＋ 添加搜索提供商」
	rowWebSearchCount // 缺省条数
	rowWebFetchItem   // 抓取提供商一项（field = webFetch 下标）
	rowWebFetchAdd    // 「＋ 添加抓取提供商」
	rowWebFetchChars  // 单次回填正文上限
	rowWebProxy       // 本地抓取代理
	rowWebUA          // 本地抓取 UA
	rowWebRobots      // 遵守 robots.txt
	rowWebPrivate     // 允许私网/回环目标（调试）
	rowWebTimeout     // 本地抓取超时
	rowWebNote        // 说明（降级顺序 / 重启生效 / 密钥形态）
	// 关于页：版本、运行环境、项目主页与版权，只展示不写配置（D208）。
	rowAboutHero      // 图标 + 名字 + 一句话（不落卡）
	rowAboutVersion   // 构建版本
	rowAboutUpdate    // 版本检查（结果 + 检查按钮）
	rowAboutAuto      // 一键更新开关（勾选 = 允许替换程序本体）
	rowAboutInstall   // 下载并安装 + 结果
	rowAboutBlocked   // 一键更新不可用的原因（带内嵌插件 / 开发构建；不落卡）
	rowAboutPlugins   // 内嵌插件警告（只在带插件的构建里出现）
	rowAboutRuntime   // 运行环境（平台 · Go 版本）
	rowAboutProject   // 项目主页（链接全文 + 打开 / 复制链接）
	rowAboutCopyright // 版权
	rowAboutLicense   // 许可证
	rowAboutNote      // 说明（隐私规则 / 图标与产品名归属；不落卡）
	rowAboutStatus    // 打开 / 复制反馈（不落卡）
	// 日志页：按天切分的运行日志文件与查看动作（v0.9.0）。
	rowLogNote     // 说明（日志在哪、保留多久；不落卡）
	rowLogEmpty    // 还没有日志文件 / 未接线（不落卡）
	rowLogFile     // 一份日志文件（点一行看末尾）
	rowLogAction   // 页级动作（刷新 / 打开目录；不落卡）
	rowLogStatus   // 查看与打开目录的反馈（不落卡）
	rowLogDiagNote // 诊断与审计区的说明（不落卡）
	rowLogDiag     // 诊断与审计按钮组（两行四列；不落卡）
	// 存储页：附件库占用、按会话排行、明细与人工清理。
	rowStorageTotal     // 附件总占用（含无引用）
	rowStorageOrphan    // 其中没有任何引用的部分（清理能释放的就是这块）
	rowStorageHeld      // 无引用但写入不到一小时、本次不动的那部分（不落卡）
	rowStorageNote      // 说明（清理边界与宽限；不落卡）
	rowStorageEmpty     // 空态 / 未接线 / 扫描中（不落卡）
	rowStorageSession   // 按会话排行的一行（field = Sessions 下标）
	rowStorageEntry     // 明细的一行（field = Entries 下标）
	rowStorageTruncated // 明细被截断的说明（不落卡）
	rowStorageAction    // 页级动作：重新扫描 / 清理（不落卡）
	rowStorageConfirm   // 二次确认块（删除不可逆；不落卡）
	rowStorageStatus    // 扫描与清理的反馈（不落卡）
	// 工具页三件（v1.0.0）：呈现模式选择行、内置工具分类折叠、模型辅助决策表单。
	rowToolsMode       // 呈现模式（选择器：native / ptc；保存后重启生效）
	rowBuiltinGroup    // 内置工具分组头（name = 组 key；点击展开/收起；text = 组名）
	rowDecideNote      // decide 分组说明（实验、未配全不生效；text 忽略）
	rowDecideMode      // decide 模式（选择器：off / shadow / on）
	rowDecideBase      // decide 接口地址
	rowDecideKey       // decide API 密钥（只写不回显）
	rowDecideModel     // decide 模型名
	rowDecideTimeout   // decide 判定超时 ms（空 = 不改）
	rowDecideWarmup    // decide 启动预热开关
	rowDecideTaskChars // decide 任务摘要截断（空 = 不改）
	rowDecideRisk      // decide 放行 risk 上界（空 = 不改）
	rowDecideHuman     // decide 放行 needs_human 上界（空 = 不改）
	rowDecideDeny      // decide「明显该拒」开关
	rowDecideDenyAbove // decide 拒绝 needs_human 下界（空 = 不改）
	// 插件页（D347）：清单由宿主给、字段由插件声明（见 settings_page_plugins.go）。
	rowPlugNote      // 页级说明（说明本页规则；text 忽略）
	rowPlugActions   // 插件目录动作（重新扫描 / 打开目录；不落卡）
	rowPlugListHead  // 清单分区标题（text 忽略）
	rowPlugListEmpty // 清单为空（text 忽略）
	rowPlugItem      // 一个插件（field = 清单下标；开关 + 独立页入口）
	rowPlugBack      // 独立页的返回条（text = 插件名）
	rowPlugEmpty     // 没有插件贡献参数（text 忽略）
	rowPlugGroup     // 分区标题（text = 插件声明的标题；prov = 分区下标）
	rowPlugDesc      // 分区说明（text = 插件文案）
	rowPlugRow       // 一行参数（field = 平铺行下标）
	rowPlugSave      // 分区保存按钮（prov = 分区下标）
	rowPlugStatus    // 保存反馈状态行
	// 记忆页（D372）：来源选择器与状态说明。候选随已启用的记忆插件变化，行计划每帧现算。
	rowMemSource // 来源分段（关闭 / 内置 / 各记忆插件）
	rowMemFiles  // 记忆文件打开入口（全局 / 本会话，经 /memory 命令通道）
	rowMemNote   // 状态与说明（回退提示 / 关闭后模型面与编辑器各自的去留）
	// 本会话页（CFGSC）：七项会话级设置——每项「留空 / 首项」= 跟随默认，点一下当场生效。
	rowSessNote       // 页级说明（改的是本会话；改默认值去哪几页）
	rowSessModel      // 模型（编辑档 + 选 + 应用）
	rowSessThink      // 原生思考（三态分段）
	rowSessEffort     // 推理档位（分段）
	rowSessPerm       // 权限等级（分段，受部署上限约束）
	rowSessUnatt      // 无人值守（三态分段）
	rowSessCeiling    // 部署上限说明（不落卡；不设上限则整行不出现）
	rowSessBudget     // 上下文上限（编辑档 + 应用；只能收紧）
	rowSessCompact    // 压缩阈值（编辑档 + 应用）
	rowSessCompactNow // 立即压缩上下文（行内二次确认，经 /compact 命令通道）
	rowSessStatus     // 改动反馈（不落卡；空则不出现）
	rowSessPreset     // 提示词预设绑定（编辑档 + 应用；经 /preset 命令切换）
	// 预设页（PRESET）：预设表、新建/编辑表单、从当前会话存为预设与反馈。
	rowPresetNote
	rowPresetItem
	rowPresetForm
	rowPresetNew
	rowPresetSaveNote
	rowPresetSaveRow
	rowPresetStatus
	// 备份页（BACKUP）：目标清单/编辑表单、状态、快照与恢复向导。
	rowBackupNote
	rowBackupTarget
	rowBackupForm
	rowBackupSnapshots
	rowBackupRestore
	rowBackupStatus
	// 补齐的部署级配置：花费预算（模型页）、桌面操作（工具页）、版本检查（关于页）、
	// 两个常驻注入开关（对话页）、外部代理限额（外部代理页）。
	rowBudgetCurrency
	rowBudgetDaily
	rowBudgetSession
	rowBudgetSoft
	rowBudgetNote
	rowComputerOn
	rowUpdEnabled
	rowUpdRepo
	rowCtxSignals
	rowCtxPlugPrompt
	rowDlgTimeout
	rowDlgConc
	rowDlgTotal
	rowDlgOutside
	rowDlgTerminal
	rowDlgAsk
	rowDlgLimitsNote
	// 自动化页：tasks.* / signals.* 配置行 + 主动任务卡片（卡片/详情/操作按任务分卡组）
	// + 信号流水只读列表。
	rowAutoTasksNote
	rowAutoNotify
	rowAutoAutoBg
	rowAutoMaxConc
	rowAutoHead
	rowAutoEmpty
	rowAutoCard
	rowAutoDetail
	rowAutoActions
	rowAutoStatus
	rowSigNote
	rowSigGlobal
	rowSigMode
	rowSigTopics
	rowSigQuotaHour
	rowSigQuotaDay
	rowSigBudgetDay
	rowSigRefresh
	rowSigStatus
	rowSigEmpty
	rowSigDead
	rowSigRecord
	// 关于页「远程连接」区（仅界面端角色）：状态、动作、更换服务器内联编辑与反馈。
	rowConnInfo
	rowConnActions
	rowConnURL
	rowConnName
	rowConnToken
	rowConnEditBtns
	rowConnStatus
)

// provModelCandMax 候选 chip 的上限（D153；欢迎窗「获取模型」仍用 provModelCandMax）：服务端可能列出
// 几百个模型，全部铺开会把引导页推成一面墙。设置窗的模型列表已改成「全量装进表 + 分页」，
// 不再受这个上限约束（D181）。
const (
	provModelCandMax = 12 // 欢迎窗单次「获取模型」铺成候选 chip 的上限
	relModelAutoFill = 8  // 欢迎窗自动填入模型名行的上限
)

// provModelPageSize 设置窗「模型列表」每页行数（D181）：服务端清单可能有几百个，
// 一屏全铺既找不到东西也拖慢排版——按页切，页内仍然只有可见的那些行在排版。
const provModelPageSize = 8

// rowDesc 一行的类型与定位。
type rowDesc struct {
	kind  rowKind
	text  string // rowSection / rowTitle / rowProvHead 的文案
	name  string // 行级键（rowBuiltinGroup 的组 key 等；不随语言变）
	prov  int    // provider 行：provider 下标
	field int    // rowProvKey/rowProvModel：密钥/模型行下标
}

// sec 分组小标题行。
func sec(text string) rowDesc { return rowDesc{kind: rowSection, text: text} }

// pageRows 本页行计划（每帧现算：providers / 密钥条目数在增删后即变）。首行恒为页标题
// （页名 = 注册表 Key），其余由该页模块给（D162）。
func (f *settingsForm) pageRows(page int) []rowDesc {
	head := rowDesc{kind: rowTitle, text: pageName(page)}
	return append([]rowDesc{head}, settingsPages[page].Rows(f)...)
}

// navColumnDp 左侧导航栏宽度（dp，经 gtx.Dp 消费）；navItemDpH 单个导航项的**最小**高度
// （页名折行时按文字自然高长高，见 navItem）。
const (
	navColumnDp unit.Dp = 140
	navItemDpH  unit.Dp = 36
)
