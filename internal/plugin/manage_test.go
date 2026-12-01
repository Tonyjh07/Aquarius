package plugin

// 运行期声明管理的测试：新增 / 编辑 / 删除 / 探针。用包内假会话与假拨号器，不起进程、
// 不发网络（与 host_test.go 同一套替身）。

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// errDialBoom 拨号失败的报因（探针必须原样带给界面）。
var errDialBoom = errors.New("dial boom")

// fakeTool 只回答名字的 port.Tool（探针回执只取 Spec().Name）。
type fakeTool struct{ name string }

func (f fakeTool) Spec() tool.Spec { return tool.Spec{Name: f.name} }

func (f fakeTool) Execute(context.Context, tool.Call) (tool.Result, error) {
	return tool.Result{}, nil
}

// manageHost 造一个只有拨号器与持久化回调的宿主（无 plugins 目录、无确认器）。
func manageHost(t *testing.T, dial *fakeDial, persisted *map[string]State) *Host {
	t.Helper()
	h := New(Deps{
		Dial: dial.dialer(),
		Persist: func(m map[string]State) error {
			*persisted = m
			return nil
		},
	})
	h.Start(context.Background())
	return h
}

// stdioMgmt 一条最小可用的 config 来源声明。
func stdioMgmt(name, command string) Decl {
	return Decl{Name: name, MCPConfig: MCPConfig{Transport: TransportStdio, Command: command}, Source: SourceConfig}
}

// TestHostAddDeclConnects 新增声明即时连接、写回状态、出现在清单里。
func TestHostAddDeclConnects(t *testing.T) {
	dial := &fakeDial{}
	persisted := map[string]State{}
	h := manageHost(t, dial, &persisted)

	if err := h.AddDecl(context.Background(), stdioMgmt("web", "srv")); err != nil {
		t.Fatalf("AddDecl: %v", err)
	}
	if st := statusOf(h, "web"); st != StatusReady {
		t.Fatalf("新增后状态 = %q，期望 ready", st)
	}
	if n := dial.callCount(); n != 1 {
		t.Fatalf("拨号 %d 次，期望 1", n)
	}
	st, ok := persisted["web"]
	if !ok || !st.IsEnabled() {
		t.Fatalf("状态未写回：%+v (存在=%v)", persisted, ok)
	}
	if d, ok := h.Decl("web"); !ok || d.Command != "srv" {
		t.Fatalf("Decl 读不到新增的声明：%+v (存在=%v)", d, ok)
	}
}

// TestHostAddDeclRejectsDuplicate 重名直接报错，不额外拨号。
func TestHostAddDeclRejectsDuplicate(t *testing.T) {
	dial := &fakeDial{}
	persisted := map[string]State{}
	h := manageHost(t, dial, &persisted)

	if err := h.AddDecl(context.Background(), stdioMgmt("web", "srv")); err != nil {
		t.Fatalf("首次 AddDecl: %v", err)
	}
	err := h.AddDecl(context.Background(), stdioMgmt("web", "srv2"))
	if err == nil || !strings.Contains(err.Error(), "web") {
		t.Fatalf("重名应报错并带名字，得到 %v", err)
	}
	if n := dial.callCount(); n != 1 {
		t.Fatalf("重名被拒后仍拨号了：%d 次", n)
	}
}

// TestHostAddDeclValidates 坏声明在入口拦下（不拨号、不进清单）。
func TestHostAddDeclValidates(t *testing.T) {
	dial := &fakeDial{}
	persisted := map[string]State{}
	h := manageHost(t, dial, &persisted)

	err := h.AddDecl(context.Background(), stdioMgmt("web", ""))
	if err == nil {
		t.Fatal("空命令应报错")
	}
	if _, ok := h.Decl("web"); ok {
		t.Fatal("校验失败不应登记声明")
	}
	if n := dial.callCount(); n != 0 {
		t.Fatalf("校验失败仍拨号了：%d 次", n)
	}
}

// TestHostUpdateDeclReconnects 改描述后断开旧会话并重连（一律重连，不比对差量）。
func TestHostUpdateDeclReconnects(t *testing.T) {
	dial := &fakeDial{}
	persisted := map[string]State{}
	h := manageHost(t, dial, &persisted)

	if err := h.AddDecl(context.Background(), stdioMgmt("web", "srv")); err != nil {
		t.Fatalf("AddDecl: %v", err)
	}
	first := dial.latest()
	if err := h.UpdateDecl(context.Background(), stdioMgmt("web", "srv2")); err != nil {
		t.Fatalf("UpdateDecl: %v", err)
	}
	if n := dial.callCount(); n != 2 {
		t.Fatalf("拨号 %d 次，期望 2（改描述必须重连）", n)
	}
	// 旧会话必须被关掉（关几次由 watch 的收尾路径决定，断言只认「关了」）。
	if c := first.closedCount(); c < 1 {
		t.Fatalf("旧会话没被关闭（%d 次）", c)
	}
	if d, _ := h.Decl("web"); d.Command != "srv2" {
		t.Fatalf("声明没换掉：%+v", d)
	}
	if st := statusOf(h, "web"); st != StatusReady {
		t.Fatalf("重连后状态 = %q", st)
	}
}

// TestHostUpdateDeclUnknown 改不存在的声明报错。
func TestHostUpdateDeclUnknown(t *testing.T) {
	dial := &fakeDial{}
	persisted := map[string]State{}
	h := manageHost(t, dial, &persisted)

	if err := h.UpdateDecl(context.Background(), stdioMgmt("nope", "srv")); err == nil {
		t.Fatal("未知声明应报错")
	}
}

// TestHostRemoveDecl 删除后断开、从清单与状态里消失。
func TestHostRemoveDecl(t *testing.T) {
	dial := &fakeDial{}
	persisted := map[string]State{}
	h := manageHost(t, dial, &persisted)

	if err := h.AddDecl(context.Background(), stdioMgmt("web", "srv")); err != nil {
		t.Fatalf("AddDecl: %v", err)
	}
	live := dial.latest()
	if err := h.RemoveDecl("web"); err != nil {
		t.Fatalf("RemoveDecl: %v", err)
	}
	if c := live.closedCount(); c < 1 {
		t.Fatalf("会话没被关闭（%d 次）", c)
	}
	if _, ok := h.Decl("web"); ok {
		t.Fatal("删除后声明仍在")
	}
	if _, ok := persisted["web"]; ok {
		t.Fatalf("删除后状态仍写回：%+v", persisted)
	}
	for _, info := range h.List() {
		if info.Name == "web" {
			t.Fatalf("删除后仍在清单里：%+v", info)
		}
	}
	if err := h.RemoveDecl("web"); err == nil {
		t.Fatal("重复删除应报错")
	}
}

// TestHostProbe 探针拨号、拉工具面、收掉会话；不登记声明。
func TestHostProbe(t *testing.T) {
	dial := &fakeDial{tools: []port.Tool{fakeTool{"a"}, fakeTool{"b"}}}
	persisted := map[string]State{}
	h := manageHost(t, dial, &persisted)

	res, err := h.Probe(context.Background(), stdioMgmt("draft", "srv"))
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if len(res.Tools) != 2 || res.Tools[0] != "a" || res.Tools[1] != "b" {
		t.Fatalf("工具清单 = %v，期望 [a b]", res.Tools)
	}
	probeSession := dial.latest()
	if c := probeSession.closedCount(); c != 1 {
		t.Fatalf("探针会话关闭 %d 次，期望 1（不许留孤儿进程）", c)
	}
	if _, ok := h.Decl("draft"); ok {
		t.Fatal("探针不该登记声明")
	}
	if len(h.List()) != 0 {
		t.Fatalf("探针后清单应为空：%+v", h.List())
	}
}

// TestHostProbeDialError 拨号失败原样报因（界面据此给出能读懂的原因）。
func TestHostProbeDialError(t *testing.T) {
	dial := &fakeDial{dialErr: errDialBoom}
	persisted := map[string]State{}
	h := manageHost(t, dial, &persisted)

	if _, err := h.Probe(context.Background(), stdioMgmt("draft", "srv")); err == nil {
		t.Fatal("拨号失败应报错")
	} else if !strings.Contains(err.Error(), errDialBoom.Error()) {
		t.Fatalf("报因丢了：%v", err)
	}
}

// TestHostProbeValidates 探针也走同一套校验（省得白起一个进程）。
func TestHostProbeValidates(t *testing.T) {
	dial := &fakeDial{}
	persisted := map[string]State{}
	h := manageHost(t, dial, &persisted)

	if _, err := h.Probe(context.Background(), stdioMgmt("draft", "")); err == nil {
		t.Fatal("空命令应报错")
	}
	if n := dial.callCount(); n != 0 {
		t.Fatalf("校验失败仍拨号：%d 次", n)
	}
}
