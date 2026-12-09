package uigui

// 设置窗的分组模型选择器（D383）：组标题不可选、按 scope 收窄、选中回填的形态。

import (
	"errors"
	"testing"
	"time"

	"gioui.org/io/input"
	"gioui.org/io/key"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

// candGroups 两份 provider 的样例候选（其中一组带一个空组，验证空组不占位）。
func candGroups() []port.ModelGroup {
	return []port.ModelGroup{
		{Provider: "alpha", Models: []string{"a-1", "a-2"}},
		{Provider: "empty"},
		{Provider: "beta", Models: []string{"b-1"}},
	}
}

// TestModelPickRowsGrouped 行清单：组标题一行 + 组内每个模型一行，空组不出现。
func TestModelPickRowsGrouped(t *testing.T) {
	t.Parallel()
	f := newSettingsFormState()
	f.cand = &fakeCands{groups: candGroups()}
	f.openModelPick("选择模型", &f.model, "", true)
	if len(f.mp.rows) != 5 {
		t.Fatalf("行数 = %d, want 5（alpha 标题+2、beta 标题+1）: %+v", len(f.mp.rows), f.mp.rows)
	}
	if f.mp.rows[0].provider != "alpha" || f.mp.rows[1].label != "alpha/a-1" {
		t.Fatalf("首组 = %+v, want 标题 alpha + alpha/a-1", f.mp.rows[:2])
	}
	if f.mp.rows[3].provider != "beta" || f.mp.rows[4].label != "beta/b-1" {
		t.Fatalf("第二组 = %+v", f.mp.rows[3:])
	}
}

// TestModelPickRowsScopedBare 限定到某一家时填裸名：provider 模型行与降级链项都挂在
// 各自的 provider 上，再带前缀就成了另一个名字。
func TestModelPickRowsScopedBare(t *testing.T) {
	t.Parallel()
	f := newSettingsFormState()
	f.cand = &fakeCands{groups: candGroups()}
	f.openModelPick("选择模型", &f.model, "beta", false)
	if len(f.mp.rows) != 2 || f.mp.rows[0].provider != "beta" || f.mp.rows[1].label != "b-1" {
		t.Fatalf("限定 beta = %+v, want 只有 beta 组、裸名", f.mp.rows)
	}
}

// TestModelPickApply 选中一行即回填编辑档并收起弹层；组标题点不动。
func TestModelPickApply(t *testing.T) {
	t.Parallel()
	f := newSettingsFormState()
	f.cand = &fakeCands{groups: candGroups()}
	f.model.SetText("old")
	f.openModelPick("选择模型", &f.model, "", true)
	f.applyModelPickRow(0) // 组标题：no-op
	if !f.mp.open || f.model.Text() != "old" {
		t.Fatalf("组标题不该被选中: open=%v text=%q", f.mp.open, f.model.Text())
	}
	f.applyModelPickRow(1)
	if f.mp.open || f.model.Text() != "alpha/a-1" {
		t.Fatalf("选中后 = (%v, %q), want (false, alpha/a-1)", f.mp.open, f.model.Text())
	}
}

// TestModelPickRemoteRefresh 远端清单到达后替换行（弹层开着时用户不用重开）。
func TestModelPickRemoteRefresh(t *testing.T) {
	t.Parallel()
	f := newSettingsFormState()
	f.cand = &fakeCands{groups: candGroups()}
	f.pickCh = make(chan modelPickResult, 1)
	f.openModelPick("选择模型", &f.model, "alpha", false)
	if len(f.mp.rows) != 3 {
		t.Fatalf("本地行数 = %d, want 3", len(f.mp.rows))
	}
	f.pickCh <- modelPickResult{groups: []port.ModelGroup{{Provider: "alpha", Models: []string{"a-1", "a-9"}}}}
	f.drainModelPick()
	if len(f.mp.rows) != 3 || f.mp.rows[2].label != "a-9" {
		t.Fatalf("远端结果没刷进行里: %+v", f.mp.rows)
	}
	if f.mp.waiting {
		t.Fatal("结果到达后不该还标着「正在拉取」")
	}
}

// TestModelPickNoSource 没有候选面时打不开弹层（未接线的路径）。
func TestModelPickNoSource(t *testing.T) {
	t.Parallel()
	f := newSettingsFormState()
	f.openModelPick("选择模型", &f.model, "", true)
	if f.mp.open {
		t.Fatal("没有候选面时不该打开弹层")
	}
	// 帧渲染也不该炸：返回 false（本帧不画）。
	q := new(input.Router)
	gtx, ops := frameGtxSize(q.Source(), winWidthDp, winHeightDp)
	if _, ok := f.modelPickFrame(gtx, testTheme()); ok {
		t.Fatal("没有候选面时不该画弹层")
	}
	q.Frame(ops)
}

// TestModelPickFrameClick 走一遍真实点击：点模型行即回填并收起，组标题点了不动。
func TestModelPickFrameClick(t *testing.T) {
	t.Parallel()
	f := newSettingsFormState()
	f.cand = &fakeCands{groups: candGroups()}
	f.openModelPick("选择模型", &f.model, "", true)
	q := new(input.Router)
	frame := func() {
		gtx, ops := frameGtxSize(q.Source(), winWidthDp, winHeightDp)
		f.modelPickFrame(gtx, testTheme())
		q.Frame(ops)
	}
	frame() // 首帧建行按钮
	if len(f.mp.buttons) < len(f.mp.rows) {
		t.Fatalf("行按钮 %d 个, want >= %d", len(f.mp.buttons), len(f.mp.rows))
	}
	f.hdBtn("alpha").Click() // 组标题：收起，不选中
	frame()
	if !f.mp.open || f.model.Text() != "" {
		t.Fatalf("折叠不该选中: open=%v text=%q", f.mp.open, f.model.Text())
	}
	if len(f.mp.rows) != 3 || !f.mp.rows[0].folded {
		t.Fatalf("收起 alpha 后 = %+v, want 3 行且首行 folded", f.mp.rows)
	}
	f.hdBtn("alpha").Click() // 再点回来
	frame()
	if len(f.mp.rows) != 5 {
		t.Fatalf("展开 alpha 后 %d 行, want 5", len(f.mp.rows))
	}
	f.mp.buttons[2].Click() // alpha 组第二条 = alpha/a-2
	frame()
	if f.mp.open || f.model.Text() != "alpha/a-2" {
		t.Fatalf("点击回填 = (%v, %q), want (false, alpha/a-2)", f.mp.open, f.model.Text())
	}
}

// TestModelPickFold 折叠只留组标题；收起状态跨次打开保留（对某一家不感兴趣就让它一直收着）。
func TestModelPickFold(t *testing.T) {
	t.Parallel()
	f := newSettingsFormState()
	f.cand = &fakeCands{groups: candGroups()}
	f.openModelPick("选择模型", &f.model, "", true)
	f.toggleModelPickGroup("alpha")
	if len(f.mp.rows) != 3 {
		t.Fatalf("收起 alpha 后 %d 行, want 3: %+v", len(f.mp.rows), f.mp.rows)
	}
	if r := f.mp.rows[0]; r.provider != "alpha" || !r.folded || r.count != 2 {
		t.Fatalf("alpha 标题 = %+v, want folded 且 count=2", r)
	}
	f.closeModelPick()
	f.openModelPick("选择模型", &f.model, "", true)
	if len(f.mp.rows) != 3 || !f.mp.rows[0].folded {
		t.Fatalf("重开后 alpha 应收着: %+v", f.mp.rows)
	}
	f.toggleModelPickGroup("alpha")
	if len(f.mp.rows) != 5 {
		t.Fatalf("展开后 %d 行, want 5", len(f.mp.rows))
	}
}

// TestModelPickSearch 查询过滤：按模型名或 provider 名命中；搜索时忽略折叠（用户明确在找某一条）；
// 没有命中时行清零。
func TestModelPickSearch(t *testing.T) {
	t.Parallel()
	f := newSettingsFormState()
	f.cand = &fakeCands{groups: candGroups()}
	f.openModelPick("选择模型", &f.model, "", true)
	f.toggleModelPickGroup("alpha") // 先收着：搜索必须把它重新摊开
	f.mp.query.SetText("a-2")
	f.syncModelPickQuery()
	if len(f.mp.rows) != 2 || f.mp.rows[0].provider != "alpha" || f.mp.rows[1].label != "alpha/a-2" {
		t.Fatalf("搜 a-2 = %+v, want alpha 标题 + alpha/a-2", f.mp.rows)
	}
	if f.mp.rows[0].folded || f.mp.rows[0].count != 1 {
		t.Fatalf("搜索命中组 = %+v, want 展开且 count=1", f.mp.rows[0])
	}
	f.mp.query.SetText("beta") // provider 名命中：整组通过
	f.syncModelPickQuery()
	if len(f.mp.rows) != 2 || f.mp.rows[0].provider != "beta" || f.mp.rows[1].label != "beta/b-1" {
		t.Fatalf("搜 beta = %+v, want 整组", f.mp.rows)
	}
	f.mp.query.SetText("zzz")
	f.syncModelPickQuery()
	if len(f.mp.rows) != 0 {
		t.Fatalf("无命中仍有 %d 行: %+v", len(f.mp.rows), f.mp.rows)
	}
	f.mp.query.SetText("")
	f.syncModelPickQuery()
	if len(f.mp.rows) != 3 || !f.mp.rows[0].folded {
		t.Fatalf("清空查询后应回到折叠记忆: %+v", f.mp.rows)
	}
}

// TestModelPickEsc 帧级：有查询时 Esc 只清空，再按一次才关弹层。
func TestModelPickEsc(t *testing.T) {
	t.Parallel()
	f := newSettingsFormState()
	f.cand = &fakeCands{groups: candGroups()}
	f.openModelPick("选择模型", &f.model, "", true)
	q := new(input.Router)
	frame := func() {
		gtx, ops := frameGtxSize(q.Source(), winWidthDp, winHeightDp)
		f.modelPickFrame(gtx, testTheme())
		q.Frame(ops)
	}
	frame() // 首帧：焦点交给查询框
	// 打开即可打字：焦点真的落在查询框上（EditEvent 只投给获焦的编辑器）。
	q.Queue(key.EditEvent{Range: key.Range{Start: 0, End: 0}, Text: "a"})
	frame() // 列表按新词重建
	if got := f.mp.query.Text(); got != "a" {
		t.Fatalf("键盘输入没进查询框: %q", got)
	}
	if f.mp.qText != "a" {
		t.Fatalf("查询没生效: %q", f.mp.qText)
	}
	q.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	frame()
	if !f.mp.open || f.mp.query.Text() != "" {
		t.Fatalf("第一次 Esc 应只清空: open=%v q=%q", f.mp.open, f.mp.query.Text())
	}
	q.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	frame()
	if f.mp.open {
		t.Fatal("查询已空时 Esc 应关弹层")
	}
}

// TestModelPickFetchFailureClearsWaiting 拉取失败也要收掉「正在拉取」：只等成功结果的话，
// 那一次之后提示常挂、下一次打开也不再重试（waiting 一直是 true）。
func TestModelPickFetchFailureClearsWaiting(t *testing.T) {
	t.Parallel()
	f := newSettingsFormState()
	src := &fakeCands{groups: candGroups(), err: errors.New("no provider answered")}
	f.cand = src
	f.openModelPick("选择模型", &f.model, "", true)
	local := len(f.mp.rows) // 本地候选先摆上（失败也不该动它）
	if !f.mp.waiting {
		t.Fatal("打开后应标着「正在拉取」")
	}
	deadline := time.Now().Add(2 * time.Second)
	for f.mp.waiting && time.Now().Before(deadline) {
		f.drainModelPick()
		time.Sleep(5 * time.Millisecond)
	}
	if f.mp.waiting {
		t.Fatal("失败后 waiting 必须复位")
	}
	if len(f.mp.rows) != local {
		t.Fatalf("失败不该动本地行: %d 行, want %d", len(f.mp.rows), local)
	}
	f.closeModelPick()
	f.openModelPick("选择模型", &f.model, "", true)
	if !f.mp.waiting {
		t.Fatal("下一次打开应重新拉取（waiting 没被卡在 true）")
	}
	deadline = time.Now().Add(2 * time.Second)
	for src.fetched.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := src.fetched.Load(); got != 2 {
		t.Fatalf("拉取次数 = %d, want 2", got)
	}
}

// TestModelPickSelected 当前值两种形态都认；空字段不认。
func TestModelPickSelected(t *testing.T) {
	t.Parallel()
	full := modelPickRow{model: "a-1", label: "alpha/a-1"}
	bare := modelPickRow{model: "a-1", label: "a-1"}
	header := modelPickRow{provider: "alpha"}
	for _, c := range []struct {
		name string
		row  modelPickRow
		cur  string
		want bool
	}{
		{"全串命中", full, "alpha/a-1", true},
		{"裸名对全串行", full, "a-1", true},
		{"全串对裸名行", bare, "alpha/a-1", false},
		{"不同模型", full, "a-2", false},
		{"空字段", full, "", false},
		{"组标题", header, "", false},
	} {
		if got := modelPickSelected(c.row, c.cur); got != c.want {
			t.Fatalf("%s: (%+v, %q) = %v, want %v", c.name, c.row, c.cur, got, c.want)
		}
	}
}
