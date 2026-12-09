package uigui

// 设置窗的分组模型选择器（D383）：组标题不可选、按 scope 收窄、选中回填的形态。

import (
	"errors"
	"testing"
	"time"

	"gioui.org/io/input"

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
	f.mp.buttons[0].Click() // 组标题
	frame()
	if !f.mp.open || f.model.Text() != "" {
		t.Fatalf("组标题不该选中: open=%v text=%q", f.mp.open, f.model.Text())
	}
	f.mp.buttons[2].Click() // alpha 组第二条 = alpha/a-2
	frame()
	if f.mp.open || f.model.Text() != "alpha/a-2" {
		t.Fatalf("点击回填 = (%v, %q), want (false, alpha/a-2)", f.mp.open, f.model.Text())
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
