package uigui

// history_trash.go 历史窗左栏的回收站视图（TRASHUI，D389）。
//
// 为什么是在左栏换一列而不是另开一窗：回收站里的条目是**会话**——恢复之后它就回到左栏的
// 会话列表里，用户的眼睛已经在那里了；另开一窗要来回捕两处。同理也不做「回收站页签」：
// 左栏一列一次只表达一种语义（会话 / 搜索结果 / 回收站），换态比叠层清楚。
//
// 数据面是 app 发布的只读快照（port.TrashLister）：本窗每帧读，恢复、彻底删除、清空都由
// 内核做完后重发快照——壳里不删文件、不维护条目（铁律 5）。
//
// 三个动作都只投命令：
//   - 「恢复」 = `/trash restore <id>`（不确认：恢复是安全方向，错了再删）；
//   - 「彻底删除」 = `/trash delete <id>`（内核二次确认，删掉不可逆）；
//   - 「清空」 = `/trash empty`（内核二次确认，句子里带条数）。
//
// 占用只报数、不代删（D389）：超过阈值在列表底部提示一句「建议清理」，静默删数据比占空间
// 更糟——这与 `/trash` 命令面的姿态一致。

import (
	"image"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

const (
	// histTrashColumnDp 回收站视图左栏宽度：删除时间加两颗行内动作钮，200dp 里放不下。
	histTrashColumnDp unit.Dp = 260
	// histTrashWarnCount / histTrashWarnBytes 占用提示阈值（D389）：条数或字节任一超过就
	// 在底部提示一句清理建议。阈值只决定「说不说」，不触发任何删除。
	histTrashWarnCount = 20
	histTrashWarnBytes = 200 << 20
)

// trashRowBtns 回收站一行的两颗动作钮（按行序缓存，同会话行规则）。
type trashRowBtns struct {
	restore, purge widget.Clickable
}

// enterTrash 进回收站视图：左栏一列只有一种语义，故先退出选择态、清掉搜索查询。
func (st *historyState) enterTrash() {
	st.trashOn = true
	st.usage.on = false // 右栏回关系图：回收站里的条目还没被选中，谈不上「它的用量」
	st.exitSelMode()
	if st.searchActive() {
		st.clearSearch()
	}
}

// exitTrash 回会话列表。
func (st *historyState) exitTrash() {
	st.trashOn = false
}

// trashRowAt 第 i 行的动作钮 get-or-create（按行序缓存）。
func (st *historyState) trashRowAt(i int) *trashRowBtns {
	for len(st.trashActs) <= i {
		st.trashActs = append(st.trashActs, trashRowBtns{})
	}
	return &st.trashActs[i]
}

// dispatchTrash 回收站视图的点击：先收两颗行内钮，再收「返回」与「清空」。
// 顺序与 `dispatch` 里「✕」先收同一理由：不依赖命中链细节，将来排版挪动也不会
// 一次点击既恢复又删除。
func (st *historyState) dispatchTrash(u *UI, gtx layout.Context) {
	for i := 0; i < len(st.trashRows) && i < len(st.trashActs); i++ {
		btns := st.trashRowAt(i)
		switch {
		case btns.restore.Clicked(gtx):
			postCommand(u, uiCmdTrash, "restore", string(st.trashRows[i].ID))
			return
		case btns.purge.Clicked(gtx):
			postCommand(u, uiCmdTrash, "delete", string(st.trashRows[i].ID))
			return
		}
	}
	if st.btnTrashBack.Clicked(gtx) {
		st.exitTrash()
		return
	}
	if st.btnTrashEmpty.Clicked(gtx) {
		postCommand(u, uiCmdTrash, "empty")
	}
}

// histTrashColumn 回收站视图：标题行 → 条目列表 → 占用与清空。
func histTrashColumn(gtx layout.Context, th *material.Theme, _ *UI, st *historyState) layout.Dimensions {
	return layout.UniformInset(unit.Dp(8)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return histTrashHeader(gtx, th, st)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return st.trashEntries(gtx, th)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return st.trashFoot(gtx, th)
			}),
		)
	})
}

// histTrashHeader 回收站标题行：「回收站」标签 + 「返回」+ 收起左栏。
func histTrashHeader(gtx layout.Context, th *material.Theme, st *historyState) layout.Dimensions {
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			l := material.Label(th, paperMicroSp(th), i18n.T("ui.history.trash"))
			l.Font.Weight = font.Bold
			l.Color = paperOf().text3
			return l.Layout(gtx)
		}),
		layout.Flexed(1, layout.Spacer{}.Layout),
		layout.Rigid(histTextBtn(th, &st.btnTrashBack, i18n.T("ui.history.trash_back"))),
		layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
		layout.Rigid(histGlyphBtn(th, &st.btnLeft, "◀")),
	)
}

// trashEntries 条目列表；一条都没有时居中一句空态（回收站是空的不是错误，不报因）。
func (st *historyState) trashEntries(gtx layout.Context, th *material.Theme) layout.Dimensions {
	if len(st.trashRows) == 0 {
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			l := material.Label(th, paperNoteSp(th), i18n.T("ui.history.trash_blank"))
			l.Color = paperOf().text3
			return l.Layout(gtx)
		})
	}
	return st.trashList.Layout(gtx, len(st.trashRows), func(gtx layout.Context, i int) layout.Dimensions {
		return st.trashRow(gtx, th, i)
	})
}

// trashRow 一条回收站条目：标题 + 「恢复」/ 「N 条 · 删除于 …」+「彻底删除」，行底一条分隔线。
//
// 行本身**不取事件**：回收站里只有恢复与彻底删除两个动作，让整行也能点等于替用户在两个
// 方向里选一个——「点一下行」既可能被读成恢复，也可能被读成删除。
func (st *historyState) trashRow(gtx layout.Context, th *material.Theme, i int) layout.Dimensions {
	e := st.trashRows[i]
	title := e.Title
	if title == "" {
		title = i18n.T("ui.history.new_session")
	}
	meta := i18n.Tf("ui.history.trash_meta", "n", e.MessageN, "when", e.DeletedAt.Format("01-02 15:04"))
	btns := st.trashRowAt(i)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(2), Left: unit.Dp(2), Right: unit.Dp(2)}.
				Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							l := material.Label(th, paperNoteSp(th), title)
							l.Color = paperOf().text
							l.Font.Weight = font.Bold
							l.MaxLines = 1
							return l.Layout(gtx)
						}),
						layout.Rigid(histTextBtn(th, &btns.restore, i18n.T("ui.history.trash_restore"))),
					)
				})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Bottom: unit.Dp(6), Left: unit.Dp(2), Right: unit.Dp(2)}.
				Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							l := material.Label(th, paperMicroSp(th), meta)
							l.Color = paperOf().text3
							l.MaxLines = 1
							return l.Layout(gtx)
						}),
						layout.Rigid(histDangerBtn(th, &btns.purge, i18n.T("ui.history.trash_purge"))),
					)
				})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			h := gtx.Dp(1)
			paint.FillShape(gtx.Ops, paperOf().hairline,
				clip.Rect(image.Rectangle{Max: image.Pt(gtx.Constraints.Max.X, h)}).Op())
			return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, h)}
		}),
	)
}

// trashFoot 列表底部：占用（条数 + 字节）与「清空」；超过阈值再补一句清理提示。
func (st *historyState) trashFoot(gtx layout.Context, th *material.Theme) layout.Dimensions {
	n := len(st.trashRows)
	if n == 0 {
		return layout.Dimensions{}
	}
	var bytes int64
	for _, e := range st.trashRows {
		bytes += e.Bytes
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			// 与列表底缘留一档：滚动列表的最后一行会被裁在底缘，占用行紧贴着读成同一行。
			return layout.Inset{Top: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						l := material.Label(th, paperMicroSp(th),
							i18n.Tf("ui.history.trash_size", "n", n, "size", logFileSize(bytes)))
						l.Color = paperOf().text3
						l.MaxLines = 1
						return l.Layout(gtx)
					}),
					layout.Rigid(histDangerBtn(th, &st.btnTrashEmpty, i18n.T("ui.history.trash_empty_btn"))),
				)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if !trashFull(n, bytes) {
				return layout.Dimensions{}
			}
			return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				l := material.Label(th, paperMicroSp(th), i18n.T("ui.history.trash_warn"))
				l.Color = paperOf().warn
				l.MaxLines = 2
				return l.Layout(gtx)
			})
		}),
	)
}

// trashFull 是否已到清理提示阈值（条数或字节任一超过）。
func trashFull(n int, bytes int64) bool {
	return n > histTrashWarnCount || bytes > histTrashWarnBytes
}

// histDangerBtn 危险动作文字钮（「彻底删除」「清空」）：与文字小钮同款外壳，颜色取危险色。
// 回收站里这两个动作不可逆，不该和「恢复」长得一样——两个钮一左一右一黑一红，读得出方向。
func histDangerBtn(th *material.Theme, c *widget.Clickable, label string) layout.Widget {
	return histChromeBtn(c, func(gtx layout.Context) layout.Dimensions {
		l := material.Caption(th, label)
		l.Color = paperOf().danger
		return l.Layout(gtx)
	})
}
