// Package uigui Gio 悬浮球 GUI 前端（D43，壳内规格见 docs/design/gui-design.md §15，M5）：与 repl/tui 同权实现
// uiFrontend 六面（port.Presenter + Prompter + Confirmer + Say/Prompt/SetInterrupt/
// Close），装配根按 ui.kind=gui 换壳——薄壳零业务逻辑，D28 输出器装饰器自动继承。
//
// 并发模型（§15.5，照抄 uitui 修复后的规则，不重踩竞态）：
//   - 渲染状态机 model 由事件循环 goroutine 独占；Gio 窗口模式在 Window.Event
//     泵内排空 inbox（runWindow），headless（无窗口测试）经 runHeadless 排空，
//     两者共用 apply。
//   - Emit/Say/Confirm 从装配根 goroutine 投递 inbox，随后 Window.Invalidate
//     唤醒帧循环（Gio 文档：Invalidate is safe for concurrent use）。
//   - Next/Confirm 对调用方呈阻塞语义（channel 桥接）；EOF 与排队输入的优先级
//     结构与 uitui 一致：先取尽排队输入再判 EOF。
//   - 修改性原生调用（Win32 等）一律经窗口线程投递（§15.6 铁律 1；投递槽在平台实现内）。
//
// 平台边界（D111）：平台能力全部收在 `internal/adapter/uigui/platform`（纯 Go、不依赖
// gio；Windows 实测实现 + 非 Windows 降级实现），本包只经消费方接口 `u.plat` 触达，向平台
// 回传只经 `platform.Host` 的动作枚举。从 Gio 事件里提取原生句柄的一步留在本包
// （view_windows.go / view_other.go），平台自身不 import gio。窗口循环不调 app.Main——
// Windows 的 osMain 仅 select{}（Gio 自建窗口线程），库内调用会卡死装配根。
package uigui

// 本文件只留类型与壳的骨架（Status/Options/UI 与缩放、窗口尺寸的旋钮）；
// port 六面的实现见 gui_port.go，消息与分派见 gui_msg.go，无窗口循环见 gui_headless.go。

import (
	"context"
	"image"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gioui.org/app"
	"gioui.org/gesture"
	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/Tonyjh07/Aquarius/internal/adapter/inhistory"
	"github.com/Tonyjh07/Aquarius/internal/adapter/uicommon"
	"github.com/Tonyjh07/Aquarius/internal/adapter/uigui/platform"
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// inputCap 输入缓冲容量：打字/外部输入快于装配根消费时暂存（同 uitui 规则）。
const inputCap = 256

// inboxCap 事件收件箱容量：流式 delta 高频投递，消费侧每事件全量排空；
// 满时 Emit 呈背压阻塞（事件循环恒在推进，不会死锁）。
const inboxCap = 1024

var (
	_ port.Presenter = (*UI)(nil)
	_ port.Prompter  = (*UI)(nil)
	_ port.Confirmer = (*UI)(nil)
	_ port.Asker     = (*UI)(nil)
)

// Options 装配选项（装配根注入）。
type Options struct {
	// Perms 权限档热切换（D331）：确认卡选档与菜单改档直接走这里，不等命令通道
	// （主循环在轮内不读输入，投 /permission 要等本轮结束才执行）。nil = 走命令通道。
	Perms LevelSwitcher
	// Modes 工作档位切换（MODE-2）：输入栏 chip 的选档走这里，同 Perms 的理由。
	// nil = 走命令通道。
	Modes ModeSwitcher
	// Efforts 推理档位切换（MODE-2）：面板里的刻度条走这里，同 Perms 的理由——
	// /effort 要等轮末，运行中改档会显得「点了不管用」。nil = 走命令通道。
	Efforts EffortSwitcher
	// Status 状态栏数据源；nil = 底栏只显示"思考中/生成中"。
	Status func() Status
	// Activity 会话活动投影数据源（MA3c）：返回焦点会话、各槽运行中、单调完成计数与
	// 每会话挂起确认数。实现方须线程安全；界面按固定间隔轮询，值变化才进事件循环。
	// nil = 不启动三态状态机（无窗口测试与旧路径）。
	Activity func() ActivitySnapshot
	// Log 运行日志出口（D288）：托盘、快捷键、图标、首帧上屏这些界面外的诊断走这里，
	// 不再直写 stdout。nil = 不记（headless 测试与未注入的旧路径）。
	Log port.Log
	// StartupMark 启动耗时打点（startup.go）：窗口**首次揭示**时调一次。首帧是「用户真正能用的时刻」，
	// 含窗口创建、字体测量与 GPU 首提交——装配根算不到这一段，只能由界面回填。nil = 不记。
	StartupMark func(string)
	// Views 插件面板供给面（D346）：`/plugin view` 打开次窗后由本窗拉帧。nil = 面板窗
	// 打开也只会显示「没有内容」。
	Views port.PluginViews
	// PluginSettings 插件设置供给面（D347）：设置窗「插件」页的分区表与提交回调。
	// nil = 该页只显示一行说明（没有插件贡献设置）。
	PluginSettings port.PluginSettings
	// PluginAdmin 插件清单与启停（D347）：插件页上半部的开关。nil = 只渲染参数、
	// 不列清单（没有开关入口）。
	PluginAdmin PluginAdmin
	// PosFile 窗口位置记忆文件（§15.1）；空 = 不记忆。
	PosFile string
	// Interrupt 初始中断行为（装配根一般经 SetInterrupt 每轮注入，留 nil 即可）。
	Interrupt func()
	// Placeholder 输入框占位文字（D279/§7.8）：用户自定义的那行灰字，**不翻译**；空 = 用
	// 内置文案（`ui.input.placeholder`，随界面语言）。热改走 SetPlaceholder。
	Placeholder string
	// Hotkey GUI 全局呼出快捷键（§15.1，如 "Alt+A"）；空 = 默认 Alt+A。
	Hotkey string
	// Pending 待发清单（D272）：生成中键入的消息停在这里，由内核在两个取用边界拿走；
	// nil = 没有清单（老行为：全部经输入通道，等本轮结束）。实现方须线程安全——
	// 界面在自己的事件循环 goroutine 里直接读写该清单。
	Pending func() port.Pending
	// Keys 输入栏三键（§5.19）：发送 / 引导 / 换行。零值 = 缺省 Enter / Shift+Enter /
	// Ctrl+Enter（三键互不相同由配置面保证；这里再兜一次缺省）。
	Keys uicommon.KeyBindings
	// History 输入历史的磁盘存储（与 TUI 共用同一份文件）：启动时载入，提交时追加。
	// nil = 只在内存（headless 测试与未注入的路径）。
	History *inhistory.Store
	// Drafts 输入草稿的落盘面（DRAFT/D397）：按会话保存输入框原文，重启后恢复、发送
	// 即清。nil = 不落草稿（headless 测试与未注入的路径）。
	Drafts port.DraftStore
	// Theme 主题档（§15.4/D61）：system | light | dark；空 = system（跟随系统）。
	Theme string
	// ThemePreset 配色预设（§15.4/THEME）：aqua | amber | forest | plum；空/未知 = aqua。
	ThemePreset string
	// Scale 元素缩放倍率（D90/§15.8）：默认 1.0，夹 [0.75,2.5]，越界回落 1.0；设置窗热更。
	Scale float64
	// FontSize 正文字号 sp（D90/§15.8）：默认 15，夹 [10,28]；最终字号 = FontSize × Scale。
	FontSize float64
	// WindowWidth/WindowHeight 主窗像素尺寸（D90/§15.8）：0 = 缺省 app.Size(unit.Dp(608/460))
	// 现行为；配置后按字面 px 建窗（挂接点 SetWindowPos 实现）。热改走 SetWindowSize，
	// 不回写本字段——config 是事实源。
	WindowWidth  int
	WindowHeight int
	// Settings 设置窗核心档快照数据源（开窗现取；同 Status 线程安全规则）；
	// nil = 设置窗空表单。
	Settings func() SettingsSnapshot
	// Session 本会话设置的读写面（CFGSC）：设置窗「本会话」页的数据面与提交。名字与
	// 上面那颗 Settings 只差一个词，但两者管的不是一层——Settings 是部署（写 config、
	// 重启生效），Session 是本会话（立即生效、不写 config）。nil = 该页只画一行说明。
	Session SessionSettingsAdmin
	// Presets 提示词预设管理面（PRESET）：设置窗「预设」页的预设表与删除动作。
	// nil = 该页只读占位。
	Presets PresetsAdmin
	// Backup 异机备份管理面（BACKUP）：设置窗「备份」页的目标编辑、状态、快照与恢复向导。
	// nil = 该页只读占位。
	Backup BackupManager
	// ApplySettings 设置窗单一写回调（§15.7 装配根实现）：持久化核心档文本键并
	// 返回待执行内核命令（diff 运行态；设置窗经 inCh 与键入同路径串行执行）；
	// nil = 设置窗只读占位。
	ApplySettings func(SettingsPatch) ([]port.Command, error)
	// Tree 会话树只读视图（D80/§7.5）：分叉条（D81）每帧无锁读快照，取
	// 「同级集合 + 自身下标」；nil = 不渲染分叉条。实现方须线程安全（UI 事件循环 goroutine 调用）。
	Tree port.TreeView
	// Commands 命令清单只读数据面（D103）：补全浮层数据源，与 /help 同源
	// （port.CommandCatalog 反向端口，实现方 app.Session）；nil = 无补全。
	// 实现方须线程安全（UI 事件循环 goroutine 调用）。
	Commands port.CommandCatalog
	// ModelCands 模型候选只读数据面（D383）：补全浮层 `/model` 的参数位与设置窗的
	// 「选」共用这一份按 provider 分组的清单。nil = 没有候选（补全只给提示行，
	// 设置窗的「选」按钮不出现）。
	// 实现方须线程安全（主窗与设置窗两个 goroutine 都会调）。
	ModelCands port.ModelCandidateSource
	// Lister 会话列表只读数据面（D120⑥，左栏）：会话历史窗左栏数据源
	// （port.SessionLister 反向端口，实现方 app.Session）；nil = 左栏空列表。
	// 实现方须线程安全（历史窗 goroutine 调用——快照读，无锁）。
	Lister port.SessionLister
	// Search 跨会话搜索只读数据面（P4-4）：历史窗左栏按正文搜旧回答。与 Lister 相反，
	// 它会读盘——本窗把它放进后台 goroutine，结果经互斥槽回投（帧循环绝不直接调）。
	// nil = 搜索框只做标题过滤（老行为）。
	Search port.SessionSearcher
	// Trash 回收站只读数据面（TRASHUI）：历史窗左栏的回收站视图列出可恢复的会话。
	// 与 Lister 同款快照读（无锁、不读盘）；nil = 不显示回收站入口（本存储未接入回收站）。
	Trash port.TrashLister
	// Usage 用量统计只读数据面（USAGEUI）：历史窗右栏的用量视图（本会话 / 本月累计 /
	// 按 provider 分项）。与 Search 同类——它会逐会话读盘，本窗把它放进后台 goroutine，
	// 结果按序号认领（帧循环绝不直接调）。nil = 不显示用量入口。
	Usage port.UsageReader
	// Jobs 后台任务面板数据面（JOBUI）：任务表只读 + 日志尾 + 停止 + 变更订阅。
	// nil = 状态行不出现任务入口（本构建没有任务管理器）。
	Jobs JobsPanel
	// DelegateRuns 委派面板数据面（JOBUI）：在跑与最近收尾的转交 + 停止 + 变更订阅。
	// nil = 面板只列后台任务（没有配外部代理时不注册 delegate 工具，这里也留空）。
	DelegateRuns DelegatePanel
	// Indexer 归档清单只读面（D249）：导入一个多会话归档时先取清单，弹勾选面板让用户
	// 决定导哪几个。nil = 不弹面板，选完文件直接投 /import（单会话规则）。
	// 只有适配器解容器（铁律 5）：界面拿的是「序号 + 标题 + 条数」，不碰 ZIP。
	Indexer port.ExchangeIndexer
	// Profiles profile 管理面（D110③/修订④）：设置窗 profile 区数据面与三动作
	//（新建/复制/切换，重启生效）；nil = 不渲染 profile 区。
	Profiles ProfilesManager
	// ProviderMgr provider 列表管理面（D110②/③）：设置窗 provider 编辑区数据面 +
	// 全量应用 + 连通性测试（重启生效）；nil = 不渲染编辑区。
	ProviderMgr ProviderManager
	// Welcome 欢迎 / 首次运行引导数据面（D141/§15.7）：winWelcome 次窗（设置窗入口 +
	// 首跑/标记缺失时自动开一次）；nil = 窗内为只读占位提示。
	Welcome WelcomeManager
	// Tools 工具与 MCP 管理面（D143）：设置窗「工具与 MCP」页数据面 + 异步动作
	// （内置启停热生效 / 插件启停 / 授权撤销与预授权 / 信任撤销 / 日志）；nil = 该页只读占位。
	Tools ToolsAdmin
	// Memory 记忆来源选择面（D372）：设置窗「记忆」页的现状与切换；nil = 该页只读说明。
	Memory MemoryAdmin
	// MCP MCP server 声明的管理面（v1.2.0）：设置窗「工具与 MCP」页的新增 / 编辑 / 删除 /
	// 连通测试；nil = 该区只读（只列当前盘上的声明）。
	MCP MCPAdmin
	// Delegates 外部代理管理面（D270）：设置窗「外部代理」页数据面 + 三个写 config 的动作
	// （命令行 / 启停 / 缺省，均重启生效）；nil = 该页只读占位。
	Delegates DelegateAdmin
	// Tasks 主动任务（AUTO）管理面：设置窗「自动化」页的任务列表与操作（试跑 / 运行 /
	// 暂停 / 恢复 / 停止 / 日志 / 重载 / 新建模板 / 目录）；nil = 该区只读占位。
	Tasks TaskAdmin
	// Signals 信号流水只读管理面：设置窗「自动化」页的最近流水与死信；nil = 只读占位。
	Signals SignalAdmin
	// Connection 远程界面端连接管理面：设置窗「关于」页的远程连接区（状态 / 断开与重连 /
	// 更换服务器）。仅界面端角色注入；nil = 不显示这一节。
	Connection ConnectionAdmin
	// Secrets 密钥库管理面（D161）：设置窗「密钥库」页数据面 + 同步动作
	// （列出 / 新增覆盖 / 删除任意名字；本地小文件 IO，不走工具页那套异步通道）；
	// nil = 该页只读占位。
	Secrets SecretsAdmin
	// DataDir 数据目录删除入口（常规页存储区末行，settings_datadir.go）：装配根标记
	// 「退出时删整个数据根」，真删除在进程退出前。nil = 按钮禁用。
	DataDir DataDirAdmin
	// Skills 技能管理面（D202/D203）：设置窗「技能」页数据面 + 异步动作（安装/更新/
	// 卸载/重扫/技能目录增删）；nil = 该页只读占位。
	Skills SkillsAdmin
	// Characters 角色卡清单只读快照（§5.17）：设置窗「角色」页数据面。导入 / 删除 /
	// 开始对话不在此面——本页动作一律经 `/character` 命令通道（回执进主窗转写区）。
	// 逐帧问：装配根实现可自行节流读盘；nil = 该页只读占位。
	Characters func() CharactersSnapshot
	// PreviewPrompts 人格组合预览（D144，装配根实现）：按设置窗当前（未保存）模块树 +
	// 引用展开最终 system 文本（纯计算，与新建会话同规则；不写入磁盘、不阻断）。nil = 无预览行。
	PreviewPrompts func(nodes []PromptModuleView, persona []string, legacy string) string
	// ApplyPromptTemplate 人格模板写回（D154，装配根实现）：只改 config 的 system_prompt +
	// prompts 两键——历史窗遮罩「默认模板」页签保存走这条路，避免全量设置 patch 盖掉同时
	// 开着的设置窗刚改的其它字段。nil = 模板页签只读。
	ApplyPromptTemplate func(p PromptTemplatePatch) error
	// Voice 语音输入（D179）：录一段 → 转写 → 返回文本（不提交，由界面回填输入框）；
	// 阻塞调用，UI 在后台 goroutine 跑、经 inbox 回投。nil = 语音不可用（右钮保持发送）。
	Voice func(ctx context.Context) (string, error)
	// PreviewVoice 设置窗「语音」页试听（D179）：用表单草稿的音色/风格合成一句并播放。
	// 阻塞调用，设置窗在后台 goroutine 跑。nil = 试听不可用。
	PreviewVoice func(req port.SpeechRequest) error
	// Blobs 附件库（D187）：Ctrl+V 贴图把 PNG 字节直接入库，暂存为已入库附件项
	// （提交时不再回读文件系统）。nil = 粘贴图片不可用，其余附件入口照常。
	Blobs port.AttachmentStore
	// Storage 附件库的占用与清理面（设置窗「存储」页）：全量引用扫描 + 人工清理
	// 无引用文件。nil = 本页只读占位。
	Storage port.AttachmentAdmin
	// Version 构建版本号（装配根注入 `-ldflags -X main.version` 的那个值）：只给设置窗
	// 「关于」页展示，空 或 "dev" = 开发构建。不参与任何行为分支。
	Version string
	// Update 版本检查数据面（UPDATE）：设置窗「关于」页的「检查更新」。nil = 本页只显示
	// 版本号，不给检查入口（未接线或发布源未定）。
	Update UpdateManager
	// BuildPlugins 编译进这份二进制的 Tier-1 插件名（cmd/aquarius 的 pluginext 供给）。
	// 非空时关于页提示：更新会替换整个程序，这些插件要重新构建才能保留。
	BuildPlugins []string
	// Logs 运行日志读侧（§7.13/D305）：设置窗「日志」页的数据面。nil = 本页只读占位。
	Logs port.LogReader
}

// zoomKnobs 双缩放旋钮（D90/§15.8）：元素缩放 × 正文字号，原子槽整体换存（成对生效）。
type zoomKnobs struct {
	scale  float64
	fontSp float64
}

// 旋钮边界与缺省（D90）：字号阶梯以正文 15sp 为设计基准（§15.2 的 Sp 字面量按此解释）。
// 字号的上下界取 port.SettingsFontSizeMin/Max——设置窗表单校验用的是同一对数（见 D230），
// 两处各写一份就会漂移成「填得进去、显示不出来」。
const (
	zoomScaleMin = port.SettingsScaleMin
	zoomScaleMax = port.SettingsScaleMax
	fontSpMin    = port.SettingsFontSizeMin
	fontSpMax    = port.SettingsFontSizeMax
	fontSpBase   = 15.0
)

// clampScale 元素缩放夹取：越界/NaN 回落 1.0（NaN 与任何区间比较皆 false，须用否定式）。
func clampScale(v float64) float64 {
	if !(v >= zoomScaleMin && v <= zoomScaleMax) {
		return 1.0
	}
	return v
}

// clampFontSp 正文字号夹取：越界/NaN 回落 15。
func clampFontSp(v float64) float64 {
	if !(v >= fontSpMin && v <= fontSpMax) {
		return fontSpBase
	}
	return v
}

// clampKnobs 成对夹取（newUI 预存与 SetZoom 共用规则）。
func clampKnobs(scale, fontSp float64) zoomKnobs {
	return zoomKnobs{scale: clampScale(scale), fontSp: clampFontSp(fontSp)}
}

// UI GUI 前端句柄（装配根按 uiFrontend 使用）。
type UI struct {
	opts Options
	// plat 平台实现（D111）：所有平台能力经该实现触达——Windows 实测实现 / 非 Windows
	// 降级实现；构造后只读（测试可在 newUI 后替换为假实现）。headless（window=false）
	// 同样持有一个真实现（未起外壳线程，方法多为 no-op/中性回落）。
	plat platformAPI
	// hotkeyCfg 快捷键配置原子槽（设置窗保存热更新；托盘线程注册读，newUI 预存
	// opts.Hotkey——u.opts 本身只读不改，防跨线程裸写）。
	hotkeyCfg atomic.Value

	// placeholder 输入框占位文字原子槽（D279/§7.8，同 hotkeyCfg 规则）：设置窗保存后
	// SetPlaceholder 热更，输入栏每帧读——下一帧就换字，不用重启（与 ui.lang 正相反）。
	placeholder atomic.Value

	// zoom 双缩放旋钮原子槽（D90/§15.8，同 hotkeyCfg 规则）：设置窗 SetZoom 热更，
	// 帧循环每帧读（zoomedMetric 咽喉点）；Load 失败（未预存）= 缺省 1.0/15。
	zoom atomic.Value

	// 桥接通道（装配根 goroutine ↔ 事件循环 goroutine）。
	inbox chan uiMsg
	inCh  chan port.UserInput
	// deferred 确认等待期间从输入通道取到、但不是应答的输入（命令、附件、唤醒）。
	// 确认态只吃 y/N，命令不能当拒绝也不能丢：先存这里，Next 取输入时优先取出
	// （顺序与入队一致），本轮结束后照常执行。
	deferredMu sync.Mutex
	deferred   []port.UserInput
	wakeCh     chan struct{} // 空闲唤醒（D167）：容量 1，多次后台完成合并成一次
	eofCh      chan struct{} // 关闭 = 输入流结束（广播：Next/Confirm 同时唤醒，天然粘滞）
	eofOnce    sync.Once
	eofErr     error         // 写于 close 之前；close 提供 happens-before，读者安全
	done       chan struct{} // 事件循环退出（close）

	interrupt  atomic.Pointer[func()]
	generating atomic.Bool // 生成中（SetInterrupt 非空 = 一轮 Turn 进行中；驱动停止键）
	// pendingFn 待发清单数据源（opts.Pending 原样保存；nil = 无清单，生成中的键入
	// 照旧经输入通道排队）。
	pendingFn func() port.Pending
	// keys 输入栏三键（opts.Keys，零值补缺省；构造后只读）。
	keys uicommon.KeyBindings
	// pendCtl 待发条每条的点击态（按条目 ID 缓存；仅事件循环 goroutine 读写）。
	pendCtl map[string]*pendingCtl
	// pendHot 本帧待发条各动作的热区（窗口坐标，随帧复位）。
	pendHot []pendHot
	// steerCtl 引导气泡上「↓ 回队列 / × 丢弃」的点击态（按条目 ID 缓存）。
	steerCtl map[string]*steerCtl
	// steerHot 本帧引导气泡的控件热区（窗口坐标，随帧复位）。
	steerHot []steerHot
	// pasting 粘贴图片进行中（D187）：一次只跑一张（连按不排队），也用于阻止重入。
	pasting atomic.Bool

	// w Gio 窗口句柄（构造后只读；headless = nil）。
	w *app.Window

	// 窗口侧状态（仅帧循环 goroutine 读写；headless 不触碰，构造成零值可用）。
	th        *material.Theme
	editor    widget.Editor
	reasonEd  widget.Editor // D86：确认态原因编辑器（拒绝原因，可留空）
	logoDrag  gesture.Drag  // logo 圆钮：拖动移窗（§15.1 把手含 logo）
	logoRight logoRight     // D72 logo 右键菜单手势（武装-抬手；仅事件循环 goroutine 读写）
	tipShown  bool          // 当帧有 tips 在显（心跳判据 D53；仅事件循环 goroutine 读写）
	sendBtn   widget.Clickable
	stopBtn   widget.Clickable
	// 语音输入（D179）：空输入时右钮 = 录音键；录音中变停止键。recording 供帧循环
	// 读（点击路径与完成回投都在事件循环 goroutine 改）。
	recording   atomic.Bool
	voiceMu     sync.Mutex
	voiceCancel context.CancelFunc
	allowBtn    widget.Clickable
	denyBtn     widget.Clickable
	elevateBtn  widget.Clickable // D282：档位钮（工具确认时布局，点开档位列表）
	persistBtn  widget.Clickable // D282：以后都允许（仅判定侧允许写策略表时布局）
	// D282 档位列表（确认态胶囊上方的浮层）：展开态与四行点击件，仅事件循环
	// goroutine 读写；行序与 permLevels 一一对应。
	levelPickOpen bool
	levelBtns     [permLevelCount]widget.Clickable
	levelRows     []image.Rectangle // 各行命中矩形（窗口系，随帧重登记）
	// MODE-2 运行旋钮：chip 常驻输入栏，点开是一块两段刻度的面板（工作模式 + 推理强度）。
	// 字段仅事件循环 goroutine 读写；每档一个 Clickable 槽（点槽 = 选该档）。
	modeBtn        widget.Clickable
	modePickOpen   bool
	modeChipLocal  image.Rectangle      // chip 在胶囊内容坐标系里的位置（pillContent 记）
	modeChipBox    image.Rectangle      // chip 在输入栏局部坐标里的位置（面板锚定用）
	modeChipWin    image.Rectangle      // chip 的窗口系矩形（悬停判定与「点在 chip 上」）
	knobCardWin    image.Rectangle      // 面板卡的窗口系矩形（点卡外判定）
	modeTrackWin   image.Rectangle      // 工作模式刻度带的窗口系矩形（测试与提示锚定）
	effortTrackWin image.Rectangle      // 推理强度刻度带的窗口系矩形
	permTrackWin   image.Rectangle      // 权限刻度带的窗口系矩形
	knobBtns       [12]widget.Clickable // 十二档槽（前三 = 工作模式，中四 = 推理强度，后五 = 权限）
	knobResetBtn   widget.Clickable     // 卡底「恢复默认」
	modeTag        struct{}             // 卡以上那片的按下登记（点卡外收起）
	// risk 危险档确认卡（MODE-3）：任何 GUI 路径进 full-access 都过它。
	risk         riskDialog
	attachBtn    widget.Clickable    // D104：附件槽（文件选择框入口，D49 灰槽实装）
	attachClear  widget.Clickable    // D186：收起态汇总 chip（点击清空全部暂存）
	attachClicks []*widget.Clickable // D186：展开态逐项 chip（按暂存序号缓存，点删该项）
	// editAttClicks D188：编辑态已有附件的 chip（按节点内附件序号缓存，点击 = 标记删除/恢复）。
	editAttClicks map[int]*widget.Clickable
	expandBtn     widget.Clickable // D106：展开槽（输入框放大切换，D49 灰槽实装）
	expanded      bool             // D106：展开态（胶囊原地增高、编辑器多行；会话级不写入磁盘）
	// 提问面板（D184，§15.2）：面板长在展开态胶囊里，字段只在事件循环 goroutine 读写。
	askEd        widget.Editor                     // 「自己输入」编辑器
	askList      layout.List                       // 中部滚动区（题干 + 选项 + 自由输入行）
	askOptClicks [askMaxOptions]widget.Clickable   // 选项行（每题按下标复用）
	askTabClicks [askMaxQuestions]widget.Clickable // 顶部进度段（点 = 跳题）
	askFreeClick widget.Clickable                  // 「自己输入」行（不占选项下标：9 项时不能撞车）
	askPrev      widget.Clickable                  // 上一步
	askNextBtn   widget.Clickable                  // 下一步 / 提交
	askIgnore    widget.Clickable                  // 忽略（放弃全部）
	askTag       struct{}                          // 面板键盘焦点标签
	askFocus     bool                              // 下一帧把焦点让给面板
	askFreeFocus bool                              // 下一帧把焦点让给「自己输入」
	askCaret     bool                              // 「自己输入」编辑器持焦点（fade pass 自绘 caret）
	// askOpen 提问面板是否打开（原子快照：事件循环写、外部只读）。m.ask 本身仅在事件循环
	// goroutine 读写，跨 goroutine 只经这个开关观察。
	askOpen atomic.Bool
	drag    gesture.Drag
	// D103/D250 补全浮层（仅事件循环 goroutine 读写）：命令相/参数相每帧重算（命令清单
	// 端口每帧拉取——动态命令随插件启停变化）；Tab 轮换期沿用 cycle 锁定的清单；
	// complRows 行矩形随帧登记（窗口系，提示行不登记）。
	complText      string          // 上一帧编辑框文本（变更 → 重置 dismissed/高亮/轮换）
	complSel       int             // 键盘高亮行下标（complList 内）
	complTop       int             // 可见窗口的首行下标（候选多于一屏时翻页用）
	complPinned    bool            // 用户用滚轮把窗口拨开后置位：改选或改字前不再追高亮
	complWheel     image.Point     // 滚轮残量（按行折算；不足一行的留到下一帧）
	complDismissed bool            // Esc 后搁置（文本变更即重开）
	complOpenNow   bool            // 本帧浮层开启
	complEsc       bool            // 本帧 Esc 已被浮层消费（updateEditor 编辑态让渡）
	complArmed     bool            // 行点击武装态（D72 规则）
	complPressPt   image.Point     // 武装按下点（窗口系）
	complList      []complItem     // 当前候选（drawCompl 呈现）
	complRows      []complRowRect  // 可填行的命中矩形（窗口系，随帧重登记）
	complTag       struct{}        // 行点击手势 tag
	cycle          complCycle      // Tab 轮换状态（readOnly 之外的唯一可变处）
	cands          modelCandState  // 模型候选缓存（D383：`/model` 参数位的数据源）
	ihist          ihist           // 输入历史（↑↓ 只在收起态单行编辑时翻）
	hwnd           platform.Handle // 主窗句柄（非 Windows 恒 0）
	// DRAFT（D397）：输入框草稿的落盘。仅事件循环 goroutine 读写。
	draftKey   conversation.ID // 当前草稿归属的会话（"" = 会话快照还没发布）
	draftSaved string          // 已落盘的原文；与编辑框不同 = 有还没落盘的改动
	draftSeen  string          // 上一帧看到的原文（分辨「刚刚改了这一下」与「一直没落盘」）
	draftDue   time.Time       // 停手到这个时刻才落盘
	draftTimer *time.Timer     // 停顿唤醒（停手后没有帧，得自己叫一帧）
	draftHold  bool            // 在非普通输入态里（编辑/确认/提问）：这段文字不是草稿
	// revealPending 启动防闪（D78）：挂接即隐藏、首帧 ULW 提交成功才揭示（激活前台）。
	// 事件循环写（onHWND/fadePresent）、托盘线程读（showMain 呼出门）→ atomic。
	revealPending atomic.Bool
	x, y          int32 // 窗口屏幕坐标（拖动跟随 + 位置记忆）
	dragging      bool
	dragWin0      point // 按下时窗口左上角（屏幕坐标，绝对跟踪修回弹，§15.6 铁律 2）
	dragCur0      point // 按下时光标位置（屏幕坐标）
	// dragBall 收起态按下点是否落在球矩形内：光环像素不吃「单击球展开」手势，
	// 命中区仍以 ballRect 为准（MA3c）。
	dragBall bool

	// D55 帧内屏幕态记账：帧中一律只置 pending，由 commitWinGeom 一拍 flush（移窗经
	// Window.Run）。D62：形裁/alpha 通道退役（随 ULW 位图同拍提交），仅剩移窗。
	// 仅帧循环 goroutine 读写；启动路径（onHWND/restoreDock）不在帧内，直接调 Win32。
	movePending bool // u.x/u.y 已变、SetWindowPos 未发
	// framePhase 帧阶段回执（**仅测试注入**，生产恒 nil）：断言 D55–D62 次序契约——
	// compose → commit → submit → present（全帧合成先行、移窗 flush 在提交前、ULW 殿后）。
	framePhase func(phase string)
	// logoMenuHook 菜单请求回执（**仅测试注入**，生产恒 nil → requestLogoMenu 投
	// 托盘线程呈现原生菜单，D72）。
	logoMenuHook func()

	// D50 停靠（§15.1 停靠隐藏）：alpha/docked/dockArm/dockAn 仅事件循环 goroutine
	// 读写；dockHint = 「docked 且停靠边」的原子镜像（0=未停靠 1=left 2=right），
	// 供托盘线程（置顶开关）跨线程读取保存。
	alpha    byte   // 当前整窗不透明度（D62：ULW SourceConstantAlpha；semiAlpha ↔ dockAlpha 动画插值）
	docked   bool   // 停靠态（滑出中/已停：球只剩窄条 + 淡化）
	dockArm  bool   // 上一帧「停在可停靠边且光标在球上」（曾悬停 = 停靠布防）
	edgeNow  string // 当帧可停靠边（evalDockFrame 写入，"" = 不可停靠；心跳判据）
	dockHint atomic.Int32
	dockAn   dockAnim      // 停靠/召回动画（进度帧分支现算，见 stepAnim）
	armTick  chan struct{} // 收起/停靠心跳（nil = 未运行；关停 = close，见 armHeartbeat）

	// 转写区手工滚动（D44：不用 widget.List——需要每行绝对矩形登记形状）。
	transcriptScroll gesture.Scroll
	scrollPx         int  // 内容滚动偏移（物理 px，0 = 顶；尾随时 = 追及位置的取整）
	followTail       bool // 尾随贴底（新内容贴输入栏；上滚即停，§15.3）
	// D333 尾随的平滑追及：scrollTarget = 本帧量高后声明的目标底（overflow），
	// scrollAn.pos = 按时间追的实际位置，推进在 stepScroll（帧里、layout 之前）。
	// scrollLagPx = 落后上限（dp 换 px，updateScroll 写）；scrollLast = 上一帧推进时刻。
	scrollTarget int
	scrollAn     scrollAnim
	scrollLast   time.Time
	scrollLagPx  int
	// D334 回底按钮「↓ 最新」：显隐淡变 + 点击件（覆盖层，不参与量高）。
	pillAn   pillAnim
	pillBtn  widget.Clickable
	contentH int // 内容总高（上一帧测得，物理 px）
	transH   int // 转写视口高（transcript 布局期写；updateSel 消费者阶段读——一帧陈旧，D102 判缘用）

	// D102 拖选贴边自动滚动：selTick = 唤帧心跳（armHeartbeat 同模式，nil = 未运行）；
	// selScrollAcc = 分数步长累加器（防整除吞步）。仅事件循环 goroutine 读写。
	selTick      chan struct{}
	selScrollAcc float64

	// D71 滚轮手势钉点：转写区滚轮真有增量 → 手势进行中（fadePresent 把光标所在
	// 帧像素 alpha 顶到 ≥1 维持分层窗命中，光标停在透明间隙滚轮不流失到下层窗）；
	// 收起/停靠/光标移位即解除恢复逐像素穿透。仅事件循环 goroutine 读写。
	wheelCap    bool
	wheelAnchor point // 手势锚点（光标屏幕坐标；位置变化 = 手势结束）

	// 行选择（D63）：selRows 按行序缓存 Selectable（get-or-create；行文本变化经
	// SetText 幂等更新并自动清选区）。拖层把手带不覆盖转写区（window.go layout），
	// 行选手势独占气泡区指针。仅事件循环 goroutine 读写。
	selRows []*widget.Selectable

	// D91 跨块拖选观察者：sel = 状态机（候选/激活/锚/焦点/指纹）；keyRects = 上帧
	// 行键几何（量期记录、paint 期译窗口系，消费者阶段读——一帧陈旧是既定规则）；
	// keyFp = 结构指纹（fnv64 流式喂自 writeKeyRects，变化即清选：流式/开合/重排）；
	// selSpansBuf = 消费者阶段预算的逐键跨度（测量闭包绘制期读取）；
	// selScratch = Regions 每键转录暂存（rowSel.paint）。仅事件循环 goroutine 读写。
	sel         selState
	keyRects    []selGeom
	keyFp       uint64
	selSpansBuf []selSpan
	selScratch  []widget.Region

	// 气泡右键（D92）：bubbleRects = paint 期逐行登记的气泡底板矩形（随帧复位，
	// 消费者阶段读上一帧——与 keyRects 同规则的一帧陈旧）；bubbleRight = 武装-原位
	// 抬手手势态（D72 logoRight 同款）；bubbleMenu = 命中后组好的菜单上下文原子槽
	// （过线程到 shell 呈现）；bubbleMenuHook = 测试注入口（headless 不投 shell）。
	// 仅事件循环 goroutine 读写（bubbleMenu 原子槽除外）。
	bubbleRects []bubbleHit
	// pressHitBI 右键按下时命中的块序（D324）：流式期间几何逐帧上移，按下时记下
	// 「按的是哪个气泡」，抬起时按块序找回目标；-1 = 按下点不在任何气泡上。
	pressHitBI int

	bubbleRight    bubbleRight
	bubbleMenu     atomic.Pointer[bubbleMenuCtx]
	bubbleMenuHook func(*bubbleMenuCtx)
	// pendingCopy 挂起的剪贴板写入（D92）：copyMsg 记账，frame 内 flushCopy 经
	// gtx.Execute 写入磁盘后清空。仅事件循环 goroutine 读写。
	pendingCopy string
	// rawView 查看原文窗内容原子槽（D99）：菜单分发处（托盘线程）Store，winRaw 次窗
	// 帧内 Load——跨线程只经原子快照，不共享可变态（§15.7 并发模型）。
	rawView atomic.Pointer[rawContent]
	// imageView 图片预览窗内容原子槽（D207）：主窗事件循环（点击格子的那一刻）Store，
	// winImage 次窗帧内 Load——同 rawView 规则，跨线程只经原子快照；窗单实例，
	// 已开 = 聚焦 + 原地换图。
	imageView atomic.Pointer[imageContent]
	// nodeAction 图侧菜单动作槽（D132）：shell 线程菜单分发 Store，历史窗帧首 Swap
	// 排空——复制 ID 要在 Gio 帧内落剪贴板、开遮罩/开小卡要碰图状态与帧内文本，都不能在分发处直连。
	nodeAction atomic.Pointer[nodeAction]

	// 分叉条点击件（D81）：按分叉条序缓存左右两个 Clickable（get-or-create）；分叉条
	// 消费 0 个行选键（selCount），故其增删不漂移其它行的选择键。仅事件循环 goroutine 读写。
	branchPrev []*widget.Clickable
	branchNext []*widget.Clickable

	// markdown 解析缓存（D65/D66）：助手定稿块原文 → 结构块（mdBlocks 维护，上限
	// mdCacheLimit）。仅事件循环 goroutine 读写。
	mdCache mdParseCache

	// 行排版记忆（PERF）：定稿行的尺寸与键几何跨帧复用，见 rowmemo.go。仅事件循环
	// goroutine 读写。
	rowMemo rowCache

	// 工具 chip 视图态（D67）：折叠开合 + 头部点击控件，按块序缓存（块只增不减 →
	// 序稳定；视图态不进 model，会话重建后复位折叠）。仅事件循环 goroutine 读写。
	chipOpen   map[int]bool
	chipClicks []*widget.Clickable
	// chipJobCtls 运行中任务工具卡的「转后台 / 停止」点击件（按块序缓存，规则同 chip）。
	chipJobCtls map[int]*chipJobCtl

	// 转写区图片缩略图（D207）：imgLookup = 内容寻址 → 已解好的方图（nil 值 =
	// 解码失败的墓碑，不再重试）；imgLoading = 在途集合（同一张图只起一个 goroutine）；
	// imgOrder = 插入序（超上限从头淘汰）；imgClicks = 格子点击件（按「块序 + 图序」
	// 缓存，照 chipClick 规则）。字节来源走 opts.Blobs（已入库）或本地路径。
	// 仅事件循环 goroutine 读写。
	imgLookup  map[string]*thumbSrc
	imgLoading map[string]bool
	imgOrder   []string
	imgClicks  map[imgClickKey]*widget.Clickable

	// 思考块视图态（D182）：定稿思考默认折叠成一行，用户点开才铺正文。与 chip 同规则
	// ——按块序缓存、不进 model、清屏（会话重建）时复位。仅事件循环 goroutine 读写。
	thinkOpen   map[int]bool
	thinkClicks []*widget.Clickable

	// 代码卡顶栏的复制钮（D365）：按「消息块序 + 段内块序」缓存，规则同 thinkOpen——
	// 只存视图态、不进 model、清屏复位。仅事件循环 goroutine 读写。
	codeCards codeCards

	// 图块角上的「让 AI 重写」（MERMAID-2 手动入口）：规则同 codeCards，只存按钮态。
	diagBtns diagBtns

	// 命令折叠条视图态（D265）：连续命令默认折成一行，点开才铺命令行与输出。同规则
	// 按块序缓存、不进 model、清屏复位。
	cmdOpen   map[int]bool
	cmdClicks []*widget.Clickable
	// confirmOpen/confirmClicks 权限确认折叠条视图态：连续确认默认折成一行，点开才铺
	// 逐条问答。同规则按块序缓存、不进 model、清屏复位。
	confirmOpen   map[int]bool
	confirmClicks []*widget.Clickable
	// turnOpen/turnClicks Turn 过程折叠（D326）：开合按 turnID（组尾 assistant 节点
	// ID）记，跨块序稳定；点击件按块序缓存（同 cmdClick）。turnAnchors 是 frameItems
	// 每帧重算的折叠分组（bi → 组，供点击消费期回查）。
	turnOpen    map[conversation.MessageID]bool
	turnClicks  []*widget.Clickable
	turnAnchors map[int]*turnView
	// turnShow 组是否已摊开（含开合动画中，D332）：子行出条目、摘要行让位。每帧由
	// frameItems 从揭示时间线重算（slot → 是否摊开），只读于 itemSelCount 一类回调。
	turnShow map[int]bool

	// injectOpen/injectClicks 注入块视图态（D166 形态修订）：正文是进模型的原文，默认折成一行「类别 · 来源」，
	// 点开才铺触发状态与全文。同规则按块序缓存、不进 model、清屏复位。
	injectOpen   map[int]bool
	injectClicks []*widget.Clickable

	// reveals 折叠块的揭示时间线（D332）：六类折叠单元共用一套时长与曲线，键 = 块种类 +
	// 块序（Turn 组用组 slot）。布局只声明目标与读现值，进度由 stepReveals 在帧前推进；
	// motionStop = 唤帧循环的退出信号（nil = 未运行；揭示与尾随滚动共用一个心跳，
	// D333）。revealQuiet 在铺半隐正文时置位，让行选键不落（选区不落在看不见的字上）。
	// 仅事件循环 goroutine 读写。
	reveals     map[blockKey]*revealAnim
	motionStop  chan struct{}
	revealQuiet bool
	// motionInstant 揭示直接落定、不起动画（测试夹具置位：headless 没有帧循环推进
	// 时间线；生产恒 false）。
	motionInstant bool

	// focusPending 唤出后把输入焦点交给编辑器（托盘/快捷键显示窗口后投 focusMsg，
	// 下帧 layout 执行 key.FocusCmd；仅事件循环 goroutine 读写）。
	reasonFocus  bool // D86：确认开启后把焦点让入原因框（一次性，同 focusPending 规则）
	focusPending bool
	// caretFocused 编辑器焦点态（真窗 pass 捕获，fade pass 读——D62 caret 自绘：
	// material.Editor 的 caret 由 gtx.Focused 门控，零值 Source 渲染不画 caret）。
	caretFocused bool
	// edSelRegions 编辑器选区行盒复用缓冲（D133 淡出源自绘选区，Regions 逐帧复用，
	// 免 per-frame 分配；仅帧循环 goroutine 读写）。
	edSelRegions []widget.Region
	// representLadder 揭示后补提交梯次的拍距（D115；D135 起为 UI 字段而非包级 var——
	// 包级 var 只能靠测试改包状态来禁用，等于把该路径在测试里整体屏蔽、-race 永远抓不到
	// 跨 goroutine 读帧循环字段的问题）。缺省 defaultRepresentLadder；测试置 nil 不启
	// goroutine。仅揭示路径读。
	representLadder []time.Duration

	// collapsed 收起态（§15.1 单组件：左键 logo 收起回球，仅渲染悬浮球；再单击球
	// 展开）。仅事件循环 goroutine 读写。
	collapsed bool

	// expandAn 展开/收起动画（D54）：collapsed 是逻辑态、即时翻转；渲染几何由
	// expandAn.barP/msgP 插值，静止态由 collapsed 推导（expandProgress）。
	expandAn expandAnim
	// pillFade/pillAlpha 胶囊内容显隐（D77）：独立 alpha 时间线 + 当帧定帧值
	//（stepExpand 在 layout 前算好，两遍 layout 同帧同值；静止由 collapsed 推导）。
	pillFade  pillFade
	pillAlpha float64

	// 形状与全帧合成：本帧可见元素的矩形清单，连同当帧 Metric 与窗口尺寸一起供离屏渲染
	// 与命中测试复用（D44/D62，坐标规则见 docs/design/gui-design.md §15.1、§15.3）。
	shapes      []drawShape // 本帧可见元素矩形（窗口系、物理 px；layout 坐标即物理）
	frameMetric unit.Metric // 当前帧 Metric（headless 同源渲染用）
	frameSize   image.Point // 当前帧窗口尺寸（物理 px）
	// bandTop/bandBottom 当前帧淡出带范围 [top, bottom)（D54 消息揭示带）：静息 = 顶带
	// [0, bandPx)；动画中带顶随 msgP 从转写区底升到 0。layout 每遍写入，两遍同帧同值。
	bandTop, bandBottom int
	// bandLowTop/bandLowEnd 底部矮带范围 [lowTop, lowEnd)（D79）：展开路径写转写区
	// 底缘 [transH−Dp(fadeBandBottomDp), transH)；收起态写 size.Y,size.Y（区间空 = 关）。
	bandLowTop, bandLowEnd int
	fade                   fadeState // headless 离屏渲染状态（全帧像素源，D62）
	fadeBuf                []byte    // 整窗预乘 BGRA 缓冲（ULW 位图）
	// fadeEmpty 本帧位图全透明（无登记元素）：fadeCompose 写（空帧仍提交 ULW 以清除
	// 上一帧像素——D62 后无独立 overlay 可隐藏）。
	fadeEmpty bool
	// inFadePass 淡出源渲染标记：跳过兜底窗口底色——位图像素只含可见元素
	//（气泡/输入栏），背景保持 headless 清屏的透明 → 间隙穿透（D44/D62）。
	inFadePass bool

	// m 渲染状态机：仅事件循环 goroutine 读写；测试经 drainSync 取 happens-before 后读。
	m *model

	// confirmShare 进行中的确认在窗间的**只读投影**（D157）：主窗事件循环在 startConfirm
	// 发布、replyConfirm 收尾时清空；历史窗每帧读该投影并在窗内画同步确认弹窗——跨窗只经原子
	// 快照 + Invalidate（§15.7），两窗显示的是**同一次**确认（内核侧只有一条应答通道）。
	confirmShare atomic.Pointer[confirmShare]

	// activity 三态状态机的可变状态（仅事件循环 goroutine 读写）；activityStatus 是它
	// 发布给历史窗/悬浮球/测试的不可变快照（原子指针整体换存）。
	activity       activityTracker
	activityStatus atomic.Pointer[statusSnapshot]
	// halo 悬浮球外沿光环的呼吸帧态与光晕贴图缓存（仅事件循环 goroutine 读写）。
	halo haloAnim

	// jpanel 后台任务面板（JOBUI）：帧态只在事件循环 goroutine 读写。jobsDirty 由订阅
	// goroutine 置位（任务启动/收尾），jobBtn 是状态行入口 chip 的点击件。
	jpanel      jobPanelState
	jobsDirty   atomic.Bool
	jobBtn      widget.Clickable
	jobTick     chan struct{} // 「已运行多久」的时钟（只在入口可见时走）
	jobCancels  []func()      // 取消订阅（Close 时调）
	jobsWatched bool          // 订阅是否已登记（StartJobWatch 幂等）

	// jobOuts 工具卡任务输出缓存与跟随器状态（TASKUI；按任务 ID，最多 32 个 LRU）。
	// jobOutClock 是 LRU 时间戳计数器。仅事件循环 goroutine 读写。
	jobOuts     map[port.JobID]*jobOutState
	jobOutClock int64
	// jobWait 模型正在阻塞等待的任务（等待条数据源；按工具调用 ID）与每行的点击件。
	jobWait     map[tool.CallID]jobWaitEntry
	waitCtls    map[tool.CallID]*waitCtl
	waitMoreBtn widget.Clickable
	// blockOff 各块在转写内容坐标里的起点（上一帧绘制时记录；定位滚动用）。
	blockOff []int

	// wins 功能窗注册表（§15.7/D60）：单实例防重开 + 退出收编。互斥锁保护，
	// 托盘线程/事件循环均可开窗；headless 构造成无开窗器（openWin no-op）。
	wins *winHost

	// skillPicks 技能导入选择框结果通道（平台线程 → 设置窗 goroutine，D203）：容量小，
	// 满即丢（结果只是「填进来源框」，丢了重选一次即可）；读出后 invalidate 设置窗重绘。
	skillPicks chan skillPathPick
	// charPicks 角色卡选择框结果通道（平台线程 → 设置窗 goroutine，§5.17）：规则同 skillPicks。
	charPicks chan charPathPick
	// filePicks 会话进出的文件框结果通道（平台线程 → 历史窗 goroutine）：满即丢；
	// 读出后由帧首投一条内核命令（壳内不做搬运）。
	filePicks chan filePick
	// imagePicks 图片「另存为」落点（D379：平台线程 → 图片预览窗 goroutine）：满即丢；
	// 读出后由帧首起一次写盘。与 filePicks 分开，两个窗各取各的，不会互相吃掉结果。
	imagePicks chan string

	// pal 主题原子快照（spawn 次窗时读取——applyTheme 在 goroutine 启动前写初始值，
	// 运行时仅事件循环 goroutine 写；§15.7 跨窗只经原子快照）。
	pal atomic.Pointer[palette]
	// themeMode 当前主题档归一值（system|light|dark）：初始写于 goroutine 启动前、
	// 运行时仅事件循环 goroutine 读写（sysThemeMsg 判定 system 档才重解析）。
	themeMode string
	// themePreset 当前配色预设归一值（aqua|amber|forest|plum）；并发约束同 themeMode。
	themePreset string
}

// New 启动 GUI 前端（Gio 窗口事件循环即刻在后台运行，退出经 Close 收尾）。
func New(opts Options) *UI {
	return newUI(opts, true)
}

// newUI 构造；window=false = headless（§15.5 无窗口逻辑测试：桥接层照常运转，
// 只是没有帧循环与窗口侧控件）。
func newUI(opts Options, window bool) *UI {
	u := &UI{
		opts:   opts,
		inbox:  make(chan uiMsg, inboxCap),
		inCh:   make(chan port.UserInput, inputCap),
		wakeCh: make(chan struct{}, 1),
		eofCh:  make(chan struct{}),
		done:   make(chan struct{}),
	}
	u.m = newModel(u)
	u.cands.src = opts.ModelCands // D383：模型候选（补全浮层用；nil = 没有候选）
	u.pendingFn = opts.Pending
	u.keys = opts.Keys
	setLogSink(opts.Log) // D288：包级诊断（图标 / 羽化）的出口
	reportFeatherDisabled()
	if u.keys.Send.Key == "" {
		u.keys = uicommon.DefaultKeyBindings()
	}
	if opts.History != nil {
		u.ihist.lines = opts.History.Lines() // 重启后 ↑ 能翻到上次输入的句子
	}
	u.plat = newPlatform(opts, window)         // 平台实现（profile/主题解析前就绪）
	u.representLadder = defaultRepresentLadder // 揭示补提交梯次拍距（D115/D135）
	u.editor.Submit = true                     // Enter → SubmitEvent（Shift+Enter 仍换行，§15.2）
	u.editor.SingleLine = true
	u.followTail = true                                                           // 初始尾随贴底（新内容贴输入栏，§15.1）
	u.pressHitBI = -1                                                             // 右键未按：无命中（D324）
	u.codeCards.later = func(d time.Duration) { time.AfterFunc(d, u.invalidate) } // D365：勾号回落
	u.alpha = semiAlpha                                                           // 整窗不透明度起点（D62：随首帧 ULW 生效；D50 动画在其上插值）
	u.focusPending = true                                                         // 初始焦点入输入栏（D63：编辑器不再每帧回投常驻焦点）
	u.wins = newWinHost(nil)
	u.skillPicks = make(chan skillPathPick, 4)
	u.charPicks = make(chan charPathPick, 4)
	u.filePicks = make(chan filePick, 4)
	u.imagePicks = make(chan string, 2)
	u.applyThemeFor(opts.Theme, opts.ThemePreset)       // 主题初始应用（goroutine 启动前，无并发；§15.4/D61+THEME）
	u.hotkeyCfg.Store(opts.Hotkey)                      // 快捷键槽预存（托盘线程 hotkeySetting 读）
	u.placeholder.Store(opts.Placeholder)               // D279：占位文字槽预存（空 = 内置文案）
	u.zoom.Store(clampKnobs(opts.Scale, opts.FontSize)) // 缩放槽预存（D90，夹取回落）
	if f := opts.Interrupt; f != nil {
		u.SetInterrupt(f)
	}
	if window {
		w := new(app.Window)
		u.w = w                         // go 前发布：post 侧读取无竞争
		u.wins.spawn = u.spawnSecondary // 功能窗开窗器（§15.7；仅窗口模式）
		go u.runWindow(w)
		u.startShell() // 托盘 + 全局快捷键线程（§15.1；仅窗口模式，headless 不起）
	} else {
		go u.runHeadless()
	}
	if opts.Activity != nil {
		go u.watchActivity()
	}
	return u
}

// watchActivity 轮询装配根的活动投影，只在投影变化时投进事件循环。
// 退出跟随事件循环（u.done 关闭）；不持有界面状态。
func (u *UI) watchActivity() {
	ticker := time.NewTicker(activityPollInterval)
	defer ticker.Stop()
	var last ActivitySnapshot
	haveLast := false
	for {
		snap := u.opts.Activity()
		if !haveLast || !sameActivity(last, snap) {
			last = snap
			haveLast = true
			if !u.post(activityMsg{snap: snap}) {
				return
			}
		}
		select {
		case <-u.done:
			return
		case <-ticker.C:
		}
	}
}

// zoomLoad 当前旋钮（原子读；未预存 = 缺省 1.0/15——零值 UI 直接可用，headless 测试规则）。
func (u *UI) zoomLoad() zoomKnobs {
	if v, ok := u.zoom.Load().(zoomKnobs); ok {
		return v
	}
	return zoomKnobs{scale: 1.0, fontSp: fontSpBase}
}

// SetPlaceholder 热更输入框占位文字（D279，设置窗调；任意 goroutine）：原子换存，输入栏
// 下一帧生效。空串 = 清掉自定义、回落内置文案（那条随界面语言）。
func (u *UI) SetPlaceholder(s string) {
	u.placeholder.Store(strings.TrimSpace(s))
}

// customPlaceholder 用户自定义的占位文字（原子读；未预存/已清空 = ""）。
func (u *UI) customPlaceholder() string {
	if v, ok := u.placeholder.Load().(string); ok {
		return v
	}
	return ""
}

// inputPlaceholder 主输入框这帧该显示的灰字：自定义优先，否则内置文案（随语言）。
func (u *UI) inputPlaceholder() string {
	if v := u.customPlaceholder(); v != "" {
		return v
	}
	return i18n.T("ui.input.placeholder")
}

// reasonPlaceholder 拒绝原因框的灰字（D279）：同一份自定义值作用于两处——用户改的是
// 「输入框里那行灰字」，不是某一个框；没自定义时各用各的内置文案。
func (u *UI) reasonPlaceholder() string {
	if v := u.customPlaceholder(); v != "" {
		return v
	}
	return i18n.T("ui.confirm.reason_placeholder")
}

// SetZoom 热更双旋钮（D90，设置窗调；任意 goroutine）：原子换存，下一帧 Metric 咽喉点
// 生效——元素几何与字号同步重排；fadeState 按 PxPerDp/PxPerSp 变化自动重建离屏窗。
func (u *UI) SetZoom(scale, fontSp float64) {
	u.zoom.Store(clampKnobs(scale, fontSp))
}

// SetWindowSize 热改主窗像素尺寸（D90，设置窗调；任意 goroutine）：按实测 DPI × 当前
// 缩放夹取后经窗口线程 SetWindowPos（铁律 1），Gio 收 WM_SIZE 下帧重排。停靠位与窗宽
// 无关（球锚左定，dockSlidePos 规则），无需重锚；0/负值忽略。
func (u *UI) SetWindowSize(w, h int) {
	if w <= 0 || h <= 0 {
		return
	}
	w, h = clampWindowPx(w, h, u.plat.MainDPI(), u.zoomLoad().scale)
	u.resizeWindowTo(int32(w), int32(h))
}

// OpenWelcome 打开欢迎 / 首次运行引导窗（D141，任意 goroutine）：设置窗入口与
// 「首跑 / ui.welcomed 缺失」的自动打开共用。单实例防重开由注册表保证；headless /
// 无开窗器（spawn == nil）= no-op（§15.5：GUI 不进 CI 图形路径）。
func (u *UI) OpenWelcome() {
	u.wins.openWin(winWelcome)
}

// zoomedMetric 缩放 Metric（D90 咽喉点，§15.8）：PxPerDp ×= scale（元素几何等比）、
// PxPerSp ×= scale × font/15（Sp 字面量按「正文 15 的等比阶梯」解释——最终字号 =
// font × scale）。窗口 px 画布不缩放；layout 随后把缩放后值存进 frameMetric，派生几何
// （球锚/行锚/确认钮/fade headless）零改动自动一致。缺省（1.0/15）恒等。
func (u *UI) zoomedMetric(m unit.Metric) unit.Metric {
	z := u.zoomLoad()
	m.PxPerDp *= float32(z.scale)
	m.PxPerSp *= float32(z.scale * z.fontSp / fontSpBase)
	return m
}
