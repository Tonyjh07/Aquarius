package uigui

// history_usage.go 历史窗右栏的用量视图（USAGEUI，P4-7）：这段对话花了多少、本月花了多少、
// 各 provider 各花了多少。
//
// 为什么在右栏而不在主窗：主窗是窄窗，一列数字加两段说明放不进去；而右栏本来就一直在
// 显示「这条会话长什么样」，把关系图换成账目是同一位置的另一种读法——左栏点另一条会话，
// 账目跟着换（会话行），不必为看一条会话的花费再开一个入口。
//
// **统计只在 app 一处做**（`port.UsageReader`；`/cost` 与这里同一套口径），界面只呈现。
// 这个调用会逐会话读盘，故本窗把它放在后台 goroutine 里、结果按序号认领——帧循环不碰 IO
// （与搜索同一套规矩）。
//
// 重取时机：打开视图、切会话、这条会话的用量变了（事实快照的 SumIn/SumOut 变化）、跨月。
// 别的会话在本进程外被改（多开一个窗口）不会自己进来——标题行有一颗「刷新」。
//
// 金额位：整组一次都没折算过（单价未配置）时写「未折算」而不是 $0.0000——「没填」不等于
// 「免费」（D205），与 `/cost` 的 costPrice 同一条规则。

import (
	"context"
	"image/color"
	"strconv"
	"strings"
	"sync"
	"time"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// usageRowHead / usageRowLine / usageRowBlank 视图里的一行是什么。
const (
	usageRowHead  = iota // 小节标题（本会话 / 本月累计 / 按 provider）
	usageRowLine         // 一行账（name 空 = 小节自己的合计；非空 = 一个 provider）
	usageRowBlank        // 分项表为空时的说明
)

// usageTTLDp 明细行给 TTL 括号的最小宽度（见 usageDetail）：再窄就只写总量。
const usageTTLDp unit.Dp = 360

// histUsageReply 后台汇总的回投（seq = 发起时的序号，用来丢弃过期结果）。
type histUsageReply struct {
	seq  int
	snap port.UsageSnapshot
	err  error
}

// histUsageState 用量视图的帧态（除 mu 保护的 busy/reply 外，仅历史窗 goroutine 读写）。
type histUsageState struct {
	on   bool
	snap port.UsageSnapshot
	have bool
	// key 已发起汇总的键（会话 + 用量 + 月）；空 = 还没发过。
	key string
	seq int
	// failed 上一次汇总失败：数字还是旧的，脚注要说清，不能假装是最新的。
	failed bool
	// list 行表滚动位（切会话时不清：同一列数字，位置感比「从头上再看一遍」有用）。
	list widget.List

	// 跨 goroutine：busy = 有 worker 在跑；reply = 最近一次回投（帧首认领后清空）。
	mu    sync.Mutex
	busy  bool
	reply histUsageReply
}

// usageRow 视图一行的绘制参数。
type usageRow struct {
	kind  int
	label string          // 小节标题或 provider 名（未归属已翻成文案）
	g     port.UsageGroup // 账行 / 合计行的数
}

// usageKey 发起键：会话 + 这条会话已用量 + 月份。三者任一变了才值得再读一遍盘；
// 只有秒在走则不必（视图里的数字不按秒变）。
func usageKey(id conversation.ID, f port.SessionFacts, now time.Time) string {
	return string(id) + "|" + strconv.Itoa(f.SumIn) + "|" + strconv.Itoa(f.SumOut) +
		"|" + now.Local().Format("2006-01")
}

// syncUsage 帧首同步：认领回投，必要时交一趟后台汇总。
func (st *historyState) syncUsage(gtx layout.Context, u *UI) {
	us := &st.usage
	if !us.on || u.opts.Usage == nil {
		return
	}
	us.mu.Lock()
	reply := us.reply
	us.reply = histUsageReply{}
	busy := us.busy
	us.mu.Unlock()
	if reply.seq != 0 && reply.seq == us.seq {
		busy = false
		if reply.err == nil {
			us.snap, us.have, us.failed = reply.snap, true, false
		} else {
			us.failed = true // 数字保留上一版：显示上一次的真实，比清空更接近真相
		}
	}
	if busy {
		return
	}
	f := port.SessionFacts{}
	if u.opts.Status != nil {
		f = u.opts.Status().Facts
	}
	key := usageKey(conversation.ID(f.ConvID), f, gtx.Now)
	if key == us.key {
		return
	}
	us.key = key
	st.startUsage(u, key, conversation.ID(f.ConvID))
}

// startUsage 交一趟后台汇总。同一时刻只跑一趟：逐会话读盘叠着跑只会互相拖慢，而最新
// 那趟的结果才是要的。
func (st *historyState) startUsage(u *UI, key string, id conversation.ID) {
	us := &st.usage
	us.seq++
	seq := us.seq
	inval := st.inval
	us.mu.Lock()
	us.busy = true
	us.mu.Unlock()
	go func() {
		snap, err := u.opts.Usage.Usage(context.Background(), id)
		us.mu.Lock()
		us.reply = histUsageReply{seq: seq, snap: snap, err: err}
		us.busy = false
		us.mu.Unlock()
		if inval != nil {
			inval()
		}
	}()
}

// reloadUsage 标题行「刷新」：清掉发起键，下一帧重新取。
func (st *historyState) reloadUsage() {
	st.usage.key = ""
}

// usageRows 视图的行表：两段合计 + 一段分项。分项为空时补一行说明（不是错误，是没有）。
func (st *historyState) usageRows() []usageRow {
	us := &st.usage
	rows := []usageRow{
		{kind: usageRowHead, label: i18n.T("ui.usage.session")},
		{kind: usageRowLine, g: us.snap.Session},
		{kind: usageRowHead, label: i18n.T("ui.usage.month")},
		{kind: usageRowLine, g: us.snap.Month},
		{kind: usageRowHead, label: i18n.T("ui.usage.providers")},
	}
	if len(us.snap.Providers) == 0 {
		return append(rows, usageRow{kind: usageRowBlank})
	}
	for _, g := range us.snap.Providers {
		name := g.Key
		if name == "" {
			name = i18n.T("ui.usage.unowned")
		}
		rows = append(rows, usageRow{kind: usageRowLine, label: name, g: g})
	}
	return rows
}

// usageMoney 金额位：一次都没折算过就写「未折算」（D205：没填不等于免费）。
//
// 多币种各写各的、用 `+` 连（D392）：同一段账里混着两家不同币种的报价时，合计成一
// 个数就是错的，而汇率不在这层算。单币种时视觉与原来完全一致（`$0.0321`）。
func usageMoney(g port.UsageGroup) string {
	if g.Calls == 0 {
		return fmtMoney(0, port.CurrencyUSD)
	}
	if len(g.Money) == 0 {
		if g.Uncosted > 0 {
			return i18n.T("ui.usage.uncosted")
		}
		return fmtMoney(0, port.CurrencyUSD) // 有调用、有金额口径但确实一分未花
	}
	parts := make([]string, 0, len(g.Money))
	for _, m := range g.Money {
		parts = append(parts, fmtMoney(m.Amount, m.Currency))
	}
	return strings.Join(parts, " + ")
}

// fmtMoney 金额格式与 `/cost` 同一个（符号按币种 + 四位小数：一次调用的花费通常是这个
// 量级）。两处必须一致，否则同一个数在两个地方长得不一样。
func fmtMoney(v float64, cur string) string {
	return port.CurrencySymbol(cur) + strconv.FormatFloat(v, 'f', 4, 64)
}

// usageTokens token 数：与 `/cost` 同一条折叠规则（五位数以上折成 k），比较两处数字时
// 不必再换算。
func usageTokens(n int) string {
	if n >= 10000 {
		return strconv.FormatFloat(float64(n)/1000, 'f', 1, 64) + "k"
	}
	return strconv.Itoa(n)
}

// usageCachePct 输入侧的缓存命中占比（0–100 的整数）；没有输入或没命中过时为 0。
func usageCachePct(g port.UsageGroup) int {
	if g.In <= 0 || g.CacheRead <= 0 {
		return 0
	}
	return int(float64(g.CacheRead)*100/float64(g.In) + 0.5)
}

// histUsageView 右栏整块：标题行 + 行表（可滚） + 脚注。
func histUsageView(gtx layout.Context, th *material.Theme, u *UI, st *historyState) layout.Dimensions {
	us := &st.usage
	return layout.UniformInset(unit.Dp(12)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return histUsageHead(gtx, th, st)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				rows := st.usageRows()
				return st.usage.list.Layout(gtx, len(rows), func(gtx layout.Context, i int) layout.Dimensions {
					return histUsageRow(gtx, th, rows[i])
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return histUsageFoot(gtx, th, us)
			}),
		)
	})
}

// histUsageHead 标题行：「用量」+ 本月标签 +（计算中）+「刷新」。
func histUsageHead(gtx layout.Context, th *material.Theme, st *historyState) layout.Dimensions {
	us := &st.usage
	pp := paperOf()
	kids := []layout.FlexChild{
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			l := material.Label(th, paperNoteSp(th), i18n.T("ui.usage.title"))
			l.Font.Weight = font.Bold
			l.Color = pp.text
			return l.Layout(gtx)
		}),
	}
	if m := us.snap.MonthLabel; m != "" {
		kids = append(kids, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				l := material.Label(th, paperMicroSp(th), i18n.Tf("ui.usage.month_tag", "month", m))
				l.Color = pp.text3
				return l.Layout(gtx)
			})
		}))
	}
	us.mu.Lock()
	busy := us.busy
	us.mu.Unlock()
	if busy && !us.have {
		kids = append(kids, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				l := material.Label(th, paperMicroSp(th), i18n.T("ui.usage.computing"))
				l.Color = pp.text3
				return l.Layout(gtx)
			})
		}))
	}
	kids = append(kids,
		layout.Flexed(1, layout.Spacer{}.Layout),
		layout.Rigid(histTextBtn(th, &st.btnUsageReload, i18n.T("ui.usage.reload"))),
	)
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, kids...)
}

// histUsageRow 一行：小节标题 / 账行 / 空态说明。
//
// 账行是两行：上行「名字 …… 金额」，下行「输入 · 输出 · 命中 · 次数」。不做五列表——
// 窗宽可变，定宽列在窄窗里会把数字挤成竖排；两行在任何宽度下都读得通。
func histUsageRow(gtx layout.Context, th *material.Theme, r usageRow) layout.Dimensions {
	pp := paperOf()
	switch r.kind {
	case usageRowHead:
		return layout.Inset{Top: unit.Dp(10), Bottom: unit.Dp(2)}.Layout(gtx,
			func(gtx layout.Context) layout.Dimensions {
				l := material.Label(th, paperMicroSp(th), r.label)
				l.Color = pp.text3
				l.Font.Weight = font.Bold
				return l.Layout(gtx)
			})
	case usageRowBlank:
		return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			l := material.Label(th, paperMicroSp(th), i18n.T("ui.usage.no_provider"))
			l.Color = pp.text3
			return l.Layout(gtx)
		})
	}
	return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(6)}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					kids := []layout.FlexChild{}
					if r.label != "" {
						kids = append(kids, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							l := material.Label(th, paperNoteSp(th), r.label)
							l.Color = pp.text
							l.MaxLines = 1
							return l.Layout(gtx)
						}))
					} else {
						kids = append(kids, layout.Flexed(1, layout.Spacer{}.Layout))
					}
					kids = append(kids, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						l := material.Label(th, paperNoteSp(th), usageMoney(r.g))
						l.Color = pp.text
						l.Font.Weight = font.Bold
						return l.Layout(gtx)
					}))
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Baseline}.Layout(gtx, kids...)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					// TTL 括号够宽才给：窄窗里它会被截成残句（见 usageDetail）。
					withTTL := gtx.Constraints.Max.X >= gtx.Dp(usageTTLDp)
					l := material.Label(th, paperMicroSp(th), usageDetail(r.g, withTTL))
					l.Color = pp.text3
					l.MaxLines = 1
					return l.Layout(gtx)
				}),
			)
		})
}

// usageDetail 下行那几个数：输入 / 输出 / 命中率（有过命中才出）/ 缓存写入 / 次数。
//
// 缓存写入按总量给一格；有 TTL 明细（Anthropic）时才在后面补括号——非 Anthropic 的家
// 只有一个写价概念，永远用不上那半句。**括号只在够宽时给**：窄窗里那半句会被截成
// 「5m 8...」，与其给一个残缺的括号不如只给总量（总量才是更常看的那一个数）。
func usageDetail(g port.UsageGroup, withTTL bool) string {
	s := i18n.Tf("ui.usage.tokens", "in", usageTokens(g.In), "out", usageTokens(g.Out))
	if pct := usageCachePct(g); pct > 0 {
		s += i18n.Tf("ui.usage.cache", "pct", strconv.Itoa(pct))
	}
	if w := g.CacheWrite + g.CacheWrite5m + g.CacheWrite1h; w > 0 {
		ttl := ""
		if withTTL && (g.CacheWrite5m > 0 || g.CacheWrite1h > 0) {
			ttl = i18n.Tf("ui.usage.cache_write_ttl",
				"a", usageTokens(g.CacheWrite5m), "b", usageTokens(g.CacheWrite1h))
		}
		s += i18n.Tf("ui.usage.cache_write", "n", usageTokens(w), "ttl", ttl)
	}
	return s + i18n.Tf("ui.usage.calls", "n", strconv.Itoa(g.Calls))
}

// histUsageFoot 脚注：口径一句话；上一次汇总失败时补一句说明（数字还是旧的）。
func histUsageFoot(gtx layout.Context, th *material.Theme, us *histUsageState) layout.Dimensions {
	pp := paperOf()
	foot := func(text string, col color.NRGBA) layout.Dimensions {
		return layout.Inset{Top: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			l := material.Label(th, paperMicroSp(th), text)
			l.Color = col
			l.MaxLines = 3
			return l.Layout(gtx)
		})
	}
	if us.failed {
		return foot(i18n.T("ui.usage.stale"), pp.warn)
	}
	return foot(i18n.T("ui.usage.foot"), pp.text3)
}
