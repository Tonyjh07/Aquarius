package uigui

// settings_page_about.go 「关于」页（D208，页面注册表见 settings_page.go）：图标、名字与
// 一句话定位、构建版本、运行环境、项目主页、版权与许可。
//
// 本页**没有配置项**——不进快照、不进 patch，「保存并应用」对本页无意义（按下只报没有
// 改动）。因此 FirstEditor 返回 nil：开窗不把焦点抢到本页（本页没有可手输的字段）。
//
// 版本号来自装配根注入的 `-ldflags -X main.version`（Options.Version），空或 "dev" =
// 开发构建；平台与 Go 版本取 runtime，不必再由装配处传一遍。

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"io"
	"runtime"
	"strings"
	"sync"

	"gioui.org/font"
	"gioui.org/io/clipboard"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/Tonyjh07/Aquarius/assets"
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

// aboutProjectURL 项目主页（GitHub）。
const aboutProjectURL = "https://github.com/Tonyjh07/Aquarius"

// aboutTagline 一句话定位。写成函数而不是常量：包初始化时界面语言还没定（i18n.Use 在 main
// 里才调），常量会把这句话冻在初始化那一刻的语言上。
func aboutTagline() string { return i18n.T("ui.page.about.tagline") }

// aboutCopyright 版权行。年份与作者是**声明的规则**，写死而不从构建期推导——该声明不该随
// 谁在哪台机器上编译而变。
const aboutCopyright = "© 2026 Tonyjh07"

// aboutLicense 许可证（仓库根 LICENSE = MPL-2.0 全文）。
const aboutLicense = "Mozilla Public License 2.0"

// aboutPrivacy 数据边界（与 §9 规则一致）：只说「不收集」会被读成「连模型服务都不发」，
// 所以两句都说——不收集什么，以及哪些服务会收到内容。同样写成函数（见 aboutTagline）。
func aboutPrivacy() string { return i18n.T("ui.page.about.privacy") }

// aboutIconDp 图标边长（dp，经 gtx.Dp 消费）。
const aboutIconDp unit.Dp = 72

// aboutPage 关于页模块。
type aboutPage struct{}

func (aboutPage) Key() string { return "about" }

func (aboutPage) Rows(f *settingsForm) []rowDesc {
	rows := []rowDesc{
		{kind: rowAboutHero},
		sec(i18n.T("ui.page.about.section_build")),
		{kind: rowAboutVersion},
		{kind: rowAboutUpdate},
		{kind: rowUpdEnabled},
		{kind: rowUpdRepo},
	}
	// 一键更新（U2）：只有接了数据面、且这份构建允许替换程序本体时才出现。
	// 带内嵌插件的构建换成一行原因——按钮摆在那里点不动，比不给按钮更让人困惑。
	if f.aboutUpdate != nil {
		if blocked := f.aboutUpdate.Blocked(); blocked != "" {
			rows = append(rows, rowDesc{kind: rowAboutBlocked})
		} else {
			rows = append(rows, rowDesc{kind: rowAboutAuto}, rowDesc{kind: rowAboutInstall})
		}
	}
	// 内嵌插件只在「这份构建带着它们」时出现：没有插件时这行不占位置，免得每次开关于页
	// 都被一句与己无关的警告挡一下。
	if len(f.aboutPlugins) > 0 {
		rows = append(rows, rowDesc{kind: rowAboutPlugins})
	}
	rows = append(rows, rowDesc{kind: rowAboutRuntime})
	rows = append(rows, aboutConnRows(f)...)
	rows = append(rows,
		sec(i18n.T("ui.page.about.section_project")),
		rowDesc{kind: rowAboutProject},
		sec(i18n.T("ui.page.about.section_legal")),
		rowDesc{kind: rowAboutCopyright},
		rowDesc{kind: rowAboutLicense},
		rowDesc{kind: rowAboutNote},
	)
	if f.aboutStatus != "" {
		// 打开 / 复制的反馈排在末尾；空串不占行（免得页尾留一块空白）。
		rows = append(rows, rowDesc{kind: rowAboutStatus})
	}
	return rows
}

func (aboutPage) Body(gtx layout.Context, th *material.Theme, f *settingsForm, rows []rowDesc, i int) (layout.Dimensions, bool) {
	switch rows[i].kind {
	case rowAboutHero:
		return aboutHeroRow(gtx, th, f), true
	case rowAboutVersion:
		return f.fieldRow(gtx, th, i18n.T("ui.page.about.version_label"), func(gtx layout.Context) layout.Dimensions {
			return aboutValue(gtx, th, aboutVersionText(f.aboutVersion))
		}), true
	case rowAboutRuntime:
		return f.fieldRow(gtx, th, i18n.T("ui.page.about.runtime_label"), func(gtx layout.Context) layout.Dimensions {
			return aboutValue(gtx, th, aboutRuntimeText())
		}), true
	case rowAboutUpdate:
		return aboutUpdateRow(gtx, th, f), true
	case rowUpdEnabled:
		return f.fieldRow(gtx, th, i18n.T("ui.page.about.check_label"), func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(capCheck(th, &f.updEnabled, i18n.T("ui.page.about.check_check"))),
				layout.Flexed(1, hintBeside(th, i18n.T("ui.page.about.check_hint"))),
			)
		}), true
	case rowUpdRepo:
		return f.fieldRow(gtx, th, i18n.T("ui.page.about.repo_label"),
			editorBox(th, &f.updRepo, i18n.T("ui.page.about.repo_hint"))), true
	case rowAboutAuto:
		return aboutAutoRow(gtx, th, f), true
	case rowAboutInstall:
		return aboutInstallRow(gtx, th, f), true
	case rowAboutBlocked:
		return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4)}.Layout(gtx, paperNote(th, f.aboutUpdate.Blocked())), true
	case rowAboutPlugins:
		return aboutPluginsRow(gtx, th, f), true
	case rowAboutProject:
		return aboutProjectRow(gtx, th, f), true
	case rowAboutCopyright:
		return f.fieldRow(gtx, th, i18n.T("ui.page.about.copyright_label"), func(gtx layout.Context) layout.Dimensions {
			return aboutValue(gtx, th, aboutCopyright)
		}), true
	case rowAboutLicense:
		return f.fieldRow(gtx, th, i18n.T("ui.page.about.license_label"), func(gtx layout.Context) layout.Dimensions {
			return aboutValue(gtx, th, aboutLicense)
		}), true
	case rowAboutNote:
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(paperNote(th, aboutPrivacy())),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(6)}.Layout(gtx, paperNote(th,
					i18n.T("ui.page.about.legal_note")))
			}),
		), true
	case rowAboutStatus:
		return aboutStatusRow(gtx, th, f), true
	}
	if d, ok := f.aboutConnBody(gtx, th, rows[i].kind); ok {
		return d, true
	}
	return layout.Dimensions{}, false
}

func (aboutPage) Events(gtx layout.Context, u *UI, f *settingsForm) {
	aboutConnEvents(gtx, f)
	for f.upd.check.Clicked(gtx) {
		f.startUpdateCheck(u, true)
	}
	for f.upd.installBtn.Clicked(gtx) {
		f.startInstall(u)
	}
	// 勾选即写回（写盘失败就把勾退回原值，别让界面显示一个没生效的选择）。
	//
	// 判据是「与上次写回的值不同」而不是 widget.Bool.Update 的返回值：直接置位（复位、
	// 测试）也要能落到配置上。
	f.upd.auto.Update(gtx)
	if f.aboutUpdate != nil && f.upd.auto.Value != f.upd.autoSaved {
		if err := f.aboutUpdate.SetAuto(f.upd.auto.Value); err != nil {
			f.upd.auto.Value = f.upd.autoSaved
			f.upd.instStatus, f.upd.instErr = i18n.Tf("ui.page.about.auto_failed", "err", err), true
		} else {
			f.upd.autoSaved = f.upd.auto.Value
		}
	}
	for f.aboutOpen.Clicked(gtx) {
		f.aboutStatus, f.aboutErr = "", false
		if u.plat == nil {
			f.aboutErr = true
			f.aboutStatus = i18n.T("ui.page.about.no_browser")
			continue
		}
		if err := u.plat.OpenURL(aboutProjectURL); err != nil {
			f.aboutErr = true
			f.aboutStatus = i18n.Tf("ui.page.about.open_failed", "err", err)
			continue
		}
		f.aboutStatus = i18n.T("ui.page.about.opened")
	}
	for f.aboutCopy.Clicked(gtx) {
		f.aboutStatus, f.aboutErr = "", false
		gtx.Execute(clipboard.WriteCmd{
			Type: "application/text",
			Data: io.NopCloser(strings.NewReader(aboutProjectURL)),
		})
		f.aboutStatus = i18n.T("ui.page.about.copied")
	}
}

// OnEnter 进入本页时顺手看一眼（走实现的缓存周期：24 小时内不再联网）。用户主动点
// 「检查更新」才强制联网——开窗这个动作不该被理解成「再查一次」。
func (aboutPage) OnEnter(u *UI, f *settingsForm) {
	if f.aboutUpdate == nil || f.upd.busy || f.upd.have {
		return
	}
	f.startUpdateCheck(u, false)
}

// FirstEditor 本页无编辑档（没有可手输的字段，开窗不抢焦点）。
func (aboutPage) FirstEditor(*settingsForm) *widget.Editor { return nil }

// aboutVersionText 版本行文案：发布构建给版本号，开发构建明说「不是发布版」。
func aboutVersionText(version string) string {
	v := strings.TrimSpace(version)
	if v == "" || v == "dev" {
		return i18n.T("ui.page.about.dev_build")
	}
	return v
}

// aboutRuntimeText 运行环境：平台与 Go 版本（与 `-version` 输出后半段同源同序）。
func aboutRuntimeText() string {
	return runtime.GOOS + "/" + runtime.GOARCH + " · " + runtime.Version()
}

// aboutValue 只读值文字：正文色 + 与编辑框首行齐平的顶端内衬（读起来仍是同一条表，
// 只是右侧不可改）。
func aboutValue(gtx layout.Context, th *material.Theme, text string) layout.Dimensions {
	return layout.Inset{Top: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return material.Body1(th, text).Layout(gtx)
	})
}

// aboutProjectRow 项目主页：链接全文 + 「打开项目主页」+「复制链接」。
//
// 链接同时显示全文：浏览器打不开（无默认浏览器 / 被策略拦住）时，用户还能抄走。
func aboutProjectRow(gtx layout.Context, th *material.Theme, f *settingsForm) layout.Dimensions {
	return f.fieldRow(gtx, th, i18n.T("ui.page.about.project_label"), func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				l := material.Body1(th, aboutProjectURL)
				l.Color = paperOf().accent
				return layout.Inset{Top: unit.Dp(8)}.Layout(gtx, l.Layout)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(paperButton(th, &f.aboutOpen, i18n.T("ui.page.about.open_project"), paperBtnPrimary, true)),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Left: unit.Dp(8)}.Layout(gtx,
								paperButton(th, &f.aboutCopy, i18n.T("ui.page.about.copy_link"), paperBtnSecondary, true))
						}),
					)
				})
			}),
		)
	})
}

// updateState 关于页版本检查的帧态（仅设置窗 goroutine 读写；res 是后台回投，带缓冲）。
//
// 与存储页扫描同一套规矩：检查走 goroutine（联网），结果按代数认领，帧循环不碰网络；
// 上一趟没回来时按钮画成不可用，连点由代数兜住。
type updateState struct {
	have   bool // 有过一次真实结果
	busy   bool // 有一趟在跑
	gen    int
	st     UpdateState
	status string // 结果文案（空 = 还没查过，显示说明那一行）
	err    bool
	res    chan updateOutcome
	check  widget.Clickable

	// 一键更新（U2）：勾选 = 允许替换程序本体；按钮只在勾选后可用。
	auto       widget.Bool
	autoSaved  bool // 上次写回配置的值（帧内比较，见 Events）
	installing bool
	installed  InstallState
	instStatus string
	instErr    bool
	installBtn widget.Clickable
}

// updateOutcome 后台一趟的回投（检查与安装共用一条通道，按 kind 区分）。
type updateOutcome struct {
	gen     int
	install bool
	st      UpdateState
	inst    InstallState
	err     error
}

// startUpdateCheck 交一趟后台检查。force=true 一定联网（用户主动点的按钮），false 走
// 实现的缓存周期（开关于页时顺手看一眼）。
func (f *settingsForm) startUpdateCheck(u *UI, force bool) {
	up := &f.upd
	if f.aboutUpdate == nil || up.busy {
		return
	}
	if up.res == nil {
		up.res = make(chan updateOutcome, 4)
	}
	up.busy = true
	up.gen++
	gen := up.gen
	mgr := f.aboutUpdate
	ch := up.res
	win := f.win // 在 UI goroutine 上取好：goroutine 里只调 Invalidate（本身并发安全）
	go func() {
		st, err := mgr.Check(context.Background(), force)
		ch <- updateOutcome{gen: gen, st: st, err: err}
		if win != nil {
			win.Invalidate()
		}
	}()
}

// startInstall 交一趟后台下载与暂存。下载几十 MB，绝不能进帧循环。
//
// 只看两个前置条件：开关已勾选、没有被挡住（带内嵌插件的构建根本不提供这个按钮）。
func (f *settingsForm) startInstall(u *UI) {
	up := &f.upd
	if f.aboutUpdate == nil || up.installing || !up.auto.Value {
		return
	}
	if up.res == nil {
		up.res = make(chan updateOutcome, 4)
	}
	up.installing = true
	up.gen++
	gen := up.gen
	mgr := f.aboutUpdate
	ch := up.res
	win := f.win
	go func() {
		inst, err := mgr.Install(context.Background())
		ch <- updateOutcome{gen: gen, install: true, inst: inst, err: err}
		if win != nil {
			win.Invalidate()
		}
	}()
}

// drainUpdateResult 帧首认领版本检查的回投。
func (f *settingsForm) drainUpdateResult() {
	up := &f.upd
	for {
		select {
		case out := <-up.res:
			up.busy, up.installing = false, false
			if out.gen != up.gen {
				continue // 过期结果：之后又发起过一趟
			}
			if out.install {
				if out.err != nil {
					up.instStatus, up.instErr = i18n.Tf("ui.page.about.install_failed", "err", out.err), true
					continue
				}
				if !out.inst.Staged {
					up.instStatus, up.instErr = i18n.T("ui.page.about.no_newer"), false
					continue
				}
				up.installed = out.inst
				up.instErr = false
				up.instStatus = i18n.Tf("ui.page.about.installed", "version", out.inst.Version)
				continue
			}
			up.st = out.st
			up.have = up.have || out.err == nil
			if out.err != nil {
				// 失败不抹掉上一次的结论：只说这次没查成。
				up.status, up.err = i18n.Tf("ui.page.about.check_failed", "err", out.err), true
				continue
			}
			up.err = false
			switch {
			case out.st.Dev:
				up.status = i18n.T("ui.page.about.check_dev")
			case out.st.Latest == "":
				up.status = i18n.T("ui.page.about.check_never")
			case out.st.Available:
				up.status = i18n.Tf("ui.page.about.check_new", "version", out.st.Latest)
			default:
				up.status = i18n.Tf("ui.page.about.check_latest", "version", out.st.Current)
			}
		default:
			return
		}
	}
}

// aboutUpdateRow 版本检查行：结果文案 + 说明 + 「检查更新」按钮。
//
// 未接线（Options.Update 为 nil）时整行只留一句「本机不检查」——发布源还没定的时候，
// 给一个点了没反应的按钮比不给入口更糟。
func aboutUpdateRow(gtx layout.Context, th *material.Theme, f *settingsForm) layout.Dimensions {
	up := &f.upd
	return f.fieldRow(gtx, th, i18n.T("ui.page.about.update_label"), func(gtx layout.Context) layout.Dimensions {
		lines := []layout.FlexChild{}
		text := up.status
		if text == "" {
			text = i18n.T("ui.page.about.check_never")
		}
		if up.busy {
			text = i18n.T("ui.page.about.checking")
		}
		lines = append(lines, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			l := material.Body1(th, text)
			l.Color = paperOf().text
			if up.err {
				l.Color = paperOf().danger
			}
			return layout.Inset{Top: unit.Dp(8)}.Layout(gtx, l.Layout)
		}))
		if up.have && !up.st.CheckedAt.IsZero() {
			lines = append(lines, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(2)}.Layout(gtx, paperNote(th,
					i18n.Tf("ui.page.about.checked_at", "time", up.st.CheckedAt.Local().Format("2006-01-02 15:04"))))
			}))
		}
		lines = append(lines, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, paperNote(th, aboutUpdateHint(f)))
		}))
		if f.aboutUpdate != nil {
			lines = append(lines, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(8)}.Layout(gtx, paperButton(th, &up.check, i18n.T("ui.page.about.check_update"), paperBtnSecondary, !up.busy))
			}))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, lines...)
	})
}

// aboutUpdateHint 说明句：这一版只提示，替换程序是用户的动作。
func aboutUpdateHint(f *settingsForm) string {
	if f.aboutUpdate == nil {
		return i18n.T("ui.page.about.update_unwired")
	}
	return i18n.T("ui.page.about.update_hint")
}

// aboutPluginsRow 内嵌插件警告：这份构建把插件编译进了二进制，换一个新的程序文件就等于
// 换掉插件集合。行只在有插件时出现（见 Rows）。
func aboutPluginsRow(gtx layout.Context, th *material.Theme, f *settingsForm) layout.Dimensions {
	return f.fieldRow(gtx, th, i18n.T("ui.page.about.plugins_label"), func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(8)}.Layout(gtx, material.Body1(th,
					strings.Join(f.aboutPlugins, i18n.T("ui.page.about.plugins_sep"))).Layout)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, paperNote(th,
					i18n.Tf("ui.page.about.plugins_warn", "n", len(f.aboutPlugins))))
			}),
		)
	})
}

// aboutAutoRow 一键更新开关。默认关：勾上等于「允许替换程序本体」，这句话就在勾选框下面。
func aboutAutoRow(gtx layout.Context, th *material.Theme, f *settingsForm) layout.Dimensions {
	up := &f.upd
	return f.fieldRow(gtx, th, i18n.T("ui.page.about.auto_label"), func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return material.CheckBox(th, &up.auto, i18n.T("ui.page.about.auto_check")).Layout(gtx)
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, paperNote(th, i18n.T("ui.page.about.auto_hint")))
			}),
		)
	})
}

// aboutInstallRow 「下载并安装」按钮 + 结果。未勾选不可用。
func aboutInstallRow(gtx layout.Context, th *material.Theme, f *settingsForm) layout.Dimensions {
	up := &f.upd
	return f.fieldRow(gtx, th, i18n.T("ui.page.about.install_label"), func(gtx layout.Context) layout.Dimensions {
		lines := []layout.FlexChild{
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return paperButton(th, &up.installBtn, i18n.T("ui.page.about.install_action"), paperBtnPrimary, up.auto.Value && !up.installing)(gtx)
				})
			}),
		}
		status := up.instStatus
		if up.installing {
			status = i18n.T("ui.page.about.installing")
		}
		if status != "" {
			lines = append(lines, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				l := material.Body2(th, status)
				l.Color = paperOf().text3
				if up.instErr {
					l.Color = paperOf().danger
				}
				return layout.Inset{Top: unit.Dp(6)}.Layout(gtx, l.Layout)
			}))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, lines...)
	})
}

// aboutStatusRow 打开 / 复制的就地反馈（失败红字，成功次要色）。
func aboutStatusRow(gtx layout.Context, th *material.Theme, f *settingsForm) layout.Dimensions {
	l := material.Body2(th, f.aboutStatus)
	l.Color = paperOf().text3
	if f.aboutErr {
		l.Color = paperOf().danger
	}
	return l.Layout(gtx)
}

// aboutHeroRow 图标 + 名字 + 一句话（不落卡：该行是页面的身份区，不是一行表单）。
func aboutHeroRow(gtx layout.Context, th *material.Theme, f *settingsForm) layout.Dimensions {
	side := gtx.Dp(aboutIconDp)
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Right: unit.Dp(16)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return aboutIcon(gtx, &f.aboutIcon, side)
			})
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					l := material.Label(th, paperTitleSp(th)*1.6, "Aquarius")
					l.Font.Weight = font.Bold
					l.Color = paperOf().text
					return l.Layout(gtx)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: unit.Dp(2)}.Layout(gtx, paperBody(th, aboutTagline()))
				}),
			)
		}),
	)
}

// 图标：内嵌 PNG 只解一次（sync.Once 之后源图只读，跨窗口安全）。
var (
	aboutIconOnce sync.Once
	aboutIconSrc  image.Image
)

// aboutIconCache 按（目标颜色，目标像素边长）缓存一档预缩放图（表单字段，本窗 goroutine
// 独占）。切换配色预设后同尺寸也要重算，不能串用上一套的图。
type aboutIconCache struct {
	px    int
	brand color.NRGBA
	op    paint.ImageOp
	has   bool
}

// aboutIconOp 取指定品牌色下 side 像素见方的图标（解码失败 → ok=false，退回纯色圆）。
//
// **不复用主窗的 logoImageOpFor**：那边缓存挂在包级、主窗与设置窗共用一把锁；设置窗
// 的表单字段自己缓存更贴合生命周期（表单销毁缓存即放），源图各自解一次（128×128，
// 代价可忽略）。
func aboutIconOp(c *aboutIconCache, side int, brand color.NRGBA) (paint.ImageOp, bool) {
	if side <= 0 || c == nil {
		return paint.ImageOp{}, false
	}
	aboutIconOnce.Do(func() {
		if len(assets.LogoPNG) == 0 {
			return
		}
		img, err := png.Decode(bytes.NewReader(assets.LogoPNG))
		if err != nil {
			return
		}
		aboutIconSrc = img
	})
	if aboutIconSrc == nil {
		return paint.ImageOp{}, false
	}
	if c.has && c.px == side && c.brand == brand {
		return c.op, true
	}
	c.px, c.brand = side, brand
	c.op = paint.NewImageOp(scaleBox(tintLogoRegion(aboutIconSrc, brand), image.Pt(side, side)))
	c.has = true
	return c.op, true
}

// aboutIcon 当前主题品牌色圆底 + 同色重着色图标（与主窗悬浮球同款观感）。
func aboutIcon(gtx layout.Context, c *aboutIconCache, side int) layout.Dimensions {
	if side <= 0 {
		return layout.Dimensions{}
	}
	box := image.Rect(0, 0, side, side)
	st := clip.UniformRRect(box, side/2).Push(gtx.Ops)
	brand := paperOf().brand // 一帧只取一次：底与图标同一快照
	paint.Fill(gtx.Ops, brand)
	if im, ok := aboutIconOp(c, side, brand); ok {
		im.Add(gtx.Ops)
		paint.PaintOp{}.Add(gtx.Ops) // ImageOp 只设材质，必须紧跟 PaintOp 才出图
	}
	st.Pop()
	return layout.Dimensions{Size: image.Pt(side, side)}
}
