package uigui

// rowmemo.go 转写行排版的跨帧记忆（PERF）：上下文变长后主窗掉帧，根因是每帧都要把
// 整段历史重排一遍——量高要真实排版（measureRow 里逐块组装文字），绘制要录宏。
// 定稿块文本不可变，同一（块、宽、字号、主题）的排版结果跨帧稳定，命中就只取尺寸
// 与键几何。
//
// 绘制宏不进缓存：宏里带着录制时的选区高亮与 Selectable 的事件注册，跨帧重放会让
// 高亮冻在旧跨度上。可见行本来就要出宏，那条路径照旧真排版。
//
// 哪些块进来：只有纯内容驱动、没有开合状态的块（用户气泡、助手正文、提示/错误/
// 系统行）。思考、注入、命令、确认、工具 chip、Turn 摘要的行高随交互态变，状态一旦
// 漏在键外就是一张错的行高——这几类不进缓存，它们折叠态本来就只是一行。

import (
	"image"
	"image/color"

	"gioui.org/layout"
)

// rowMemoKey 一条转写行排版结果的全部输入。文本即内容本身（定稿块不可变，字符串
// 相等比较即命中）；imgs 只取张数——缩略图是固定方图，图内容不影响行高。
type rowMemoKey struct {
	kind blockKind
	bi   int
	w    int
	text string // 正文即文本的块（user / 提示 / 错误 / 系统行）
	raw  string // 助手块：正文在 md 里，原文只作内容标识
	mdN  int
	imgs int
	sp   int32    // 字号（th.TextSize ×100 取整，避免浮点比较）
	pal  *palette // 主题快照指针：换主题即换指针（applyTheme 每次 Store 新副本）
}

// rowMemo 一次排版的产物：尺寸、内衬、样式与键几何（偏移相对行内容原点）。
type rowMemo struct {
	dims   image.Point
	bg     color.NRGBA
	radius int
	padX   int
	padY   int
	right  bool
	center bool
	keys   []selKeyGeom
}

// rowCacheLimit 记忆条数上限：超出整表清空。被淘汰的多半是早已滚出很远的行，重排
// 一次的代价等同首帧，不值得每帧维护访问序（LRU 的簿记比它省下的还贵）。
const rowCacheLimit = 4096

// rowCache 排版记忆表（主窗事件循环独占）。
type rowCache struct {
	m map[rowMemoKey]*rowMemo
}

// memoKey 该条目能否进记忆，以及它的键。返回 false 走真排版。
func (u *UI) memoKey(it blockView, w int) (rowMemoKey, bool) {
	if it.live || it.anim || u.revealQuiet || u.th == nil {
		return rowMemoKey{}, false
	}
	switch it.kind {
	case blockUser, blockAssistant, blockPlain, blockNotice, blockError, blockSystem:
	default:
		return rowMemoKey{}, false
	}
	// 主题快照指针当版本号：换主题即换指针（applyTheme 每次 Store 新副本）。未预存时
	// 先落一份当前令牌——否则这一路永远不命中，等于白做。
	pal := u.pal.Load()
	if pal == nil {
		p := tok()
		pal = &p
		u.pal.Store(pal)
	}
	return rowMemoKey{
		kind: it.kind, bi: it.bi, w: w, text: it.text, raw: it.raw,
		mdN: len(it.md), imgs: len(it.imgs),
		sp: int32(u.th.TextSize * 100), pal: pal,
	}, true
}

// measureMemo 量期入口：命中就只取缓存的尺寸与键几何，未命中才真排版并记账。
// 命中行的 measuredRow 不带宏（txt 为零值），绘制前由 transcript 补一次真排版。
func (u *UI) measureMemo(gtx layout.Context, it blockView, w int, rs *rowSel) measuredRow {
	key, ok := u.memoKey(it, w)
	if !ok {
		return u.measureRow(gtx, it, w, rs)
	}
	if m, hit := u.rowMemo.m[key]; hit {
		rs.keys = m.keys // 只读：writeKeyRects 不写 rs.keys，重排会换掉整个切片头
		return measuredRow{
			dims: m.dims, bg: m.bg, radius: m.radius,
			padX: m.padX, padY: m.padY, right: m.right, center: m.center,
			sel: rs, memo: true,
		}
	}
	mr := u.measureRow(gtx, it, w, rs)
	u.rowMemoPut(key, mr, rs)
	return mr
}

// rowMemoPut 记下一条排版结果（键几何浅拷贝：行盒与文本由 note 新建，不会原位改）。
func (u *UI) rowMemoPut(key rowMemoKey, mr measuredRow, rs *rowSel) {
	if u.rowMemo.m == nil {
		u.rowMemo.m = map[rowMemoKey]*rowMemo{}
	}
	if len(u.rowMemo.m) >= rowCacheLimit {
		u.rowMemo.m = map[rowMemoKey]*rowMemo{}
	}
	u.rowMemo.m[key] = &rowMemo{
		dims: mr.dims, bg: mr.bg, radius: mr.radius,
		padX: mr.padX, padY: mr.padY, right: mr.right, center: mr.center,
		keys: append([]selKeyGeom(nil), rs.keys...),
	}
}
