package uigui

// 主题令牌系统（§15.4/D61 + THEME）：颜色令牌是**纯数据预设**——加色不改代码。
//
// 只有**一份**活动值：下面那个原子快照。绘制点经 tok() 取结构体副本，不碰包级可变量
// ——原先 22 个包级颜色 var 与 palette 预设是两套事实源，靠 applyPalette/currentPalette
// 双向抄写同步，加一个令牌要记得改三处（结构字段、写、读），漏一处就是「某个元素还用
// 着上一个主题的颜色」。现在加令牌只改结构字段与各预设的数据表（theme_presets.go）。
//
// 深浅档（ui.theme）与配色预设（ui.theme_preset）正交：前者决定浅色/深色/跟随系统，
// 后者决定选哪套颜色数据；每套预设自带浅色与深色两版。
//
// 应用所有权（§15.7 并发模型——不共享裸字段）：
//   - 初始：newUI 在 goroutine 启动前调 applyThemeFor（无并发）；
//   - 运行时：仅事件循环 goroutine 经 themeMsg/sysThemeMsg 调用；
//   - 次窗：u.pal 原子快照供 spawn 读取，applyTheme 经 propagatePalette 广播，
//     各次窗帧内校正自身 material 主题并重绘（跨窗只经原子快照，无裸共享）；
//   - 主窗自绘：渲染 goroutine 读同一原子快照（tok 的返回值是副本，不当场再读第二次）。

import (
	"image/color"
	"math"
	"sync/atomic"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

// latestBrandShare 「↓ 最新」回底钮底色里品牌色的占比（D335）：与气泡底对半混，
// 落在「实心品牌色的发送键」与「气泡底色」之间——这就是它作为次要操作的色阶。
// 想让它更收敛就调小（0.3 左右会明显更像一块淡色底），调大则向发送键靠拢。
const latestBrandShare = 0.5

// mixColor 两色线性混合（t=0 全 a，t=1 全 b），alpha 取 a 的。
func mixColor(a, b color.NRGBA, t float64) color.NRGBA {
	mix := func(x, y uint8) uint8 {
		return uint8(math.Round(float64(x)*(1-t) + float64(y)*t))
	}
	return color.NRGBA{R: mix(a.R, b.R), G: mix(a.G, b.G), B: mix(a.B, b.B), A: a.A}
}

// palette 颜色令牌全集（§15.4：背景/文字/气泡双色/思考暗块/状态行/错误色/禁用态；
// fg/bg = material 默认文字/底——编辑器与助手/纯文本默认取色、次窗铺底）。
type palette struct {
	brandColor   color.NRGBA // 品牌色（logo/发送键/用户气泡底；逐预设给色，部分预设深浅两版不同）
	pillBg       color.NRGBA // 输入胶囊/助手气泡/纯文本卡/状态 chip 底
	windowBg     color.NRGBA // 兜底背景（非 Windows 降级形态整窗铺底）
	textDim      color.NRGBA // 思考块文字
	textMuted    color.NRGBA // 工具 chip/状态行文字
	textError    color.NRGBA // 错误文字
	textNotice   color.NRGBA // 提示文字
	textSystem   color.NRGBA // 系统行文字
	cardThinking color.NRGBA
	cardTool     color.NRGBA
	cardLine     color.NRGBA // 代码卡顶栏与正文之间的分隔线（D365）：同卡底压一档，不抢字
	// 代码高亮四色（D366）：只标「关键字 / 字符串 / 数字 / 注释」，其余走正文色。四个色相
	// 在卡底（cardTool）上互不相混，深色版各自提亮一档——两版都要能一眼分出字面量与注释。
	codeKw     color.NRGBA
	codeStr    color.NRGBA
	codeNum    color.NRGBA
	codeCom    color.NRGBA
	cardCmd    color.NRGBA // 命令折叠条底（D266）：带 alpha 的深色薄层，构成见 cmd.go
	cardNotice color.NRGBA
	cardError  color.NRGBA
	cardSystem color.NRGBA
	// 注入卡片（D166）：两版都用暗底 + 亮字——注入是「旁白」，与用户气泡（品牌色）、
	// 助手气泡（浅白）在视觉上分档。底色带 alpha（浅色版更透）：卡片浮在桌面之上、
	// 不带底板边缘，半透明让注入卡片读作「附注」而不是又一条消息；深色版透得少一档，
	// 免得在深桌面上糊成一团。
	cardInject color.NRGBA
	textInject color.NRGBA
	whiteText  color.NRGBA // 品牌底/深色 tips 上的文字
	iconDim    color.NRGBA // 图标槽占位灰
	// 确认态三钮（D86）：实色圆白字，两版同值（饱和实色，两主题对比度均足）。
	actionDeny    color.NRGBA // ✗ 拒绝
	actionAllow   color.NRGBA // ✓ 允许
	actionElevate color.NRGBA // 🔑 选档位
	actionPersist color.NRGBA // ✓✓ 以后都允许
	tipBg         color.NRGBA // 悬浮 tips 底色
	// 「↓ 最新」回底钮（D334/D335）：**品牌色与气泡底的中间色**。它是次于发送键的操作
	// （发送键是实心品牌色 + 白字），既要从正文卡片里浮出来（纯 pillBg 压在卡片上分不
	// 清边界），又不能与发送键同重。两版各自按同一比例混合，深色版自然更沉。
	pillLatest     color.NRGBA
	pillLatestText color.NRGBA // 中间色上的文字：浅色版深墨、深色版白（对比度）
	// 浮层面（D282 起：提示卡 / 补全候选 / 档位列表共用一套）——跟主题走，不固定深色：
	// 浅色版是白面 + 细描边，深色版是比窗底亮一阶的深面 + 更深一档的描边。浮层在
	// 主窗没有阴影可用（ULW 位图），分层只能靠描边与面阶差。
	popBg   color.NRGBA // 浮层面
	popEdge color.NRGBA // 浮层描边（1dp）
	popSel  color.NRGBA // 悬停/选中行底
	popText color.NRGBA // 浮层主文字
	popDim  color.NRGBA // 浮层次要文字（说明、标记）
	// popAccent 浮层里的强调文字（补全的命令名/参数名）：品牌色在白面上只有 2.53:1，
	// 够不着 AA，承载文字的场合取同色相的深一档（与次窗 accent/brand 的分工同规则）。
	popAccent color.NRGBA
	// 三组档位色阶（MODE-2/D375）：chip 上三条并排，靠色相分行，靠深浅分档。
	// meter 是推理强度：青绿相，与工作模式的品牌色分得开；四档。松林预设改用蓝青相，
	// 与松绿品牌色仍隔得开。
	// modeMeter 是工作模式：跟随预设品牌色相；三档。
	// permMeter 是权限：中性灰相（随预设带一点底色）——权限不是「用力」，不该在 chip 上
	// 比另外两项抢眼；最高档 full-access 取错误色，那是唯一需要常驻警示的档（D374）。
	// 两版都按「低档到高档逐级加重」：浅色版加深、深色版提亮。
	meter     [4]color.NRGBA
	modeMeter [3]color.NRGBA
	permMeter [4]color.NRGBA
	// trackDim chip 三条的底轨：表示「这项最长能到哪」，比该行最低档还淡。从 chip 底色
	// 压一档派生，不能用 iconDim——深色主题下它比青阶最低档还亮，底轨会抢过数据。
	trackDim color.NRGBA
	// depthMap 深度色带（D120§3.2，关系图）：`Level mod 4` → 节点填充色——颜色是
	// 层号的纯投影（A2）；首色取预设品牌色族，其余三档保持足够色相间隔。加色不改代码：
	// 纯数据预设（§15.4/D61）。
	depthMap [4]color.NRGBA
	fg, bg   color.NRGBA // material Palette（默认文字/底）
	// themeMode 本快照来自哪一档（"system"/"light"/"dark"）：次窗要按同一档解析
	// 自己的 Paper 令牌（D148），不能靠 fg/bg 反推明暗——深色预设的 fg 也可能偏亮。
	themeMode string
	// themePreset 本快照来自哪套配色（aqua/amber/forest/plum；空 = 默认 aqua）：次窗
	// 据此解析与主窗同一套 Paper 令牌。
	themePreset string
	dark        bool // 已解析的明暗（system 档由此带上平台查询结果，避免次窗再查一次）
}

// mode 快照的档位（" = 未知，按 system 处理）。
func (p palette) mode() string { return p.themeMode }

// preset 快照的配色预设键（空 = 默认 aqua）。
func (p palette) preset() string {
	if p.themePreset == "" {
		return port.ThemePresetDefault
	}
	return p.themePreset
}

// isDark 快照解析后的明暗。
func (p palette) isDark() bool { return p.dark }

// lightPalette 默认预设（aqua）的浅色版；既有测试与兜底路径继续用这个入口。
func lightPalette() palette { return defaultThemePreset().light }

// darkPalette 默认预设（aqua）的深色版。
func darkPalette() palette { return defaultThemePreset().dark }

// resolvePalette 默认预设下的档位解析（既有调用口；新代码走 resolvePaletteFor）。
func resolvePalette(mode string, dark bool) palette {
	return resolvePaletteFor(port.ThemePresetDefault, mode, dark)
}

// resolvePaletteFor 预设 + 档位 → 主窗预设：light/dark 直取；其余（""/"system"/未识别）
// = 跟随系统（§15.4 默认）。dark = 系统深浅（平台查询，调用方现取传参——纯函数可测）。
func resolvePaletteFor(preset, mode string, dark bool) palette {
	pr := themePresetFor(preset)
	var p palette
	switch mode {
	case "light":
		p = pr.light
	case "dark":
		p = pr.dark
		dark = true
	default:
		if dark {
			p = pr.dark
		} else {
			p = pr.light
		}
	}
	// 记录来源预设、来源档与解析后的明暗：次窗据此解析同一套 Paper 令牌（D148）。
	p.themeMode, p.themePreset, p.dark = mode, pr.key, dark
	return p
}

// activeTokens 主窗自绘的活动令牌快照。写入点只有两处，都在窗口事件循环启动之前或
// 由主窗事件循环独占（与 activePaper 同规则）：newUI/RunSetupWindow 装配期、applyTheme。
// 读侧是渲染 goroutine，故用原子指针：只读快照，不共享可变态。
var activeTokens atomic.Pointer[palette]

// tok 帧内取活动令牌。未初始化时回落浅色预设——宁可浅色，也不要零值全黑。
//
// 返回的是**副本**：绘制点各自取值即可，不必缓存成包级变量（那正是这次要去掉的东西）。
func tok() palette {
	if p := activeTokens.Load(); p != nil {
		return *p
	}
	return lightPalette()
}

// currentPalette 活动快照原样回读（测试断言与次窗取色共用；含 fg/bg 与来源标注）。
func currentPalette() palette { return tok() }

// applyTheme 应用深浅档（沿用当前配色预设）：初始：newUI goroutine 启动前；运行时：
// 仅事件循环 goroutine——themeMsg/sysThemeMsg。
func (u *UI) applyTheme(mode string) {
	u.applyThemeFor(mode, u.themePreset)
}

// applyThemeFor 应用深浅档与配色预设：解析预设 → 写活动快照与 material 默认色 →
// 传播次窗（propagatePalette 广播 + Invalidate）。仅主窗事件循环 goroutine 调用。
func (u *UI) applyThemeFor(mode, preset string) {
	if mode == "" {
		mode = "system"
	}
	preset = port.NormalizeThemePreset(preset)
	p := resolvePaletteFor(preset, mode, u.plat.DarkMode())
	activeTokens.Store(&p)
	applyPaper(resolvePaperFor(preset, mode, p.isDark()))
	u.themeMode, u.themePreset = mode, preset
	u.pal.Store(&p)
	if u.th != nil { // headless 无主题（测试自装）；runWindow 创建后自会按快照校正
		u.th.Palette.Fg, u.th.Palette.Bg = p.fg, p.bg
	}
	u.wins.propagatePalette(&p)
}
