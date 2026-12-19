package uigui

// 设置窗搜索（D384）：索引从渲染代码里取名字、收起容器里的字段也能搜到、点中即跳。

import (
	"image"
	"strings"
	"testing"
	"time"

	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// searchForm 带 provider / 工具快照的设置窗（搜索要能搜到这些动态行）。
func searchForm(t *testing.T) (*UI, *settingsForm) {
	t.Helper()
	u := newHeadless(t, Options{
		Settings:      func() SettingsSnapshot { return fillSnapshot() },
		ApplySettings: func(SettingsPatch) ([]port.Command, error) { return nil, nil },
		ProviderMgr:   &fakeProviderMgr{snap: []ProviderSnapshot{{Name: "deepseek", Primary: true}}},
		Tools: &fakeToolsAdmin{snap: ToolsSnapshot{
			Revision: 1,
			Builtins: []BuiltinToolState{{Name: "think", Enabled: true}},
		}},
	})
	f := newSettingsForm(u)
	f.syncToolsSnapshot() // 帧首同款：索引趟要用到工具快照
	f.provOpen = -1       // 卡片全收起（这正是「收起态也要搜得到」的前提）
	return u, f
}

// searchGtx 离屏索引趟用的上下文（不接输入路由器，只给度量与 ops）。
func searchGtx() layout.Context {
	return layout.Context{
		Ops:         new(op.Ops),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Constraints{Max: image.Pt(720, 560)},
		Now:         time.Now(),
	}
}

// findHit 按页与行型找索引里的一条（找不到返回 nil）。
func findHit(hits []searchHit, page int, kind rowKind) *searchHit {
	for i := range hits {
		if hits[i].page == page && hits[i].desc.kind == kind {
			return &hits[i]
		}
	}
	return nil
}

// TestSettingsSearchIndexUsesRenderedLabels 索引里的名字就是屏幕上那一行：fieldRow 的标签。
//
// 这条守住「不在 Rows 里再抄一份 i18n 键」的决定——两份名字迟早对不上，而搜索命中的字
// 必须与用户读到的一致。
func TestSettingsSearchIndexUsesRenderedLabels(t *testing.T) {
	t.Parallel()
	_, f := searchForm(t)
	f.search.buildIndex(searchGtx(), testTheme(), f)

	h := findHit(f.search.all, pageChat, rowCompact)
	if h == nil {
		t.Fatal("索引里没有「对话」页的压缩阈值行")
	}
	if want := i18n.T("ui.page.chat.compact"); h.label != want {
		t.Fatalf("标签 = %q, want %q（应与 Body 渲染的是同一份文案）", h.label, want)
	}
	if !strings.Contains(h.text, normSearch(pageName(pageChat))) {
		t.Fatalf("检索串 %q 里没有页名，按页找会落空", h.text)
	}
}

// TestSettingsSearchIndexExpandsCollapsedCards 收起态下卡片里的字段也要在索引里。
//
// 索引趟按「全展开」出行（searchAll）：否则「接口地址」这种一搜就中的名字，在 provider
// 卡片收起时一条也搜不到——而那正是用户最常见的状态。
func TestSettingsSearchIndexExpandsCollapsedCards(t *testing.T) {
	t.Parallel()
	_, f := searchForm(t)
	if f.provOpen != -1 {
		t.Fatalf("前提不成立：卡片应是收起的（provOpen=%d）", f.provOpen)
	}
	f.search.buildIndex(searchGtx(), testTheme(), f)

	h := findHit(f.search.all, pageProviders, rowProvBase)
	if h == nil {
		t.Fatal("收起态的 provider 字段没进索引")
	}
	if want := i18n.T("ui.page.providers.base_label"); !strings.Contains(h.label, want) {
		t.Fatalf("标签 = %q, want 含 %q", h.label, want)
	}
	// 同类行会成组出现（每家一行），必须带上所属 provider，否则几条一模一样。实体名单列
	// 在 scope（显示在页名那一行），同时也并进检索串——按 provider 名照样搜得到。
	if !strings.Contains(h.scope, "deepseek") {
		t.Fatalf("scope = %q, want 带 provider 名", h.scope)
	}
	if !strings.Contains(h.text, "deepseek") {
		t.Fatalf("检索串 = %q, want 含 provider 名（否则按 provider 搜不到这一行）", h.text)
	}
	if f.searchAll {
		t.Fatal("索引趟结束后 searchAll 必须复位（否则界面一直按全展开出行）")
	}
}

// TestSettingsSearchJumpExpandsTarget 跳转：切页 → 展开容器 → 按行描述重新定位。
//
// 索引趟的行下标是按「全展开」排的，与展开一张卡后的真实行表不是同一套；只按旧下标滚
// 过去会落到别的行。
func TestSettingsSearchJumpExpandsTarget(t *testing.T) {
	t.Parallel()
	_, f := searchForm(t)
	gtx, th := searchGtx(), testTheme()
	f.search.buildIndex(gtx, th, f)
	f.search.ed.SetText(i18n.T("ui.page.providers.base_label"))
	f.syncSearch(gtx, th)

	if len(f.search.hits) == 0 {
		t.Fatal("按「接口地址」搜不到 provider 字段")
	}
	f.searchJump(0)

	if f.page != pageProviders {
		t.Fatalf("当前页 = %d, want %d", f.page, pageProviders)
	}
	if f.provOpen != 0 {
		t.Fatalf("provOpen = %d, want 0（跳过去要展开那张卡）", f.provOpen)
	}
	rows := f.pageRows(pageProviders)
	if f.search.hlRow < 0 || f.search.hlRow >= len(rows) {
		t.Fatalf("高亮行 = %d, 越界（行数 %d）", f.search.hlRow, len(rows))
	}
	if k := rows[f.search.hlRow].kind; k != rowProvBase {
		t.Fatalf("高亮落在 kind=%d, want %d（接口地址行）", k, rowProvBase)
	}
	if f.search.query() != "" {
		t.Fatal("跳完要清空查询（结果列表挡着「我在哪一页」）")
	}
}

// TestSettingsSearchFrameClick 走一遍帧内真实点击：结果行被点中即跳到那一页。
func TestSettingsSearchFrameClick(t *testing.T) {
	t.Parallel()
	u, f := searchForm(t)
	q := new(input.Router)
	size := image.Pt(720, 560)
	frame := func() {
		ops := new(op.Ops)
		settingsFrame(layout.Context{
			Ops:         ops,
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(size),
			Source:      q.Source(),
			Now:         time.Now(),
		}, testTheme(), u, f)
		q.Frame(ops)
	}

	f.search.ed.SetText(i18n.T("ui.page.providers.base_label"))
	frame() // 建索引 + 铺结果行
	frame() // 结果行有了几何，点击件可点
	if len(f.search.hits) == 0 {
		t.Fatal("两帧之后仍然没有结果")
	}
	f.search.hitBtn(0).Click()
	frame()
	if f.page != pageProviders {
		t.Fatalf("点结果后当前页 = %d, want %d", f.page, pageProviders)
	}
	if f.search.hlRow < 0 {
		t.Fatal("跳过去之后没有高亮行")
	}
}

// TestSettingsSearchEscClears 焦点在搜索框时 Esc 清空查询。
func TestSettingsSearchEscClears(t *testing.T) {
	t.Parallel()
	u, f := searchForm(t)
	q := new(input.Router)
	size := image.Pt(720, 560)
	f.search.ed.SetText(i18n.T("ui.page.chat.compact"))
	frame := func(focusSearch bool) {
		ops := new(op.Ops)
		gtx := layout.Context{
			Ops:         ops,
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(size),
			Source:      q.Source(),
			Now:         time.Now(),
		}
		if focusSearch {
			gtx.Execute(key.FocusCmd{Tag: &f.search.ed}) // 本帧把焦点塞进搜索框
		}
		settingsFrame(gtx, testTheme(), u, f)
		q.Frame(ops)
	}
	frame(true) // 首帧：窗体把焦点给当前页首个编辑档
	frame(true) // 第二帧：focused 已置位，本帧的 FocusCmd 不再被抢
	q.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	frame(true)
	if f.search.query() != "" {
		t.Fatalf("Esc 之后查询 = %q, want 空", f.search.query())
	}
}

// TestSettingsSearchHighlightExpires 高亮只停在有效期内（到期后不再染色）。
func TestSettingsSearchHighlightExpires(t *testing.T) {
	t.Parallel()
	_, f := searchForm(t)
	f.page = pageChat
	f.search.hlPage, f.search.hlRow = pageChat, 3
	f.search.hlUntil = time.Now().Add(time.Second)

	gtx := searchGtx()
	if !f.highlightBg(gtx, 3) {
		t.Fatal("有效期内该行应高亮")
	}
	if f.highlightBg(gtx, 4) {
		t.Fatal("别的行不该高亮")
	}
	gtx.Now = f.search.hlUntil.Add(time.Millisecond)
	if f.highlightBg(gtx, 3) {
		t.Fatal("过期之后不该继续高亮")
	}
	f.page = pageModel
	if f.highlightBg(gtx, 3) {
		t.Fatal("换页之后不该高亮旧页的同号行")
	}
}

// BenchmarkSettingsSearchIndex 建一趟索引的代价：查询从空变为非空时做一次，必须远小于
// 一帧的感知阈值（几十毫秒）——否则第一次按键会顿一下。
func BenchmarkSettingsSearchIndex(b *testing.B) {
	u := newUI(Options{
		Settings:      func() SettingsSnapshot { return fillSnapshot() },
		ApplySettings: func(SettingsPatch) ([]port.Command, error) { return nil, nil },
		ProviderMgr:   &fakeProviderMgr{snap: []ProviderSnapshot{{Name: "deepseek", Primary: true}}},
	}, false)
	u.plat = newFakePlat()
	defer func() { _ = u.Close() }()
	f := newSettingsForm(u)
	f.syncToolsSnapshot()
	gtx, th := searchGtx(), testTheme()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		f.search.buildIndex(gtx, th, f)
	}
}
