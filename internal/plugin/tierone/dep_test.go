package tierone

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	v1 "github.com/Tonyjh07/Aquarius/pluginapi"
)

func dep(name, min string, optional bool) v1.Dependency {
	return v1.Dependency{Name: name, MinVersion: min, Optional: optional}
}

func TestSemverParseAndCompare(t *testing.T) {
	good := []string{"0.0.0", "1.2.3", "10.20.30", "1.0.0"}
	for _, s := range good {
		if _, ok := parseSemver(s); !ok {
			t.Fatalf("parseSemver(%q) failed", s)
		}
	}
	bad := []string{"", "1", "1.2", "1.2.3.4", "v1.2.3", "1.2.x", "01.2.3", "-1.2.3", " 1.2.3"}
	for _, s := range bad {
		if _, ok := parseSemver(s); ok {
			t.Fatalf("parseSemver(%q) accepted", s)
		}
	}
	if versionAtLeast("", "0.0.0") {
		t.Fatal("空版本不能被任何非空约束满足")
	}
	if !versionAtLeast("", "") {
		t.Fatal("空 MinVersion 不应约束版本")
	}
	if !versionAtLeast("1.2.0", "1.2.0") || versionAtLeast("1.1.9", "1.2.0") {
		t.Fatal("版本比较结果不对")
	}
	if !versionAtLeast("10.0.0", "9.99.99") {
		t.Fatal("版本比较应按数值而不是字符串")
	}
}

func TestManifestVersionAndDependsValidation(t *testing.T) {
	cases := []struct {
		name string
		plug *fakePlugin
		want string
	}{
		{"非法版本", &fakePlugin{name: "badver", version: "1.2"}, "1.2"},
		{"非法依赖名", &fakePlugin{name: "baddep", depends: []v1.Dependency{dep("a:b", "", false)}}, "a:b"},
		{"非法最低版本", &fakePlugin{name: "badmin", depends: []v1.Dependency{dep("base", ">=1", false)}}, ">=1"},
		{"重复依赖", &fakePlugin{name: "dupdep", depends: []v1.Dependency{dep("base", "", false), dep("base", "1.0.0", true)}}, "base"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newRegistry(t, c.plug)
			rec, _ := r.Record(c.plug.name)
			if rec.Err == nil || !strings.Contains(rec.Err.Error(), c.want) {
				t.Fatalf("Err = %v, want contains %q", rec.Err, c.want)
			}
			if rec.State != StateStopped {
				t.Fatalf("State = %v, want Stopped", rec.State)
			}
		})
	}
	for _, p := range []*fakePlugin{
		{name: "emptyver"},
		{name: "valid", version: "1.2.3", depends: []v1.Dependency{dep("base", "1.0.0", false), dep("other", "", true)}},
	} {
		r := newRegistry(t, p)
		rec, _ := r.Record(p.name)
		if rec.Err != nil {
			t.Fatalf("%s 应通过校验：%v", p.name, rec.Err)
		}
	}
}

func TestRestoreTopoOrderAndWaitingDependency(t *testing.T) {
	// 登记序故意反着来：C 依赖 B 依赖 A；启动应按拓扑序 A → B → C。
	var log []string
	a := &fakePlugin{name: "a", version: "1.0.0", lifeLog: &log}
	b := &fakePlugin{name: "b", depends: []v1.Dependency{dep("a", "1.0.0", false)}, lifeLog: &log}
	c := &fakePlugin{name: "c", depends: []v1.Dependency{dep("b", "", false)}, lifeLog: &log}
	r := newRegistry(t, c, b, a)
	res := r.Restore(context.Background(), map[string]bool{"a": true, "b": true, "c": true})
	if !slices.Equal(res.Started, []string{"a", "b", "c"}) {
		t.Fatalf("Started = %v, want [a b c]", res.Started)
	}
	if !slices.Equal(log, []string{"+a", "+b", "+c"}) {
		t.Fatalf("启动顺序 = %v", log)
	}
	var order []string
	for _, rec := range r.ActiveOrder() {
		order = append(order, rec.Name)
	}
	if !slices.Equal(order, []string{"a", "b", "c"}) {
		t.Fatalf("ActiveOrder = %v", order)
	}
	recC, _ := r.Record("c")
	if len(recC.Dependents) != 0 {
		t.Fatalf("c 不应有依赖方：%v", recC.Dependents)
	}
	recA, _ := r.Record("a")
	if !slices.Equal(recA.Dependents, []string{"b"}) || !slices.Equal(recA.HardDependents, []string{"b"}) {
		t.Fatalf("a 的依赖方 = %v / %v", recA.Dependents, recA.HardDependents)
	}

	// 重启后意图为真但依赖未启用：落在等待态，不是错误。
	w := newRegistry(t, a, b)
	res2 := w.Restore(context.Background(), map[string]bool{"a": false, "b": true})
	if len(res2.Started) != 0 || len(res2.Refused) != 0 {
		t.Fatalf("Start=%v Refused=%v", res2.Started, res2.Refused)
	}
	rec, _ := w.Record("b")
	if rec.State != StateWaiting || rec.Err != nil || !rec.Desired || !strings.Contains(rec.Waiting, "a") {
		t.Fatalf("b = %+v, want Waiting + reason 含 a", rec)
	}
	// 缺失依赖同样进等待态。
	w2 := newRegistry(t, &fakePlugin{name: "orphan", depends: []v1.Dependency{dep("ghost", "", false)}})
	w2.Restore(context.Background(), map[string]bool{"orphan": true})
	rec, _ = w2.Record("orphan")
	if rec.State != StateWaiting || rec.Err != nil || !strings.Contains(rec.Waiting, "ghost") {
		t.Fatalf("orphan = %+v", rec)
	}
}

func TestExplicitEnableRejectsBadDependenciesWithoutIntent(t *testing.T) {
	base := &fakePlugin{name: "base", version: "1.2.0"}
	app := &fakePlugin{name: "app", version: "1.0.0", depends: []v1.Dependency{dep("base", "1.3.0", false)}}
	orphan := &fakePlugin{name: "orphan", depends: []v1.Dependency{dep("ghost", "", false)}}
	r := newRegistry(t, base, app, orphan)

	// 未启用依赖：拒启用并提示依赖名，意图保持 false。
	if err := r.SetEnabled(context.Background(), "app", true); err == nil || !strings.Contains(err.Error(), "base") {
		t.Fatalf("app 启用错误 = %v", err)
	}
	rec, _ := r.Record("app")
	if rec.Desired || rec.State != StateStopped {
		t.Fatalf("app = %+v, want Stopped + Desired false", rec)
	}

	// 依赖已启用但版本不足：拒启用，报最低与当前版本。
	if err := r.SetEnabled(context.Background(), "base", true); err != nil {
		t.Fatal(err)
	}
	if err := r.SetEnabled(context.Background(), "app", true); err == nil ||
		!strings.Contains(err.Error(), "1.3.0") || !strings.Contains(err.Error(), "1.2.0") {
		t.Fatalf("版本不足错误 = %v", err)
	}
	rec, _ = r.Record("app")
	if rec.Desired {
		t.Fatal("版本不足不应写意图")
	}

	// 缺失依赖：拒启用且不写意图。
	if err := r.SetEnabled(context.Background(), "orphan", true); err == nil || !strings.Contains(err.Error(), "ghost") {
		t.Fatalf("orphan 启用错误 = %v", err)
	}
	rec, _ = r.Record("orphan")
	if rec.Desired {
		t.Fatal("缺失依赖不应写意图")
	}

	// 空版本不满足显式最低版本约束（哪怕最低是 0.0.0）。
	r3 := newRegistry(t, &fakePlugin{name: "blank"}, &fakePlugin{name: "needs", depends: []v1.Dependency{dep("blank", "0.0.0", false)}})
	if err := r3.SetEnabled(context.Background(), "blank", true); err != nil {
		t.Fatal(err)
	}
	if err := r3.SetEnabled(context.Background(), "needs", true); err == nil {
		t.Fatal("空版本不应满足显式 MinVersion")
	}
}

func TestSoftDependencyDoesNotBlockOrOrder(t *testing.T) {
	base := &fakePlugin{name: "base"}
	soft := &fakePlugin{name: "soft", depends: []v1.Dependency{dep("base", "9.9.9", true)}}
	r := newRegistry(t, soft, base)
	res := r.Restore(context.Background(), map[string]bool{"soft": true})
	if !slices.Equal(res.Started, []string{"soft"}) {
		t.Fatalf("软依赖不应阻塞启动：%v", res.Started)
	}
	rec, _ := r.Record("soft")
	if rec.State != StateActive {
		t.Fatalf("soft state = %v", rec.State)
	}
	baseRec, _ := r.Record("base")
	if !slices.Equal(baseRec.Dependents, []string{"soft"}) || len(baseRec.HardDependents) != 0 {
		t.Fatalf("base dependents = %v hard = %v", baseRec.Dependents, baseRec.HardDependents)
	}
	if plan := r.DisablePlan("base"); len(plan) != 0 {
		t.Fatalf("软依赖方不应被级联停用：%v", plan)
	}
	if r.ActiveOrder()[0].Name != "soft" {
		t.Fatal("软依赖不参与拓扑序")
	}
}

func TestCascadeDisableAndAutoRestore(t *testing.T) {
	var log []string
	a := &fakePlugin{name: "a", lifeLog: &log}
	b := &fakePlugin{name: "b", depends: []v1.Dependency{dep("a", "", false)}, lifeLog: &log}
	c := &fakePlugin{name: "c", depends: []v1.Dependency{dep("b", "", false)}, lifeLog: &log}
	r := newRegistry(t, a, b, c)
	r.Restore(context.Background(), map[string]bool{"a": true, "b": true, "c": true})

	if plan := r.DisablePlan("b"); !slices.Equal(plan, []string{"c", "b"}) {
		t.Fatalf("DisablePlan = %v, want [c b]", plan)
	}
	res, err := r.Toggle(context.Background(), "b", false)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(res.Stopped, []string{"c", "b"}) {
		t.Fatalf("Stopped = %v", res.Stopped)
	}
	if !slices.Equal(log[3:], []string{"-c", "-b"}) {
		t.Fatalf("停用顺序 = %v", log[3:])
	}
	recA, _ := r.Record("a")
	recC, _ := r.Record("c")
	if recA.State != StateActive {
		t.Fatalf("a 不应被停：%v", recA.State)
	}
	if recC.State != StateWaiting || !recC.Desired || recC.Err != nil || !strings.Contains(recC.Waiting, "b") {
		t.Fatalf("c = %+v, want Waiting + 意图保持", recC)
	}

	// 再启用 b：按拓扑序自动恢复意图为真的 c。
	res, err = r.Toggle(context.Background(), "b", true)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(res.Started, []string{"b", "c"}) {
		t.Fatalf("Started = %v, want [b c]", res.Started)
	}
	recC, _ = r.Record("c")
	if recC.State != StateActive || !recC.Desired {
		t.Fatalf("c 应自动恢复且意图为真：%+v", recC)
	}
	if !slices.Equal(log[len(log)-2:], []string{"+b", "+c"}) {
		t.Fatalf("恢复顺序 = %v", log)
	}

	// 依赖启动失败时，依赖方不跟着起。
	badA := &fakePlugin{name: "badA"}
	dependent := &fakePlugin{name: "dep", depends: []v1.Dependency{dep("badA", "", false)}}
	r2 := newRegistry(t, badA, dependent)
	r2.Restore(context.Background(), map[string]bool{"badA": false, "dep": true})
	if err := r2.SetEnabled(context.Background(), "badA", true); err != nil {
		t.Fatal(err)
	}
	recDep, _ := r2.Record("dep")
	if recDep.State != StateActive {
		t.Fatalf("正常依赖启动后 dep 应自动恢复：%+v", recDep)
	}
	badA.startErr = errors.New("boom")
	r2.Restore(context.Background(), map[string]bool{"badA": false, "dep": true})
	if _, err := r2.Toggle(context.Background(), "badA", true); err == nil {
		t.Fatal("Start 失败应返回错误")
	}
	recDep, _ = r2.Record("dep")
	if recDep.State != StateWaiting || recDep.Err != nil || !recDep.Desired {
		t.Fatalf("badA 启动失败后 dep 应保持意图并等待：%+v", recDep)
	}
}

func TestHardDependencyCycleIsWaitingAndRejected(t *testing.T) {
	a := &fakePlugin{name: "a", depends: []v1.Dependency{dep("b", "", false)}}
	b := &fakePlugin{name: "b", depends: []v1.Dependency{dep("a", "", false)}}
	r := newRegistry(t, a, b)
	res := r.Restore(context.Background(), map[string]bool{"a": true, "b": true})
	if len(res.Started) != 0 || len(res.Refused) != 0 {
		t.Fatalf("Start=%v Refused=%v", res.Started, res.Refused)
	}
	for _, n := range []string{"a", "b"} {
		rec, _ := r.Record(n)
		if rec.State != StateWaiting || rec.Err != nil || !strings.Contains(rec.Waiting, "->") {
			t.Fatalf("%s = %+v, want Waiting + 环链", n, rec)
		}
	}

	r2 := newRegistry(t, a, b)
	if err := r2.SetEnabled(context.Background(), "a", true); err == nil || !strings.Contains(err.Error(), "->") {
		t.Fatalf("显式启用成环错误 = %v", err)
	}
	rec, _ := r2.Record("a")
	if rec.Desired || rec.State != StateStopped {
		t.Fatalf("成环被拒后不应写意图：%+v", rec)
	}
	if chain := r2.cycleChainLocked("a"); !strings.Contains(chain, "a") || !strings.Contains(chain, "b") {
		t.Fatalf("cycleChain = %q", chain)
	}
}

func TestDynamicSwapAndUnregisterCascade(t *testing.T) {
	app := &fakePlugin{name: "app", version: "1.0.0", depends: []v1.Dependency{dep("dynbase", "", false)}}
	r := newRegistry(t, app)
	if err := r.Register(factory{p: &fakePlugin{name: "dynbase", version: "1.0.0", provides: []string{PortTool}}}); err != nil {
		t.Fatal(err)
	}
	r.Restore(context.Background(), map[string]bool{"dynbase": true, "app": true})
	if rec, _ := r.Record("app"); rec.State != StateActive {
		t.Fatalf("app 应已启动：%+v", rec)
	}

	// 热替换动态依赖：依赖方级联停用并进入等待依赖，意图不变。
	if err := r.Swap(context.Background(), factory{p: &fakePlugin{name: "dynbase", version: "2.0.0", provides: []string{PortTool}}}); err != nil {
		t.Fatal(err)
	}
	rec, _ := r.Record("app")
	if rec.State != StateWaiting || !rec.Desired || rec.Err != nil || !strings.Contains(rec.Waiting, "dynbase") {
		t.Fatalf("swap 后 app = %+v, want Waiting + 意图保留", rec)
	}
	recBase, _ := r.Record("dynbase")
	if recBase.Version != "2.0.0" || recBase.Desired {
		t.Fatalf("swap 后 dynbase = %+v", recBase)
	}
	// 等价于停用+启用：按意图重新收敛，依赖方随拓扑序恢复。
	res := r.Restore(context.Background(), map[string]bool{"dynbase": true, "app": true})
	if !slices.Equal(res.Started, []string{"dynbase", "app"}) {
		t.Fatalf("swap 后恢复 = %v", res.Started)
	}
	if rec, _ := r.Record("app"); rec.State != StateActive {
		t.Fatalf("app = %+v, want Active", rec)
	}

	// 卸载动态依赖：依赖方保持意图并标为等待（缺依赖）。
	if err := r.Unregister(context.Background(), "dynbase"); err != nil {
		t.Fatal(err)
	}
	rec, _ = r.Record("app")
	if rec.State != StateWaiting || !rec.Desired || rec.Err != nil || !strings.Contains(rec.Waiting, "dynbase") {
		t.Fatalf("unregister 后 app = %+v, want Waiting + 意图保留", rec)
	}
	if _, ok := r.Record("dynbase"); ok {
		t.Fatal("dynbase 应已移除")
	}
}
