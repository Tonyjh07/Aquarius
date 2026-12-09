package uigui

// 补全浮层的模型候选（D383）：分组标题不可填、Tab 填 `provider/model`、前缀既能按全串
// 也能按模型名命中、单组超限时折叠成一行提示。

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"gioui.org/io/input"
	"gioui.org/io/key"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

// fakeCands port.ModelCandidateSource 假实现：Fetch 只数次数（拉取在旁路 goroutine 里跑，
// 故计数是原子的）。
type fakeCands struct {
	groups  []port.ModelGroup
	err     error // 非 nil = 这次拉取失败（走「全失败」那条路）
	fetched atomic.Int32
}

func (f *fakeCands) Local() []port.ModelGroup { return f.groups }

func (f *fakeCands) Fetch(context.Context) ([]port.ModelGroup, error) {
	f.fetched.Add(1)
	if f.err != nil {
		return nil, f.err
	}
	return f.groups, nil
}

// modelComplFixtureUI 带模型候选与 `/model` 声明的帧测试 UI。
func modelComplFixtureUI(src *fakeCands) (*UI, *input.Router) {
	u, q := complFixtureUI()
	u.opts.ModelCands = src
	u.cands.src = src
	u.opts.Commands = fakeCatalog{list: []port.CommandInfo{{
		Names: []string{"model"}, Usage: "[name] | probe [name]",
		Params: []port.CommandParam{
			{Name: "name", Kind: port.ParamModel, Values: []string{"probe"}, Desc: "模型名"},
			{Name: "<name>", Kind: port.ParamModel, Desc: "probe 的目标"},
		},
	}}}
	return u, q
}

func twoGroupCands() *fakeCands {
	return &fakeCands{groups: []port.ModelGroup{
		{Provider: "alpha", Models: []string{"a-1", "a-2"}},
		{Provider: "beta", Models: []string{"b-1"}},
	}}
}

// TestComplModelGrouped 参数相列出分组候选：组标题不可填、条目填全串。
func TestComplModelGrouped(t *testing.T) {
	t.Parallel()
	u, q := modelComplFixtureUI(twoGroupCands())
	u.editor.SetText("/model ")
	complFrame(q, u)
	if !u.complOpenNow {
		t.Fatal("模型参数位应开启浮层")
	}
	// probe 关键字 + alpha 组标题 + 2 条 + beta 组标题 + 1 条
	want := []struct{ label, insert string }{
		{"probe", "probe"},
		{"alpha", ""},
		{"alpha/a-1", "alpha/a-1"},
		{"alpha/a-2", "alpha/a-2"},
		{"beta", ""},
		{"beta/b-1", "beta/b-1"},
	}
	if len(u.complList) != len(want) {
		t.Fatalf("候选数 = %d, want %d: %+v", len(u.complList), len(want), u.complList)
	}
	for i, w := range want {
		if u.complList[i].label != w.label || u.complList[i].insert != w.insert {
			t.Fatalf("第 %d 项 = %+v, want %+v", i, u.complList[i], w)
		}
	}
	// 组标题不登记命中矩形（点不动、轮换跳过）：可填的只有 probe 与三条模型。
	if got := u.complRowsText(); len(got) != 4 {
		t.Fatalf("可填行 = %v, want 4 行", got)
	}
}

// TestComplModelTabFillsRef Tab 填入的是 `provider/model`，回车后命令收到的就是它。
func TestComplModelTabFillsRef(t *testing.T) {
	t.Parallel()
	u, q := modelComplFixtureUI(twoGroupCands())
	u.editor.SetText("/model ")
	complFrame(q, u)

	q.Queue(key.Event{Name: key.NameTab, State: key.Press}) // probe
	complFrame(q, u)
	q.Queue(key.Event{Name: key.NameTab, State: key.Press}) // alpha/a-1（跳过组标题）
	complFrame(q, u)
	if got := u.editor.Text(); got != "/model alpha/a-1" {
		t.Fatalf("Tab 落笔 = %q, want /model alpha/a-1", got)
	}
}

// TestComplModelPrefix 前缀按全串或模型名都能命中；命中的组之外不出现标题行。
func TestComplModelPrefix(t *testing.T) {
	t.Parallel()
	u, q := modelComplFixtureUI(twoGroupCands())
	u.editor.SetText("/model b")
	complFrame(q, u)
	if len(u.complList) != 2 || u.complList[0].label != "beta" || u.complList[1].insert != "beta/b-1" {
		t.Fatalf("按模型名前缀过滤 = %+v", u.complList)
	}
	u.editor.SetText("/model ALPHA/")
	complFrame(q, u)
	if len(u.complList) != 3 || u.complList[0].label != "alpha" {
		t.Fatalf("按全串前缀（大小写不敏感）过滤 = %+v", u.complList)
	}
}

// TestComplModelGroupCap 单组超限折叠：只列前 N 条，末尾一行说明还剩多少。
func TestComplModelGroupCap(t *testing.T) {
	t.Parallel()
	src := &fakeCands{groups: []port.ModelGroup{{Provider: "big"}}}
	for i := 0; i < complModelGroupMax+3; i++ {
		src.groups[0].Models = append(src.groups[0].Models, fmt.Sprintf("m-%02d", i))
	}
	u, q := modelComplFixtureUI(src)
	u.editor.SetText("/model ")
	complFrame(q, u)
	// probe 1 + 组标题 1 + N 条 + 折叠提示 1
	if want := 3 + complModelGroupMax; len(u.complList) != want {
		t.Fatalf("候选数 = %d, want %d", len(u.complList), want)
	}
	last := u.complList[len(u.complList)-1]
	if last.insert != "" || last.label == "" {
		t.Fatalf("折叠提示行 = %+v, want 不可填且带文案", last)
	}
}

// TestComplModelFetchOnce 远端拉取只踢一次（间隔内不重复），结果到达后替换清单。
func TestComplModelFetchOnce(t *testing.T) {
	t.Parallel()
	src := twoGroupCands()
	u, q := modelComplFixtureUI(src)
	u.editor.SetText("/model ")
	for i := 0; i < 5; i++ {
		complFrame(q, u)
	}
	// 拉取在旁路 goroutine 里跑：等它落地（超过就是没踢起来）。
	deadline := time.Now().Add(2 * time.Second)
	for src.fetched.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if n := src.fetched.Load(); n != 1 {
		t.Fatalf("远端拉取 %d 次, want 1", n)
	}
}

// TestComplModelNoSource 没有候选面时不列空行：只留参数提示。
func TestComplModelNoSource(t *testing.T) {
	t.Parallel()
	u, q := modelComplFixtureUI(&fakeCands{})
	u.editor.SetText("/model ")
	complFrame(q, u)
	if len(u.complList) != 1 || u.complList[0].insert != "probe" { // 只剩关键字这一项
		t.Fatalf("空候选 = %+v", u.complList)
	}
}
