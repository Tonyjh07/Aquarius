package uigui

// connect_window.go 启动期「连接到服务器」独立窗（界面端角色没有 -connect 且本地没有
// 保存的连接时打开）：地址、设备名与访问令牌。复用设置窗的字段行与纸面样式；
// 校验回调由装配根注入（与 --connect、关于页共用同一份地址规则）。

import (
	"image"
	"strings"
	"sync"

	"gioui.org/app"
	"gioui.org/io/key"
	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

// connectWin 连接窗几何（dp）。
const (
	connectWinW = 480
	connectWinH = 380
)

// connectForm 连接窗的表单状态（仅本窗 goroutine 读写）。
type connectForm struct {
	url, name, token widget.Editor
	connect, quit    widget.Clickable
	check            func(string) (string, error)
	done             func(ConnectOutcome)
	status           string
	err              bool
	focused          bool
}

// newConnectForm 按预填值构造表单（URL / 设备名 / 令牌取命令行与环境变量给的值）。
func newConnectForm(req ConnectRequest, done func(ConnectOutcome)) *connectForm {
	f := &connectForm{check: req.Check, done: done}
	f.url.SingleLine, f.name.SingleLine, f.token.SingleLine = true, true, true
	f.token.Mask = '•'
	f.url.SetText(strings.TrimSpace(req.URL))
	f.name.SetText(strings.TrimSpace(req.Name))
	f.token.SetText(strings.TrimSpace(req.Token))
	return f
}

// submit 校验并提交：成功后关窗返回给装配根；失败把原因写在窗内状态行。
func (f *connectForm) submit() {
	raw := strings.TrimSpace(f.url.Text())
	if raw == "" {
		f.status, f.err = i18n.T("remote.connect.err_empty"), true
		return
	}
	norm := raw
	if f.check != nil {
		v, err := f.check(raw)
		if err != nil {
			f.status, f.err = err.Error(), true
			return
		}
		norm = v
	}
	if f.done != nil {
		f.done(ConnectOutcome{OK: true, URL: norm, Name: strings.TrimSpace(f.name.Text()), Token: strings.TrimSpace(f.token.Text())})
	}
}

// connectFrame 连接窗单帧（常规窗形态：窗体面铺底；灰底 + 白面圆角面板）。
func connectFrame(gtx layout.Context, th *material.Theme, f *connectForm) layout.Dimensions {
	for f.connect.Clicked(gtx) {
		f.submit()
	}
	for f.quit.Clicked(gtx) {
		if f.done != nil {
			f.done(ConnectOutcome{})
		}
	}
	if !f.focused {
		f.focused = true
		gtx.Execute(key.FocusCmd{Tag: &f.url})
	}
	pp := paperOf()
	return layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			size := gtx.Constraints.Max
			paint.FillShape(gtx.Ops, pp.sunken, clip.Rect(image.Rectangle{Max: size}).Op())
			return layout.Dimensions{Size: size}
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			return layout.UniformInset(unit.Dp(14)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Background{}.Layout(gtx,
					func(gtx layout.Context) layout.Dimensions {
						r := image.Rectangle{Max: gtx.Constraints.Min}
						paperCard(gtx, pp, r, gtx.Dp(unit.Dp(pp.rWin)), pp.card)
						return layout.Dimensions{Size: r.Max}
					},
					func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return layout.Inset{Top: unit.Dp(20), Bottom: unit.Dp(12), Left: unit.Dp(20), Right: unit.Dp(20)}.Layout(gtx,
									func(gtx layout.Context) layout.Dimensions {
										return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
											layout.Rigid(paperTitle(th, i18n.T("ui.connect.title"))),
											layout.Rigid(func(gtx layout.Context) layout.Dimensions {
												l := material.Label(th, paperNoteSp(th), i18n.T("ui.connect.subtitle"))
												l.Color = pp.text2
												return layout.Inset{Top: unit.Dp(6)}.Layout(gtx, l.Layout)
											}),
										)
									})
							}),
							layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
								return layout.Inset{Left: unit.Dp(20), Right: unit.Dp(20)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											return fieldRow(gtx, th, i18n.T("ui.connect.url_label"), editorBox(th, &f.url, i18n.T("ui.connect.url_hint")))
										}),
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											return layout.Inset{Top: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
												return fieldRow(gtx, th, i18n.T("ui.connect.name_label"), editorBox(th, &f.name, i18n.T("ui.connect.name_hint")))
											})
										}),
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											return layout.Inset{Top: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
												return fieldRow(gtx, th, i18n.T("ui.connect.token_label"), editorBox(th, &f.token, i18n.T("ui.connect.token_hint")))
											})
										}),
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											return layout.Inset{Top: unit.Dp(10)}.Layout(gtx, paperNote(th, i18n.T("ui.connect.note")))
										}),
									)
								})
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								if f.status == "" {
									return layout.Dimensions{}
								}
								l := material.Body2(th, f.status)
								l.Color = pp.danger
								return layout.Inset{Left: unit.Dp(20), Right: unit.Dp(20), Bottom: unit.Dp(6)}.Layout(gtx, l.Layout)
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return layout.Inset{Left: unit.Dp(20), Right: unit.Dp(20), Top: unit.Dp(8), Bottom: unit.Dp(16)}.Layout(gtx,
									func(gtx layout.Context) layout.Dimensions {
										return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
											layout.Rigid(paperButton(th, &f.quit, i18n.T("ui.connect.quit"), paperBtnSecondary, true)),
											layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
												return layout.Dimensions{Size: gtx.Constraints.Min}
											}),
											layout.Rigid(paperButton(th, &f.connect, i18n.T("ui.connect.connect"), paperBtnPrimary, true)),
										)
									})
							}),
						)
					},
				)
			})
		}),
	)
}

// RunConnectWindow 打开独立的「连接到服务器」窗（阻塞至提交或关闭）。
func RunConnectWindow(req ConnectRequest) (ConnectOutcome, error) {
	plat := newPlatform(Options{Theme: req.Theme, ThemePreset: req.ThemePreset}, true)
	p := resolvePaletteFor(req.ThemePreset, req.Theme, plat.DarkMode())
	activeTokens.Store(&p)
	applyPaper(resolvePaperFor(req.ThemePreset, req.Theme, p.isDark()))
	th := newTheme(plat.SystemFontCandidates(), plat.SymbolFontCandidates())
	th.Palette.Fg, th.Palette.Bg = p.fg, p.bg

	w := new(app.Window)
	var outcome ConnectOutcome
	var once sync.Once
	done := func(out ConnectOutcome) {
		once.Do(func() {
			outcome = out
			w.Perform(system.ActionClose)
		})
	}
	f := newConnectForm(req, done)
	w.Option(
		app.Title(i18n.T("ui.connect.title")),
		app.Size(unit.Dp(connectWinW), unit.Dp(connectWinH)),
		app.MinSize(unit.Dp(400), unit.Dp(340)),
		app.Decorated(true),
	)
	var ops op.Ops
	for {
		ev := w.Event()
		switch e := ev.(type) {
		case app.FrameEvent:
			gtx := app.NewContext(&ops, e)
			connectFrame(gtx, th, f)
			e.Frame(&ops)
		case app.DestroyEvent:
			return outcome, e.Err
		}
	}
}
