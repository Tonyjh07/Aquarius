package uigui

// 主题令牌系统（§15.4/D61）：颜色令牌深浅两版**纯数据预设**——加色不改代码。
//
// 只有**一份**活动值：下面那个原子快照。绘制点经 tok() 取结构体副本，不碰包级可变量
// ——原先 22 个包级颜色 var 与 palette 预设是两套事实源，靠 applyPalette/currentPalette
// 双向抄写同步，加一个令牌要记得改三处（结构字段、写、读），漏一处就是「某个元素还用
// 着上一个主题的颜色」。现在加令牌只改结构字段与两版预设。
//
// 应用所有权（§15.7 并发模型——不共享裸字段）：
//   - 初始：newUI 在 goroutine 启动前调 applyTheme（无并发）；
//   - 运行时：仅事件循环 goroutine 经 themeMsg/sysThemeMsg 调用；
//   - 次窗：u.pal 原子快照供 spawn 读取，applyTheme 经 propagatePalette 广播，
//     各次窗帧内校正自身 material 主题并重绘（跨窗只经原子快照，无裸共享）；
//   - 主窗自绘：渲染 goroutine 读同一原子快照（tok 的返回值是副本，不当场再读第二次）。

import (
	"image/color"
	"math"
	"sync/atomic"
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
	brandColor   color.NRGBA // 品牌色（logo/发送键/用户气泡底——两版同值，取自 assets/icon）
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
	// meter 是推理强度：青绿相，与工作模式的品牌蓝分得开（220°/172°）；四档。
	// modeMeter 是工作模式：品牌蓝相，与面板里那一段同族；三档。
	// permMeter 是权限：中性灰相——权限不是「用力」，不该在 chip 上比另外两项抢眼；
	// 最高档 full-access 取错误色，那是唯一需要常驻警示的档（D374）。
	// 两版都按「低档到高档逐级加重」：浅色版加深、深色版提亮。
	meter     [4]color.NRGBA
	modeMeter [3]color.NRGBA
	permMeter [4]color.NRGBA
	// trackDim chip 三条的底轨：表示「这项最长能到哪」，比该行最低档还淡。从 chip 底色
	// 压一档派生，不能用 iconDim——深色主题下它比青阶最低档还亮，底轨会抢过数据。
	trackDim color.NRGBA
	// depthMap 深度色带（D120§3.2，S3 关系图）：`Level mod 4` → 节点填充色——颜色是
	// 层号的纯投影（A2）；浅色版以品牌色为首色族（相邻色相 ≥ 40°），深色版压低明度保证
	// 深底可分辨。加色不改代码：纯数据预设（§15.4/D61）。
	depthMap [4]color.NRGBA
	fg, bg   color.NRGBA // material Palette（默认文字/底）
	// themeMode 本快照来自哪一档（"system"/"light"/"dark"）：次窗要按同一档解析
	// 自己的 Paper 令牌（D148），不能靠 fg/bg 反推明暗——深色预设的 fg 也可能偏亮。
	themeMode string
	dark      bool // 已解析的明暗（system 档由此带上平台查询结果，避免次窗再查一次）
}

// mode 快照的档位（" = 未知，按 system 处理）。
func (p palette) mode() string { return p.themeMode }

// isDark 快照解析后的明暗。
func (p palette) isDark() bool { return p.dark }

// lightPalette 浅色预设（= MVP 既有配色，逐值不变——§15.4 品牌色 + 浅白/浅灰）。
func lightPalette() palette {
	p := palette{
		brandColor:    color.NRGBA{R: 0x00, G: 0xAE, B: 0xEF, A: 0xFF},
		pillBg:        color.NRGBA{R: 0xFA, G: 0xFA, B: 0xFC, A: 0xFF},
		windowBg:      color.NRGBA{R: 0xEC, G: 0xEF, B: 0xF3, A: 0xFF},
		textDim:       color.NRGBA{R: 0x8A, G: 0x8F, B: 0x98, A: 0xFF},
		textMuted:     color.NRGBA{R: 0x6B, G: 0x70, B: 0x78, A: 0xFF},
		textError:     color.NRGBA{R: 0xD9, G: 0x3A, B: 0x3A, A: 0xFF},
		textNotice:    color.NRGBA{R: 0xC0, G: 0x77, B: 0x00, A: 0xFF},
		textSystem:    color.NRGBA{R: 0x8E, G: 0x6B, B: 0xC4, A: 0xFF},
		cardThinking:  color.NRGBA{R: 0xE9, G: 0xEB, B: 0xF0, A: 0xFF},
		cardTool:      color.NRGBA{R: 0xE7, G: 0xEA, B: 0xEF, A: 0xFF},
		cardLine:      color.NRGBA{R: 0xD2, G: 0xD7, B: 0xDF, A: 0xFF},
		codeKw:        color.NRGBA{R: 0x7A, G: 0x3E, B: 0x9D, A: 0xFF},
		codeStr:       color.NRGBA{R: 0x2E, G: 0x7D, B: 0x32, A: 0xFF},
		codeNum:       color.NRGBA{R: 0xA8, G: 0x5B, B: 0x00, A: 0xFF},
		codeCom:       color.NRGBA{R: 0x74, G: 0x7A, B: 0x84, A: 0xFF},
		cardCmd:       color.NRGBA{R: 0x22, G: 0x28, B: 0x32, A: 0x24}, // 深墨 14%：比同档 cardTool 更沉，仍透出桌面
		cardNotice:    color.NRGBA{R: 0xFD, G: 0xF2, B: 0xDC, A: 0xFF},
		cardError:     color.NRGBA{R: 0xFB, G: 0xE4, B: 0xE4, A: 0xFF},
		cardSystem:    color.NRGBA{R: 0xF1, G: 0xEB, B: 0xFA, A: 0xFF},
		cardInject:    color.NRGBA{R: 0x2E, G: 0x34, B: 0x3C, A: 0x80},
		textInject:    color.NRGBA{R: 0xEE, G: 0xF1, B: 0xF5, A: 0xFF},
		whiteText:     color.NRGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0xFF},
		iconDim:       color.NRGBA{R: 0x94, G: 0xA3, B: 0xB8, A: 0xFF},
		actionDeny:    color.NRGBA{R: 0xD9, G: 0x3A, B: 0x3A, A: 0xFF},
		actionAllow:   color.NRGBA{R: 0x2E, G: 0xA8, B: 0x57, A: 0xFF},
		actionElevate: color.NRGBA{R: 0xF5, G: 0xA6, B: 0x23, A: 0xFF},
		actionPersist: color.NRGBA{R: 0x2C, G: 0x6F, B: 0xD1, A: 0xFF},
		tipBg:         color.NRGBA{R: 0x26, G: 0x2A, B: 0x2E, A: 0xFF},
		// 浮层：白面 + 细边（压在 #ECF0F3 的窗底上仍分得清）；选中行浅蓝灰一档。
		popBg:     color.NRGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0xFF},
		popEdge:   color.NRGBA{R: 0xDC, G: 0xE1, B: 0xE8, A: 0xFF},
		popSel:    color.NRGBA{R: 0xEA, G: 0xF1, B: 0xF7, A: 0xFF},
		popText:   color.NRGBA{R: 0x0F, G: 0x17, B: 0x2A, A: 0xFF},
		popDim:    color.NRGBA{R: 0x66, G: 0x70, B: 0x7E, A: 0xFF},
		popAccent: color.NRGBA{R: 0x0A, G: 0x76, B: 0xAE, A: 0xFF},
		// 强度色阶（浅色版）：青绿相，逐档加深。最低档在浅 chip 底上仍看得出是「一条」。
		meter: [4]color.NRGBA{
			{R: 0x6F, G: 0xC9, B: 0xBE, A: 0xFF},
			{R: 0x2F, G: 0xA7, B: 0x9A, A: 0xFF},
			{R: 0x0C, G: 0x82, B: 0x77, A: 0xFF},
			{R: 0x00, G: 0x63, B: 0x5A, A: 0xFF},
		},
		// 工作模式色阶（浅色版）：品牌蓝相三档。chip 的蓝与强度的青在 3dp 条上仍分得开。
		modeMeter: [3]color.NRGBA{
			{R: 0x62, G: 0xB4, B: 0xDA, A: 0xFF},
			{R: 0x2C, G: 0x93, B: 0xC9, A: 0xFF},
			{R: 0x0A, G: 0x76, B: 0xAE, A: 0xFF},
		},
		// 权限色阶（浅色版）：中性灰三档 + 最高档错误色。最低档要明显深过底轨（#CFD9E4）。
		permMeter: [4]color.NRGBA{
			{R: 0xB7, G: 0xC1, B: 0xCE, A: 0xFF},
			{R: 0x8F, G: 0x99, B: 0xA7, A: 0xFF},
			{R: 0x64, G: 0x6D, B: 0x7A, A: 0xFF},
			{R: 0xD9, G: 0x3A, B: 0x3A, A: 0xFF},
		},
		trackDim: color.NRGBA{R: 0xCF, G: 0xD9, B: 0xE4, A: 0xFF},
		// 深度色带浅色版（D120§3.2）：品牌色为首色族，相邻色相 ≥ 40°（198/32/275/144）。
		depthMap: [4]color.NRGBA{
			{R: 0x00, G: 0xAE, B: 0xEF, A: 0xFF},
			{R: 0xF0, G: 0x9A, B: 0x3E, A: 0xFF},
			{R: 0x9B, G: 0x6B, B: 0xC4, A: 0xFF},
			{R: 0x37, G: 0xA0, B: 0x5A, A: 0xFF},
		},
		fg: color.NRGBA{R: 0x00, G: 0x00, B: 0x00, A: 0xFF},
		bg: color.NRGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0xFF},
	}
	// 回底钮（D335）：品牌色与气泡底对半混。浅色版得到一枚淡蓝底，压在白色正文卡片上
	// 边界清楚，又比发送键的实心品牌色轻一档；文字用深墨（中间色上白字对比不够）。
	p.pillLatest = mixColor(p.pillBg, p.brandColor, latestBrandShare)
	p.pillLatestText = p.popText
	return p
}

// darkPalette 深色预设（同构异值：底压暗、文字提亮、卡片同阶降亮；
// 品牌色与 tips 白字恒定——§15.4 两版预设）。
func darkPalette() palette {
	p := palette{
		brandColor:    color.NRGBA{R: 0x00, G: 0xAE, B: 0xEF, A: 0xFF},
		pillBg:        color.NRGBA{R: 0x26, G: 0x2A, B: 0x2F, A: 0xFF},
		windowBg:      color.NRGBA{R: 0x15, G: 0x18, B: 0x1C, A: 0xFF},
		textDim:       color.NRGBA{R: 0x9A, G: 0xA1, B: 0xAB, A: 0xFF},
		textMuted:     color.NRGBA{R: 0x90, G: 0x96, B: 0xA0, A: 0xFF},
		textError:     color.NRGBA{R: 0xF0, G: 0x6A, B: 0x6A, A: 0xFF},
		textNotice:    color.NRGBA{R: 0xE0, G: 0xA3, B: 0x3C, A: 0xFF},
		textSystem:    color.NRGBA{R: 0xB4, G: 0x9B, B: 0xE8, A: 0xFF},
		cardThinking:  color.NRGBA{R: 0x23, G: 0x26, B: 0x2B, A: 0xFF},
		cardTool:      color.NRGBA{R: 0x21, G: 0x24, B: 0x2A, A: 0xFF},
		cardLine:      color.NRGBA{R: 0x35, G: 0x3A, B: 0x42, A: 0xFF},
		codeKw:        color.NRGBA{R: 0xC7, G: 0x92, B: 0xEA, A: 0xFF},
		codeStr:       color.NRGBA{R: 0x9C, G: 0xC7, B: 0x7C, A: 0xFF},
		codeNum:       color.NRGBA{R: 0xE0, G: 0xA3, B: 0x5C, A: 0xFF},
		codeCom:       color.NRGBA{R: 0x6E, G: 0x77, B: 0x81, A: 0xFF},
		cardCmd:       color.NRGBA{R: 0x00, G: 0x00, B: 0x00, A: 0x59}, // 纯黑 35%：深底上再压暗一档，与深底糊成一片
		cardNotice:    color.NRGBA{R: 0x34, G: 0x2D, B: 0x1E, A: 0xFF},
		cardError:     color.NRGBA{R: 0x35, G: 0x24, B: 0x24, A: 0xFF},
		cardSystem:    color.NRGBA{R: 0x2B, G: 0x27, B: 0x35, A: 0xFF},
		cardInject:    color.NRGBA{R: 0x3A, G: 0x40, B: 0x48, A: 0xB3},
		textInject:    color.NRGBA{R: 0xE6, G: 0xEA, B: 0xF0, A: 0xFF},
		whiteText:     color.NRGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0xFF},
		iconDim:       color.NRGBA{R: 0x7C, G: 0x87, B: 0x98, A: 0xFF},
		actionDeny:    color.NRGBA{R: 0xD9, G: 0x3A, B: 0x3A, A: 0xFF},
		actionAllow:   color.NRGBA{R: 0x2E, G: 0xA8, B: 0x57, A: 0xFF},
		actionElevate: color.NRGBA{R: 0xF5, G: 0xA6, B: 0x23, A: 0xFF},
		actionPersist: color.NRGBA{R: 0x2C, G: 0x6F, B: 0xD1, A: 0xFF},
		tipBg:         color.NRGBA{R: 0x2E, G: 0x32, B: 0x38, A: 0xFF},
		// 浮层：比窗底（#15181C）亮一阶的深面，描边再亮一档；深底上文字取亮灰。
		popBg:     color.NRGBA{R: 0x2A, G: 0x2F, B: 0x36, A: 0xFF},
		popEdge:   color.NRGBA{R: 0x3A, G: 0x41, B: 0x4A, A: 0xFF},
		popSel:    color.NRGBA{R: 0x34, G: 0x3B, B: 0x44, A: 0xFF},
		popText:   color.NRGBA{R: 0xE8, G: 0xEB, B: 0xEF, A: 0xFF},
		popDim:    color.NRGBA{R: 0x9A, G: 0xA1, B: 0xAB, A: 0xFF},
		popAccent: color.NRGBA{R: 0x4A, G: 0xA8, B: 0xE0, A: 0xFF},
		// 强度色阶（深色版）：青绿相，逐档提亮——深底上「越右越亮」才读得出强度。
		meter: [4]color.NRGBA{
			{R: 0x1F, G: 0x5B, B: 0x54, A: 0xFF},
			{R: 0x2A, G: 0x80, B: 0x75, A: 0xFF},
			{R: 0x45, G: 0xAF, B: 0xA1, A: 0xFF},
			{R: 0x86, G: 0xDC, B: 0xCF, A: 0xFF},
		},
		// 工作模式色阶（深色版）：品牌蓝相三档。
		modeMeter: [3]color.NRGBA{
			{R: 0x2E, G: 0x7B, B: 0x9F, A: 0xFF},
			{R: 0x3E, G: 0xA3, B: 0xCB, A: 0xFF},
			{R: 0x74, G: 0xCB, B: 0xF0, A: 0xFF},
		},
		// 权限色阶（深色版）：灰三档 + 最高档错误色（深色版的红比浅色版亮一档，才在深底上读得出）。
		permMeter: [4]color.NRGBA{
			{R: 0x4B, G: 0x53, B: 0x5F, A: 0xFF},
			{R: 0x70, G: 0x7A, B: 0x87, A: 0xFF},
			{R: 0x9B, G: 0xA5, B: 0xB3, A: 0xFF},
			{R: 0xF0, G: 0x6A, B: 0x6A, A: 0xFF},
		},
		trackDim: color.NRGBA{R: 0x26, G: 0x2C, B: 0x34, A: 0xFF},
		// 深度色带深色版（D120§3.2）：压低明度、相邻色相 ≥ 40°（198/32/275/144）深底可辨。
		depthMap: [4]color.NRGBA{
			{R: 0x0B, G: 0x6F, B: 0xA8, A: 0xFF},
			{R: 0xB9, G: 0x7A, B: 0x2F, A: 0xFF},
			{R: 0x6B, G: 0x4F, B: 0xA0, A: 0xFF},
			{R: 0x2E, G: 0x7D, B: 0x4F, A: 0xFF},
		},
		fg: color.NRGBA{R: 0xEC, G: 0xEF, B: 0xF3, A: 0xFF},
		bg: color.NRGBA{R: 0x15, G: 0x18, B: 0x1C, A: 0xFF},
	}
	// 回底钮（D335）：同比例混合。深色版得到一枚深青蓝底，与深灰卡片分得开；文字提亮。
	p.pillLatest = mixColor(p.pillBg, p.brandColor, latestBrandShare)
	p.pillLatestText = p.whiteText
	return p
}

// resolvePalette 档位 → 预设：light/dark 直取；其余（""/"system"/未识别）
// = 跟随系统（§15.4 默认）。dark = 系统深浅（平台查询，调用方现取传参——纯函数可测）。
func resolvePalette(mode string, dark bool) palette {
	var p palette
	switch mode {
	case "light":
		p = lightPalette()
	case "dark":
		p = darkPalette()
		dark = true
	default:
		if dark {
			p = darkPalette()
		} else {
			p = lightPalette()
		}
	}
	// 记录来源档与解析后的明暗：次窗据此解析自己的 Paper 令牌（D148）。
	p.themeMode, p.dark = mode, dark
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

// applyTheme 应用主题档（初始：newUI goroutine 启动前；运行时：仅事件循环
// goroutine——themeMsg/sysThemeMsg）。解析预设 → 写活动快照与 material 默认色 →
// 传播次窗（propagatePalette 广播 + Invalidate）。
func (u *UI) applyTheme(mode string) {
	if mode == "" {
		mode = "system"
	}
	p := resolvePalette(mode, u.plat.DarkMode())
	activeTokens.Store(&p)
	applyPaper(resolvePaper(mode, p.isDark()))
	u.themeMode = mode
	u.pal.Store(&p)
	if u.th != nil { // headless 无主题（测试自装）；runWindow 创建后自会按快照校正
		u.th.Palette.Fg, u.th.Palette.Bg = p.fg, p.bg
	}
	u.wins.propagatePalette(&p)
}
