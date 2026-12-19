package uigui

// settings_page_storage.go 「存储」页（BLOBGC）：附件库占了多少、谁在用、能清掉哪些。
//
// 背景：`attachments/` 只增不减——附件写进去之后没有界面能看谁占了多少，也清不掉不再被
// 引用的文件，磁盘无声增长，用户只有翻目录才发现。这一页只做三件事：报总量、按会话排行、
// 人工清一次无引用文件。
//
// 两条设计边界：
//   - **清理只删没有任何会话引用的文件**，判据与启动 GC 是同一份扫描（装配根的
//     scanAttachmentRefs）——两处判据不一致，迟早删掉还在用的字节；
//   - **不做自动清理、不做定时清理**：删文件不可逆，必须由人点，且执行前把「删几个、
//     释放多少」摆出来再确认一次。
//
// 扫描要逐会话读盘（几十毫秒到几秒），故一律走后台 goroutine、结果按代数认领，帧循环
// 不碰 IO（与历史窗的用量视图同一套规矩）。

import (
	"context"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// storageState 本页的帧态（仅设置窗 goroutine 读写；res 是后台回投，带缓冲）。
type storageState struct {
	usage port.AttachmentUsage
	have  bool // usage 是否已有一次真实结果
	asked bool // 是否已经自动扫过（进入本页只自动扫一次）
	busy  bool // 有一趟在跑

	// gen 发起代数：回投带回来时的代数，对不上就丢掉（用户连点两次、或清理后又扫）。
	gen int
	res chan storageOutcome

	// confirm 二次确认块是否展开（要删的东西不可恢复）。
	confirm bool
	status  string
	err     bool

	refresh widget.Clickable
	clean   widget.Clickable
	yes     widget.Clickable
	no      widget.Clickable
}

// storageOutcome 后台一趟的回投。
type storageOutcome struct {
	gen   int
	sweep bool
	usage port.AttachmentUsage
	res   port.AttachmentSweep
	err   error
}

// storagePage 「存储」页模块。
type storagePage struct{}

func (storagePage) Key() string { return "storage" }

func (storagePage) Rows(f *settingsForm) []rowDesc {
	st := &f.stor
	rows := []rowDesc{
		{kind: rowStorageTotal},
		{kind: rowStorageOrphan},
	}
	if st.have && st.usage.HeldFiles > 0 {
		rows = append(rows, rowDesc{kind: rowStorageHeld, text: i18n.Tf("ui.page.storage.held",
			"n", st.usage.HeldFiles, "size", logFileSize(st.usage.HeldBytes))})
	}
	rows = append(rows, rowDesc{kind: rowStorageNote})
	if f.storage == nil {
		return append(rows, rowDesc{kind: rowStorageEmpty, text: i18n.T("ui.common.unwired")})
	}
	// 动作与反馈跟汇总同屏：清理按钮在明细之后的话，短窗口里点开确认块会落在视口外，
	// 看上去像什么都没发生。
	rows = append(rows, rowDesc{kind: rowStorageAction})
	if st.confirm {
		rows = append(rows, rowDesc{kind: rowStorageConfirm})
	}
	if st.status != "" {
		rows = append(rows, rowDesc{kind: rowStorageStatus})
	}
	rows = append(rows, sec(i18n.T("ui.page.storage.section_sessions")))
	switch {
	case !st.have && st.busy:
		rows = append(rows, rowDesc{kind: rowStorageEmpty, text: i18n.T("ui.page.storage.scanning")})
	case !st.have:
		rows = append(rows, rowDesc{kind: rowStorageEmpty, text: i18n.T("ui.page.storage.idle")})
	case len(st.usage.Sessions) == 0:
		rows = append(rows, rowDesc{kind: rowStorageEmpty, text: i18n.T("ui.page.storage.no_sessions")})
	default:
		for i := range st.usage.Sessions {
			rows = append(rows, rowDesc{kind: rowStorageSession, field: i})
		}
	}
	rows = append(rows, sec(i18n.T("ui.page.storage.section_files")))
	if st.have {
		if len(st.usage.Entries) == 0 {
			rows = append(rows, rowDesc{kind: rowStorageEmpty, text: i18n.T("ui.page.storage.empty")})
		}
		for i := range st.usage.Entries {
			rows = append(rows, rowDesc{kind: rowStorageEntry, field: i})
		}
		if st.usage.Truncated {
			rows = append(rows, rowDesc{kind: rowStorageTruncated,
				text: i18n.Tf("ui.page.storage.truncated", "n", len(st.usage.Entries))})
		}
	}
	return rows
}

func (storagePage) Body(gtx layout.Context, th *material.Theme, f *settingsForm, rows []rowDesc, i int) (layout.Dimensions, bool) {
	st := &f.stor
	r := rows[i]
	switch r.kind {
	case rowStorageTotal:
		return f.fieldRow(gtx, th, i18n.T("ui.page.storage.total"), storageValue(th, st.totalText())), true
	case rowStorageOrphan:
		return f.fieldRow(gtx, th, i18n.T("ui.page.storage.orphan"), storageValue(th, st.orphanText())), true
	case rowStorageNote:
		return storageHint(i18n.T("ui.page.storage.note"), th)(gtx), true
	case rowStorageEmpty, rowStorageHeld, rowStorageTruncated:
		return storageHint(r.text, th)(gtx), true
	case rowStorageSession:
		if r.field < 0 || r.field >= len(st.usage.Sessions) {
			return layout.Dimensions{}, true
		}
		u := st.usage.Sessions[r.field]
		return storageLine(gtx, th, sessionTitle(u), i18n.Tf("ui.page.storage.session_meta",
			"size", logFileSize(u.Bytes), "n", u.Files)), true
	case rowStorageEntry:
		if r.field < 0 || r.field >= len(st.usage.Entries) {
			return layout.Dimensions{}, true
		}
		return storageEntryRow(gtx, th, st.usage.Entries[r.field]), true
	case rowStorageAction:
		return st.actionRow(gtx, th, f.storage != nil), true
	case rowStorageConfirm:
		return st.confirmRow(gtx, th), true
	case rowStorageStatus:
		l := material.Body2(th, st.status)
		l.Color = paperOf().text3
		if st.err {
			l.Color = paperOf().danger
		}
		return l.Layout(gtx), true
	}
	return layout.Dimensions{}, false
}

func (storagePage) Events(gtx layout.Context, u *UI, f *settingsForm) {
	st := &f.stor
	for st.refresh.Clicked(gtx) {
		f.startStorageScan(u, false)
	}
	for st.clean.Clicked(gtx) {
		switch {
		case f.storage == nil:
			// 按钮画成不可用，正常点不到；留着这条是为了穷举。
		case !st.have:
			st.status, st.err = i18n.T("ui.page.storage.idle"), false
		case st.usage.OrphanFiles == 0:
			st.status, st.err = i18n.T("ui.page.storage.clean_none"), false
		default:
			st.confirm, st.status = true, ""
		}
	}
	for st.no.Clicked(gtx) {
		st.confirm = false
	}
	for st.yes.Clicked(gtx) {
		st.confirm = false
		f.startStorageScan(u, true)
	}
}

// OnEnter 首次进入本页自动统计一次（去重：切走再回来不必重扫，要新数走「重新扫描」）。
func (storagePage) OnEnter(u *UI, f *settingsForm) {
	if f.storage == nil || f.stor.asked {
		return
	}
	f.startStorageScan(u, false)
}

// FirstEditor 本页没有可手输的字段，开窗不抢焦点。
func (storagePage) FirstEditor(*settingsForm) *widget.Editor { return nil }

// totalText / orphanText 两行汇总的取值：没有结果时留空，别写 0（0 是一个结论，没扫过不是）。
func (st *storageState) totalText() string {
	if !st.have {
		return ""
	}
	return i18n.Tf("ui.page.storage.value", "size", logFileSize(st.usage.Bytes), "n", st.usage.Files)
}

func (st *storageState) orphanText() string {
	if !st.have {
		return ""
	}
	return i18n.Tf("ui.page.storage.value", "size", logFileSize(st.usage.OrphanBytes), "n", st.usage.OrphanFiles)
}

// actionRow 页级动作：重新扫描 + 清理（有可清理项才点亮）。
func (st *storageState) actionRow(gtx layout.Context, th *material.Theme, wired bool) layout.Dimensions {
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return paperButton(th, &st.refresh, i18n.T("ui.page.storage.refresh"),
				paperBtnSecondary, wired && !st.busy)(gtx)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return paperButton(th, &st.clean, i18n.T("ui.page.storage.clean"),
					paperBtnSecondary, wired && !st.busy && st.usage.OrphanFiles > 0)(gtx)
			})
		}),
	)
}

// confirmRow 二次确认：先说出「删几个、释放多少」，再给两颗按钮。
// 「确认清理」用危险档配色——它是这一页唯一的不可逆动作。
func (st *storageState) confirmRow(gtx layout.Context, th *material.Theme) layout.Dimensions {
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return material.Body2(th, i18n.Tf("ui.page.storage.confirm",
				"n", st.usage.OrphanFiles, "size", logFileSize(st.usage.OrphanBytes))).Layout(gtx)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return paperButton(th, &st.yes, i18n.T("ui.page.storage.confirm_yes"),
							paperBtnDanger, !st.busy)(gtx)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return paperButton(th, &st.no, i18n.T("ui.page.storage.confirm_no"),
								paperBtnSecondary, true)(gtx)
						})
					}),
				)
			})
		}),
	)
}

// startStorageScan 交一趟后台扫描（sweep=true 时先清理再重扫，清理后页面直接显示新数）。
//
// 同一时刻只跑一趟：逐会话读盘叠着跑只会互相拖慢，而最新那趟的结果才是要的。上一趟
// 还在跑时点按钮直接忽略（按钮本身也画成不可用，这里兜超时点击）。
func (f *settingsForm) startStorageScan(u *UI, sweep bool) {
	st := &f.stor
	if f.storage == nil || st.busy {
		return
	}
	if st.res == nil {
		st.res = make(chan storageOutcome, 4)
	}
	st.asked = true
	st.busy = true
	st.gen++
	gen := st.gen
	admin := f.storage
	ch := st.res
	win := f.win // 在 UI goroutine 上取好：goroutine 里只调 Invalidate（本身并发安全）
	go func() {
		out := storageOutcome{gen: gen, sweep: sweep}
		if sweep {
			out.res, out.err = admin.Sweep(context.Background())
		}
		if out.err == nil {
			out.usage, out.err = admin.Usage(context.Background())
		}
		ch <- out // 缓冲 4：同时最多一趟在跑，且窗关了也只是留在缓冲里
		if win != nil {
			win.Invalidate()
		}
	}()
}

// drainStorageResults 帧首认领本页的后台回投。
func (f *settingsForm) drainStorageResults() {
	st := &f.stor
	for {
		select {
		case out := <-st.res:
			st.busy = false
			if out.gen != st.gen {
				continue // 过期结果：之后又发起过一趟
			}
			if out.err != nil {
				st.status, st.err = i18n.Tf("ui.page.storage.scan_failed", "err", out.err), true
				if out.sweep {
					st.status = i18n.Tf("ui.page.storage.clean_failed", "err", out.err)
				}
				continue
			}
			st.usage, st.have = out.usage, true
			if out.sweep {
				st.status, st.err = i18n.Tf("ui.page.storage.done",
					"n", out.res.Files, "size", logFileSize(out.res.Bytes)), false
			} else {
				st.status, st.err = "", false
			}
		default:
			return
		}
	}
}

// storageValue 汇总行的值：正文，起点跟标签列对齐（两行数值等宽起步，比右对齐好扫）。
// 还没扫过时留空——0 是一个结论，没扫过不是。
func storageValue(th *material.Theme, text string) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		if text == "" {
			return layout.Dimensions{}
		}
		return material.Body1(th, text).Layout(gtx)
	}
}

// storageLine 一行「左边名字、右边一串数」：按会话与明细两段共用这一种排版。
func storageLine(gtx layout.Context, th *material.Theme, name, meta string) layout.Dimensions {
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return material.Body1(th, name).Layout(gtx)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				l := material.Body2(th, meta)
				l.Color = paperOf().text3
				return l.Layout(gtx)
			})
		}),
	)
}

// storageEntryRow 明细一行：上行文件名，下行「大小 · 类型 · 首次引用（或未引用）」。
// 两行是因为窄窗里三者挤成一行时，最先被吃掉的总是名字。
func storageEntryRow(gtx layout.Context, th *material.Theme, e port.AttachmentUsageEntry) layout.Dimensions {
	name := e.Name
	if name == "" {
		name = hashPrefix(e.Hash) // 无引用的文件没有名字，用哈希前缀认人
	}
	kind := e.MIME
	if kind == "" {
		kind = i18n.T("ui.page.storage.kind_unknown")
	}
	meta := i18n.Tf("ui.page.storage.entry_no_ref", "type", kind)
	if e.Sessions > 0 {
		meta = i18n.Tf("ui.page.storage.entry_meta", "type", kind,
			"at", e.FirstRef.Local().Format("2006-01-02 15:04"))
	}
	// 大小放上行右端（与「按会话」同一列），类型与首次引用留下行——窄窗里挤成一行时，
	// 最先被吃掉的总是文件名。
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return storageLine(gtx, th, name, logFileSize(e.Size))
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			l := material.Body2(th, meta)
			l.Color = paperOf().text3
			return l.Layout(gtx)
		}),
	)
}

// hashPrefix 哈希的前 12 位（够认、又不撑破一行）；残缺的哈希原样给。
func hashPrefix(h string) string {
	if len(h) <= 12 {
		return h
	}
	return h[:12] + "…"
}

// storageHint 说明段（不落卡）：小一号、退一档颜色。
func storageHint(text string, th *material.Theme) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		l := material.Body2(th, text)
		l.Color = paperOf().text3
		return l.Layout(gtx)
	}
}

// sessionTitle 排行榜上的会话名：空标题给一句占位（未命名会话在列表里也是这么显示的）。
func sessionTitle(u port.AttachmentUsageSession) string {
	if u.Title != "" {
		return u.Title
	}
	return i18n.T("ui.settings.form.unnamed")
}
