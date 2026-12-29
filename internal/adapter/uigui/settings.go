package uigui

// 设置窗（§15.7/D60 核心档 + §15.4/D61 主题档）：跨层契约类型（快照 / 补丁 / 管理者接口）、
// 枚举档与页常量。表单状态与两段构造见 settings_form.go，provider 编辑组见
// settings_provider_form.go，行计划与渲染见 settings_rows.go，保存流见 settings_actions.go。
// 并发规则（§15.7）：表单状态仅次窗事件循环 goroutine 读写、不跨窗共享；持久化经
// ApplySettings 单一写回调（装配根实现），内核命令经 inCh 排队到主循环与键入同路径串行执行。

import (
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// 枚举档的**键值**（config 里的原文，不随语言变）与两列同形的档位（两种语言下写法
// 一样，不必取词）。带人话展示名的那几档见下方各函数。

// permLevelCount 权限档的档数（D282 档位列表的控件数组长度；与 permLevels 同源，
// 由 TestPermLevelCount 锁住）。
const permLevelCount = 5

var (
	// permLevels 权限档（§9/D22，与 domain/perm.Levels 同序：最严在前）：规范值本身就是展示名。
	permLevels = []string{"always-ask", "read-only", "strict", "permissive", "full-access"}
	// permMaxValues 部署级权限上限（PERM）：首项 "" = 不设上限，其余同权限档。
	permMaxValues = []string{"", "always-ask", "read-only", "strict", "permissive", "full-access"}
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
	// kindLevels 协议档（D173）：展示名短（chat/responses/anthropic），键值为
	// config 里的 kind 原文；空 = openai-chat（读侧归一）。展示名是协议短名，两种语言
	// 下同形，故与键值同为包级档位。
	kindLevels = []string{"chat", "responses", "anthropic"}
	kindValues = []string{"openai-chat", "openai-responses", "anthropic"}
	// capNames 模型能力位三勾选的键名：顺序与 port.CapNames 一致。
	capNames = []string{port.CapTools, port.CapReasoning, port.CapVision}
)

// 下面几个展示名档**必须是函数**：语言在 main 里才定，包级变量初始化时 i18n 还没选
// 语言，存下来的就永远是本机 locale 那套（与 pageName 同一坑，见 settings_page.go）。
// 键值档一个都不动——下标对应关系是契约。

// permMaxLevels 权限上限的展示名（PERM）：首项「不设上限」，其余与 permLevels 同形。
func permMaxLevels() []string {
	return append([]string{i18n.T("ui.page.general.perm_max_none")}, permLevels...)
}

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

// themePresetLevels 配色预设展示名（§15.4/THEME），与 port.ThemePresetValues 同序。
func themePresetLevels() []string {
	return []string{
		i18n.T("ui.settings.level.theme_preset.aqua"),
		i18n.T("ui.settings.level.theme_preset.amber"),
		i18n.T("ui.settings.level.theme_preset.forest"),
		i18n.T("ui.settings.level.theme_preset.plum"),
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

// capLabels 模型能力位三勾选的展示名：顺序与 capNames 一致。
func capLabels() []string {
	return []string{
		i18n.T("ui.settings.level.cap.tools"),
		i18n.T("ui.settings.level.cap.reasoning"),
		i18n.T("ui.settings.level.cap.vision"),
	}
}

// 设置窗页（D142）：内容分页呈现（左侧 140dp 导航栏 + 右页内容 + 全局底栏）。
// 页序即导航序 = settingsPages 注册序（D162）；页名集与页序为契约（测试锁定）。
// 这里的常量只是**可读的页索引**——加页时必须在 settingsPages 追加一页，并在此加对应常量；
// pageConstCount 与注册表长度的等式由测试锁住，两处漏一处就响亮失败。
const (
	pageGeneral    = iota // 常规：Profile 区 / 欢迎引导 / 权限等级 / 外观与呼出 / 输出
	pageSession           // 本会话：七项会话级设置（CFGSC）——立即生效、只影响本会话
	pageModel             // 模型：当前模型名 / 原生思考与推理档位 / 降级链（D176 规则一）
	pageProviders         // 模型服务：provider 编辑区（协议 / 端点 / 密钥池 / 模型能力表；D176）
	pageSecrets           // 密钥库：已存名字 + 尾 4 位掩码 / 新增覆盖 / 行内二次确认删除（D161）
	pageChat              // 对话：限额
	pageMemory            // 记忆：注入来源选择器（D372）
	pagePrompt            // 系统提示词：人格模块树 / 有序引用 / 内置只读模块 / 组合预览（D145 独立成页）
	pagePresets           // 提示词预设：预设表 / 新建编辑 / 删除回落 / 从当前会话存为预设（PRESET）
	pageTools             // 工具与 MCP：内置工具启停 + MCP 与插件管理（D143 起升级为可交互管理面）
	pagePlugins           // 插件：插件自己声明的参数（D347；字段不由内核定义）
	pageDelegates         // 外部代理：清单 / 可用性 / 缺省 / 命令行编辑（D270）
	pageAutomation        // 自动化：后台任务开关 / 主动任务列表与操作 / 信号配置与流水
	pageSkills            // 技能：已装清单 + 四种导入入口 + 更新/卸载 + 额外目录（D202/D203）
	pageCharacters        // 角色：角色卡清单 + 头像 + 导入/删除/开始对话（§5.17）
	pageWeb               // 联网：搜索与抓取提供商、本地抓取参数（D200）
	pageAudio             // 语音：识别 / 合成服务、音色与风格、试听（D179）
	pageAdv               // 高级：config.json 原文
	pageLogs              // 日志：运行日志文件列表 + 末尾查看 + 打开目录（v0.9.0）
	pageStorage           // 存储：附件库占用 / 按会话排行 / 人工清理无引用文件
	pageBackup            // 备份：目标编辑 / 状态与快照 / 恢复向导（BACKUP）
	pageAbout             // 关于：图标 / 名字与一句话 / 构建版本 / 运行环境 / 项目主页 / 版权与许可
	// pageConstCount 页常量个数（编译期锚；见上方说明）。
	pageConstCount
)
