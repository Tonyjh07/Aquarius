package uigui

// 设置窗的帧骨架：左侧导航栏与导航项、全局底栏。

import (
	"image"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget/material"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

// settingsFrame 设置窗单帧（D142 分页；D162 页面注册表）：左侧导航栏 + 当前页滚动
// 表单 + 全局底栏。事件先于渲染取尽（Clicked 自带 Update；导航点击本帧即按新页渲染）。
//
// 事件分两层：**帧级**（保存键、开窗焦点、异步结果排空、工具页快照同步——与页无关，恒执行）
// 与**页级**（settingsPages[i].Events，逐页各调一次：未渲染的控件 Clicked 恒假，故等价于
// 只处理当前页，却省掉了「按页分支」）。常规窗不做形状位图/羽化（§15.7 形态）：windowBg 铺底，
// 与主窗内容面同底。
func settingsFrame(gtx layout.Context, th *material.Theme, u *UI, f *settingsForm) layout.Dimensions {
	for p := 0; p < settingsPageCount; p++ {
		for f.navBtns[p].Clicked(gtx) {
			if f.page != p {
				// 选择器弹层属于某一页的控件：换页即收起（不跟着跨页留着，
				// 否则新页上会悬着一个指向旧页控件的弹层）。
				f.closePicker()
				f.closeModelPick()
			}
			f.page = p
			f.presetsLoaded = false // 换页后重进预设页重新取一次快照
			f.backupLoaded = false  // 换页后重进备份页重新取一次快照
			f.tasksLoaded = false   // 换页后重进自动化页重取任务快照
			f.signalsLoaded = false // 换页后重进自动化页重取信号流水
		}
	}
	// 搜索设置项（D384）：回车 / Esc、索引重建、结果点击。同样放在帧首——点中结果会改
	// 当前页，本帧内容区就该按新页画。
	f.searchFrame(gtx, th)
	// 切页钩子（D181）：进入某页时的一次性动作——「模型服务」页借该钩子在首次进入时自动
	// 拉一轮各家服务端清单。页面自己用表单标记去重（本窗只拉一次）。
	if h, ok := settingsPages[f.page].(enterHook); ok {
		h.OnEnter(u, f)
	}
	f.drainTestResults()  // 连通性 / 获取模型异步结果（最新一条覆盖展示）
	f.drainToolResults()  // 工具页异步动作结果回灌状态行
	f.drainSkillResults() // 技能页异步动作结果回灌状态行
	f.drainPlugResults()  // 插件页异步动作结果（重新扫描插件目录）
	// 外部代理页的「测试连接」：起的是真进程，结果同样走旁路通道。放在帧首而不是页事件里，
	// 是为了切走页面之后结果也能实现（回灌后不回看，但状态行不该停在「正在连接」）。
	if f.consumeDelegateProbes() && f.win != nil {
		f.win.Invalidate()
	}
	f.drainStorageResults() // 存储页：占用扫描 / 清理结果（后台 goroutine 回投）
	if f.drainBackupResults() && f.win != nil {
		f.win.Invalidate()
	}
	f.drainUpdateResult() // 关于页：版本检查结果（后台 goroutine 回投）
	f.drainModelPick()    // 模型候选的远端结果（D383：弹层开着就顺带刷新行）
	f.drainSkillPicks(u)  // 技能导入选择框结果（只填来源框，不直接写入磁盘）
	f.drainCharPicks(u)   // 角色卡选择框结果（只填来源框，不直接写入磁盘）
	f.syncPageSnapshots()
	// 角色页快照（本页现取，装配根侧节流读盘）+ 头像异步结果排空。
	f.syncCharactersSnapshot(u)
	for f.save.Clicked(gtx) {
		u.saveSettings(f)
	}
	// 当前页事件（D162：页模块自带事件，谁持有控件谁处理）。**所有页都调一次**：改前
	// provider / 工具页 / profile 等动作本就是帧级无条件消费（未渲染的控件 Clicked 恒假），
	// 这样规则与改前一致；页内需要按当前页收窄的（如模块网格手势）由该页自行判 f.page。
	for _, p := range settingsPages {
		p.Events(gtx, u, f)
	}
	if !f.focused {
		f.focused = true
		if ed := settingsPages[f.page].FirstEditor(f); ed != nil { // 开窗焦点入当前页首个编辑档
			gtx.Execute(key.FocusCmd{Tag: ed})
		}
	}
	return layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			pp := paperOf()
			paint.FillShape(gtx.Ops, pp.win,
				clip.Rect(image.Rectangle{Max: gtx.Constraints.Max}).Op())
			return layout.Dimensions{}
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			// 无全局表单字段的页（本会话、插件参数、日志、存储、备份、关于）不画底栏：
			// 那些页要么点一下即生效，要么自带页内动作与状态，常驻一个按不动的「保存并应用」
			// 只会误导。其余页照旧是全量 patch 的保存条。
			children := []layout.FlexChild{
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							w := gtx.Dp(f.navWidth())
							gtx.Constraints = layout.Constraints{Min: image.Pt(w, 0), Max: image.Pt(w, gtx.Constraints.Max.Y)}
							return f.navColumn(gtx, th)
						}),
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							rows := f.pageRows(f.page)
							if fp, ok := settingsPages[f.page].(fillPage); ok {
								// 撑满页：最后一个块吸走窗口多出来的高度（高级页整文件编辑）。
								// 只在目标行确实排在末尾时走这条路——目标行后面还有行的话，Flex
								// 会先把剩余高度分给目标行、再把后续行挤成 0 高，不如照旧滚动。
								if i := fp.FillRow(rows); i >= 0 && i == len(rows)-1 {
									return f.fillRows(gtx, th, rows, i)
								}
							}
							return material.List(th, &f.pages[f.page]).Layout(gtx, len(rows), f.row(th, rows))
						}),
					)
				}),
			}
			if pageHasGlobalSave(f.page) {
				children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return f.bottomBar(gtx, th)
				}))
			}
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
		}),
		// 编辑弹窗画在最后一层（模态）：该弹窗必须盖住内容区与底栏，否则遮罩盖不到的
		// 「保存并应用」在弹窗背后仍是亮的，读起来像是可以直接点。D148。
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			dims, _ := f.moduleEditorFrame(gtx, th)
			return dims
		}),
		// 选择器弹层与危险档确认卡（都是模态，也都铺整窗遮罩）。
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			f.overlayLayers(gtx, th)
			return layout.Dimensions{}
		}),
	)
}

// overlayLayers 次窗的两层模态：枚举选择器与危险档确认卡（MODE-3）。
//
// 顺序即命中次序：确认卡必须后登记——它可能叠在选择器之上（选到 full-access 时选择器
// 不关），先登记的话选择器的整窗输入区会挡在卡前面。
//
// 卡在屏时选择器整层不画：两张卡几乎同心，卡本身就会盖住它，再画一遍只是叠出第二层
// 遮罩（背景被压暗两次，比主窗那张深一截）。
func (f *settingsForm) overlayLayers(gtx layout.Context, th *material.Theme) {
	// 任务编辑器浮层（自动化页新建 / 编辑）：整窗模态，独占整层。
	if f.taskEd.open {
		f.taskEditorLayer(gtx, th)
		return
	}
	// 只读查看弹层（试跑结果 / 运行日志）：与选择器互斥，开在屏上时独占整层。
	if f.viewer.open {
		f.viewerFrame(gtx, th)
		return
	}
	if !f.risk.open {
		// 两张弹层不会同时开：打开模型选择器时先收起枚举选择器（两者都想抢整窗输入区，
		// 叠在一起谁都点不准）。
		if f.modelPickOpen() {
			f.modelPickFrame(gtx, th)
		} else {
			f.pickerFrame(gtx, th)
		}
	}
	f.risk.frame(gtx, th, nil) // 次窗不走整窗合成，没有要登记的形状
}

// syncPageSnapshots 各管理面的帧首同步（Revision 变了才重建行/按钮，同历史窗规则）。
func (f *settingsForm) syncPageSnapshots() {
	f.syncToolsSnapshot()
	f.syncSecretsSnapshot()
	f.syncSkillsSnapshot()
}

// navColumn 左侧导航栏（D142）：页名竖排，当前页高亮；点击切页在帧首消费。
//
// **可滚动**：页数是注册表长度（今天十四页，之后还会长），窗矮一点或字号放大一点就装
// 不下——从前用 Flex 一路 Rigid 排下来，装不下的项直接被裁掉，且没有任何滚动条提示，
// 看着像设置项没做完。改成 material.List（与内容区同款）后，滚轮与拖动都能翻，条目自然
// 高也由 navItem 自己算（en 下页名会折两行）。
// navPageVisible 第 p 个导航项此刻是否在视口内。material.List 的 Position（First/Length）
// 只在布局之后有值，所以判的是上一帧的可见性——帧首改页码、本帧末尾布局更新，差一帧
// 的滞后无感。
func (f *settingsForm) navPageVisible(p int) bool {
	pos := f.navList.Position
	return p >= pos.First && p < pos.First+pos.Count
}

func (f *settingsForm) navColumn(gtx layout.Context, th *material.Theme) layout.Dimensions {
	// 换页时只在选中项不在视口内才滚进去：页号被代码改（将来加「从别处跳进某一页」的
	// 入口）时，不能让人对着一个高亮在窗外的左栏发愣。但 ScrollTo 对可见项**不是**空操作
	// ——它会把该项对齐到视口开头，无条件调用会让点选路径把刚点的那页滚到左栏顶部
	// （2026-11-29 用户报）。点得到的项必然已在视口里，可见性判定把它挡掉。
	if f.navPage != f.page {
		f.navPage = f.page
		if !f.navPageVisible(f.page) {
			f.navList.ScrollTo(f.page)
		}
	}
	return layout.UniformInset(unit.Dp(8)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			// 顶部过滤框（D384）：搜到哪一页哪一项，点一下就跳过去。查询非空时下面换成
			// 结果列表——两者占同一块竖条，导航项先让位，清空查询即回。
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return f.searchBox(gtx, th)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Spacer{Height: unit.Dp(6)}.Layout(gtx)
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				if f.search.query() != "" {
					return f.searchResults(gtx, th)
				}
				return material.List(th, &f.navList).Layout(gtx, settingsPageCount, func(gtx layout.Context, p int) layout.Dimensions {
					titleKey, isGroupHead := navGroupTitle(p)
					if !isGroupHead {
						return f.navItem(gtx, th, p)
					}
					// 组标题与组首项合在一个列表项里：组标题区不吃点击（不是按钮），
					// 点组标题不会切页；分组只影响左栏观感，页序契约不变。
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return f.navGroupHeader(gtx, th, i18n.T(titleKey), p == pageGeneral)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return f.navItem(gtx, th, p)
						}),
					)
				})
			}),
		)
	})
}

// navGroupStarts 左栏分组：组首页 → 组标题文案键。页序仍由 settingsPages 注册序定死，
// 这只是导航的视觉分层——页少了不用翻一长条才找得到「系统」那几页。
var navGroupStarts = map[int]string{
	pageGeneral: "ui.settings.nav.group.basic",
	pageModel:   "ui.settings.nav.group.model",
	pageChat:    "ui.settings.nav.group.dialog",
	pageTools:   "ui.settings.nav.group.ext",
	pageAdv:     "ui.settings.nav.group.system",
}

// navGroupTitle 该页是不是某组首页，以及组标题文案键。
func navGroupTitle(p int) (string, bool) {
	key, ok := navGroupStarts[p]
	return key, ok
}

// navGroupHeader 左栏分组标题（小字、仅占位，不可点）。
func (f *settingsForm) navGroupHeader(gtx layout.Context, th *material.Theme, title string, first bool) layout.Dimensions {
	top := unit.Dp(10)
	if first {
		top = unit.Dp(2)
	}
	return layout.Inset{Top: top, Bottom: unit.Dp(2), Left: unit.Dp(12)}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			l := material.Label(th, paperNoteSp(th), title)
			// 分组标题用品牌蓝（强调色深一档）：小字字号与页项拉开层级只靠灰色不够，
			// 用户扫一眼分不出组头与页名。
			l.Color = paperOf().accent
			return l.Layout(gtx)
		})
}

// pageHasGlobalSave 该页是否由底栏「保存并应用」提交全局表单字段。无字段页（本会话
// 点一下即生效；插件参数按分区保存；日志、存储、备份、关于是只读或页内动作）不画底栏。
func pageHasGlobalSave(page int) bool {
	if page < 0 || page >= len(settingsPages) {
		return false
	}
	switch settingsPages[page].Key() {
	case "memory", "session", "plugins", "logs", "storage", "backup":
		return false
	}
	return true
}

// navWidth 左栏宽度：搜索态放宽——结果一行要放下「页名 + 设置项」，140dp 的中文页名加
// 标签必然折成三行；其余按 navColumnDp。
func (f *settingsForm) navWidth() unit.Dp {
	if f.search.query() != "" {
		return navSearchDp
	}
	return navColumnDp
}

// navItem 单个导航项：整宽高亮底衬（当前页）+ 页名；点击件即整项。
//
// Paper 版的选中态 = 软底 + 左侧 2dp 品牌色短条。短条不与文字重叠，故可以用品牌色
// #00AEEF 本身（承载白字的那档才需要深一档）；选中项文字同时升到 text 最亮一档。
//
// 项高 = max(最小行高, 页名自然高 + 上下留白)：写死 36 时，en 里 "External agents" 这类
// 要折两行的页名会压到下一项头上（两行字画在同一格高度里，行距看着是歪的）。
func (f *settingsForm) navItem(gtx layout.Context, th *material.Theme, p int) layout.Dimensions {
	return f.navBtns[p].Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		pp := paperOf()
		l := material.Body1(th, pageName(p))
		if f.page == p {
			l.Color = pp.text
		} else {
			l.Color = pp.text2
		}
		pad := layout.Inset{Left: unit.Dp(12), Right: unit.Dp(6)}
		// 量一遍（画进一次性 ops 后丢掉）只为拿页名高度：单项高度得在画底衬之前定下来。
		mGtx := gtx
		mGtx.Ops = new(op.Ops)
		md := pad.Layout(mGtx, l.Layout)
		h := md.Size.Y + gtx.Dp(10)
		if min := gtx.Dp(navItemDpH); h < min {
			h = min
		}
		size := image.Pt(gtx.Constraints.Max.X, h)
		return layout.Stack{Alignment: layout.W}.Layout(gtx,
			layout.Expanded(func(gtx layout.Context) layout.Dimensions {
				if f.page == p {
					r := image.Rectangle{Max: size}
					paint.FillShape(gtx.Ops, pp.sel,
						clip.UniformRRect(r, gtx.Dp(unit.Dp(pp.rChip))).Op(gtx.Ops))
					// 左条：贴着圆角内侧，上下各让 6dp——贴满整高会与圆角打架。
					bar := image.Rect(r.Min.X+gtx.Dp(2), r.Min.Y+gtx.Dp(6),
						r.Min.X+gtx.Dp(4), r.Max.Y-gtx.Dp(6))
					paint.FillShape(gtx.Ops, pp.brand,
						clip.UniformRRect(bar, gtx.Dp(1)).Op(gtx.Ops))
				}
				return layout.Dimensions{Size: size}
			}),
			layout.Stacked(func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Max = size // 只夹上限，不撑满：纵向居中交给 Stack 的 W 对齐
				return pad.Layout(gtx, l.Layout)
			}),
		)
	})
}

// bottomBar 全局底栏（D142）：「保存并应用」+ 反馈文案任何页常驻——保存仍是一次
// 全量 patch（跨页 diff 基准 = 开窗快照 f.snap），语义与改前一致。
func (f *settingsForm) bottomBar(gtx layout.Context, th *material.Theme) layout.Dimensions {
	return layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			// 底衬（Expanded 拿到 Stacked 子项的最大尺寸）+ 1dp hairline 分隔内容区。
			// 底栏与窗体同色、只靠这条线分层：Paper 里不出现第二块大底色。
			pp := paperOf()
			size := gtx.Constraints.Min
			paint.FillShape(gtx.Ops, pp.win, clip.Rect(image.Rectangle{Max: size}).Op())
			paint.FillShape(gtx.Ops, pp.hairline,
				clip.Rect(image.Rectangle{Max: image.Pt(gtx.Constraints.Max.X, gtx.Dp(1))}).Op())
			return layout.Dimensions{Size: size}
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			return layout.UniformInset(unit.Dp(12)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return f.actionsRow(gtx, th)
			})
		}),
	)
}

// row 第 i 行渲染（material.List 回调；行内容按 pageRows 的类型分派）。
//
// 版面规则（D148 Paper 版）：
//   - **表单行**（字段/开关/按钮组）落进「分组卡」：连续的字段行合成一张卡，卡内
//     行间一条 hairline，卡外沿 1dp 描边、组首/组尾给圆角。
//   - **非表单行**（页标题/分区标题/说明/网格/预览/整组按钮行）自带上下留白，不落卡。
//
// 为什么卡底按行画而不是整块画：设置页是 material.List（虚拟化），滚出视口的行为
// 不参与布局，拿不到「这一组的完整矩形」。按行画、组界只补外沿，视觉上仍是连续一张
// 卡——这也是 iOS 分组表的画法（被视口切断处是直边，本来就不该有圆角）。
func (f *settingsForm) row(th *material.Theme, rows []rowDesc) func(layout.Context, int) layout.Dimensions {
	return func(gtx layout.Context, i int) layout.Dimensions {
		return rowLayout(gtx, rows, i, f.rowBodyFn(th, rows, i), f.highlightBg(gtx, i))
	}
}
