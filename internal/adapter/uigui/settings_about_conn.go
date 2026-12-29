package uigui

// settings_about_conn.go 「关于」页的远程连接区（仅界面端角色注入 Connection 时出现）：
// 当前服务器与连接状态、断开/连接、重新连接、以及内联的「更换服务器」表单（地址 /
// 设备名 / 访问令牌）。数据与动作全走 Options.Connection 管理面，界面不碰网络。

import (
	"image/color"
	"strings"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget/material"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

// aboutConnRows 远程连接区的行计划（未接管理面 = 没有这一节）。
func aboutConnRows(f *settingsForm) []rowDesc {
	if f.connection == nil {
		return nil
	}
	rows := []rowDesc{
		sec(i18n.T("ui.page.about.section_conn")),
		{kind: rowConnInfo},
		{kind: rowConnActions},
	}
	if f.connEdit {
		rows = append(rows,
			rowDesc{kind: rowConnURL},
			rowDesc{kind: rowConnName},
			rowDesc{kind: rowConnToken},
			rowDesc{kind: rowConnEditBtns},
		)
	}
	if f.connStatus != "" {
		rows = append(rows, rowDesc{kind: rowConnStatus})
	}
	return rows
}

// aboutConnBody 远程连接区各行的渲染。
func (f *settingsForm) aboutConnBody(gtx layout.Context, th *material.Theme, kind rowKind) (layout.Dimensions, bool) {
	switch kind {
	case rowConnInfo:
		return f.connInfoRow(gtx, th), true
	case rowConnActions:
		return f.connActionsRow(gtx, th), true
	case rowConnURL:
		return f.fieldRow(gtx, th, i18n.T("ui.page.about.conn_url_label"),
			editorBox(th, &f.connURL, i18n.T("ui.page.about.conn_url_hint"))), true
	case rowConnName:
		return f.fieldRow(gtx, th, i18n.T("ui.page.about.conn_name_label"),
			editorBox(th, &f.connName, i18n.T("ui.page.about.conn_name_hint"))), true
	case rowConnToken:
		return f.fieldRow(gtx, th, i18n.T("ui.page.about.conn_token_label"),
			editorBox(th, &f.connToken, i18n.T("ui.page.about.conn_token_hint"))), true
	case rowConnEditBtns:
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(paperButton(th, &f.connApply, i18n.T("ui.page.about.conn_apply"), paperBtnPrimary, true)),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Left: unit.Dp(8)}.Layout(gtx,
					paperButton(th, &f.connCancel, i18n.T("ui.page.about.conn_cancel"), paperBtnSecondary, true))
			}),
		), true
	case rowConnStatus:
		l := material.Body2(th, f.connStatus)
		l.Color = paperOf().ok
		if f.connErr {
			l.Color = paperOf().danger
		}
		return l.Layout(gtx), true
	}
	return layout.Dimensions{}, false
}

// connInfoRow 连接信息：服务器地址 + 状态行 + 设备与令牌说明。
func (f *settingsForm) connInfoRow(gtx layout.Context, th *material.Theme) layout.Dimensions {
	snap := f.connection.Snapshot()
	pp := paperOf()
	state, stateCol := connStateText(snap)
	return f.fieldRow(gtx, th, i18n.T("ui.page.about.conn_label"), func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				l := material.Body1(th, snap.URL)
				l.Color = pp.text
				return layout.Inset{Top: unit.Dp(8)}.Layout(gtx, l.Layout)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				l := material.Body2(th, state)
				l.Color = stateCol
				return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, l.Layout)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				l := material.Label(th, paperNoteSp(th), i18n.Tf("ui.page.about.conn_device", "name", snap.Name, "id", snap.ClientID))
				l.Color = pp.text2
				return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, l.Layout)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				key := "ui.page.about.conn_token_unset"
				if snap.TokenSet {
					key = "ui.page.about.conn_token_set"
				}
				l := material.Label(th, paperNoteSp(th), i18n.T(key))
				l.Color = pp.text2
				return layout.Inset{Top: unit.Dp(2)}.Layout(gtx, l.Layout)
			}),
		)
	})
}

// connStateText 状态行文案与颜色。
func connStateText(snap ConnectionSnapshot) (string, color.NRGBA) {
	pp := paperOf()
	switch {
	case snap.Paused:
		return i18n.T("ui.page.about.conn_state_paused"), pp.text2
	case snap.Connected:
		return i18n.T("ui.page.about.conn_state_connected"), pp.ok
	case snap.LastError != "":
		return i18n.Tf("ui.page.about.conn_state_failed", "err", snap.LastError), pp.danger
	default:
		return i18n.T("ui.page.about.conn_state_connecting"), pp.text2
	}
}

// connActionsRow 三个动作按钮：断开/连接（随状态换字）、重新连接、更换服务器。
func (f *settingsForm) connActionsRow(gtx layout.Context, th *material.Theme) layout.Dimensions {
	snap := f.connection.Snapshot()
	toggleKey := "ui.page.about.conn_disconnect"
	if snap.Paused {
		toggleKey = "ui.page.about.conn_connect"
	}
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(paperButton(th, &f.connOpen, i18n.T(toggleKey), paperBtnSecondary, true)),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(8)}.Layout(gtx,
				paperButton(th, &f.connReconn, i18n.T("ui.page.about.conn_reconnect"), paperBtnSecondary, true))
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(8)}.Layout(gtx,
				paperButton(th, &f.connChange, i18n.T("ui.page.about.conn_change"), paperBtnSecondary, true))
		}),
	)
}

// aboutConnEvents 远程连接区的事件：断开/恢复、重连、展开/收起更换表单、提交。
func aboutConnEvents(gtx layout.Context, f *settingsForm) {
	if f.connection == nil {
		return
	}
	for f.connOpen.Clicked(gtx) {
		f.connection.SetPaused(!f.connection.Snapshot().Paused)
		f.connStatus, f.connErr = "", false
	}
	for f.connReconn.Clicked(gtx) {
		f.connection.Reconnect()
		f.connStatus, f.connErr = "", false
	}
	for f.connChange.Clicked(gtx) {
		if f.connEdit {
			f.connEdit = false
			continue
		}
		snap := f.connection.Snapshot()
		f.connEdit = true
		f.connURL.SetText(snap.URL)
		f.connName.SetText(snap.Name)
		f.connToken.SetText("")
		f.connStatus, f.connErr = "", false
	}
	for f.connCancel.Clicked(gtx) {
		f.connEdit = false
		f.connStatus, f.connErr = "", false
	}
	for f.connApply.Clicked(gtx) {
		url := strings.TrimSpace(f.connURL.Text())
		name := strings.TrimSpace(f.connName.Text())
		token := strings.TrimSpace(f.connToken.Text())
		if err := f.connection.SetServer(url, name, token); err != nil {
			f.connErr = true
			f.connStatus = i18n.Tf("ui.page.about.conn_save_failed", "err", err)
			continue
		}
		f.connEdit = false
		f.connErr = false
		f.connStatus = i18n.Tf("ui.page.about.conn_switched", "url", f.connection.Snapshot().URL)
	}
}
