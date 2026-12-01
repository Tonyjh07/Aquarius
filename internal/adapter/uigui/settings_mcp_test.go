package uigui

// MCP 声明管理的界面侧测试（v1.2.0）：草稿组装（整行命令 vs 字段）、多行表的解析、
// 动作分发的接线。装配根的写盘行为在 internal/boot/mcpadmin_test.go 里测。

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

// sleepMS 测试内的短等待（异步动作在旁路 goroutine 里跑）。
func sleepMS(n int) { time.Sleep(time.Duration(n) * time.Millisecond) }

// fakeMCPAdmin MCPAdmin 测试替身：记录收到的草稿与调用顺序。
type fakeMCPAdmin struct {
	mu      sync.Mutex
	calls   []string
	drafts  []ServerDraft
	updates map[string]ServerDraft
	probes  []ServerDraft
	retrust []string
	err     error
}

func (a *fakeMCPAdmin) record(call string, d ServerDraft) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.calls = append(a.calls, call)
	a.drafts = append(a.drafts, d)
	return a.err
}

func (a *fakeMCPAdmin) Add(d ServerDraft) error { return a.record("add", d) }

func (a *fakeMCPAdmin) Update(name string, d ServerDraft) error {
	a.mu.Lock()
	if a.updates == nil {
		a.updates = map[string]ServerDraft{}
	}
	a.updates[name] = d
	a.mu.Unlock()
	return a.record("update:"+name, d)
}

func (a *fakeMCPAdmin) Remove(name string) error {
	return a.record("remove:"+name, ServerDraft{Name: name})
}

func (a *fakeMCPAdmin) Probe(d ServerDraft) (ServerProbe, error) {
	a.mu.Lock()
	a.probes = append(a.probes, d)
	a.mu.Unlock()
	if a.err != nil {
		return ServerProbe{}, a.err
	}
	return ServerProbe{Tools: []string{"a", "b"}, Prompts: 1}, nil
}

func (a *fakeMCPAdmin) Retrust(name string) error {
	a.mu.Lock()
	a.retrust = append(a.retrust, name)
	a.mu.Unlock()
	return nil
}

func (a *fakeMCPAdmin) callsOf() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.calls...)
}

func (a *fakeMCPAdmin) probesOf() []ServerDraft {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]ServerDraft(nil), a.probes...)
}

func (a *fakeMCPAdmin) retrustOf() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.retrust...)
}

// waitMCP 等异步动作落定（回灌在帧首 drain，测试直接等动作被记录）。
func waitMCP(t *testing.T, a *fakeMCPAdmin) {
	t.Helper()
	deadline := 2000
	for i := 0; i < deadline; i++ {
		if len(a.callsOf()) > 0 || len(a.probesOf()) > 0 {
			return
		}
		sleepMS(2)
	}
	t.Fatal("超时等待 MCP 动作")
}

// mcpTestForm 造一个带 MCP 区的表单（一条可编辑的 config 来源 server）。
func mcpTestForm(t *testing.T, a *fakeMCPAdmin) (*UI, *settingsForm) {
	t.Helper()
	tools := &fakeToolsAdmin{snap: ToolsSnapshot{
		Revision: 1,
		Plugins: []PluginToolState{{
			Name: "web", Source: "config", Transport: "stdio", Enabled: true, Editable: true,
			Command: "srv", Args: []string{"--a"}, Env: map[string]string{"K": "v"},
		}},
	}}
	u := newHeadless(t, Options{Tools: tools, MCP: a})
	f := newSettingsForm(u)
	f.syncToolsSnapshot()
	return u, f
}

// TestMCPAddRowSendsWholeLine 新增区把整行命令原样交出去（拆引号的规则不在界面）。
func TestMCPAddRowSendsWholeLine(t *testing.T) {
	a := &fakeMCPAdmin{}
	u, f := mcpTestForm(t, a)

	f.mcpAddN.SetText(" web2 ")
	f.mcpAddC.SetText(` npx -y srv "C:\Program Files\x" `)
	u.dispatchMCPAction(f, "m::add")
	waitMCP(t, a)

	calls := a.callsOf()
	if len(calls) != 1 || calls[0] != "add" {
		t.Fatalf("动作 = %v", calls)
	}
	d := a.drafts[0]
	if d.Name != "web2" || d.Transport != "stdio" {
		t.Fatalf("草稿 = %+v", d)
	}
	if d.Launch != `npx -y srv "C:\Program Files\x"` {
		t.Fatalf("命令行被界面改过：%q", d.Launch)
	}
	if d.Command != "" {
		t.Fatalf("新增不该拆命令行（交给装配根）：%q", d.Command)
	}
}

// TestMCPAddRowHTTPUsesURL http 形态把同一格填进端点地址。
func TestMCPAddRowHTTPUsesURL(t *testing.T) {
	a := &fakeMCPAdmin{}
	u, f := mcpTestForm(t, a)

	f.mcpAddT.setValue("streamable-http")
	f.mcpAddN.SetText("remote")
	f.mcpAddC.SetText("https://example.com/mcp")
	u.dispatchMCPAction(f, "m::add")
	waitMCP(t, a)

	d := a.drafts[0]
	if d.URL != "https://example.com/mcp" || d.Launch != "" {
		t.Fatalf("草稿 = %+v", d)
	}
}

// TestMCPSaveSendsFormDraft 保存交的是表单现值（含多行 env 解析与能力表）。
func TestMCPSaveSendsFormDraft(t *testing.T) {
	a := &fakeMCPAdmin{}
	u, f := mcpTestForm(t, a)

	f.mcpOpen = "web"
	fm := f.mcpFormFor("web")
	if fm.command.Text() != "srv" {
		t.Fatalf("展开没预填命令：%q", fm.command.Text())
	}
	fm.command.SetText("srv2")
	fm.env.SetText("A=1\n\nB = two\n坏行\n")
	fm.caps.SetText("network， files")
	u.dispatchMCPAction(f, "m:web:save")
	waitMCP(t, a)

	d := a.updates["web"]
	if d.Command != "srv2" {
		t.Fatalf("命令 = %q", d.Command)
	}
	if len(d.Env) != 2 || d.Env["B"] != "two" {
		t.Fatalf("env = %+v", d.Env)
	}
	if len(d.Capabilities) != 2 || d.Capabilities[1] != "files" {
		t.Fatalf("能力 = %v", d.Capabilities)
	}
}

// TestMCPProbeUsesDraft 测试连接用屏幕上这份（不是盘上那份），并把工具数报回来。
func TestMCPProbeUsesDraft(t *testing.T) {
	a := &fakeMCPAdmin{}
	u, f := mcpTestForm(t, a)

	f.mcpOpen = "web"
	f.mcpFormFor("web").command.SetText("draft-cmd")
	u.dispatchMCPAction(f, "m:web:probe")
	waitMCP(t, a)

	probes := a.probesOf()
	if len(probes) != 1 || probes[0].Command != "draft-cmd" {
		t.Fatalf("探针草稿 = %+v", probes)
	}
}

// TestMCPProbeErrorLandsInStatus 拨号失败回灌成错误状态行（不是对话框，也不是无反应）。
func TestMCPProbeErrorLandsInStatus(t *testing.T) {
	a := &fakeMCPAdmin{err: errors.New("no such command")}
	u, f := mcpTestForm(t, a)

	u.dispatchMCPAction(f, "m:web:probe")
	deadline := 2000
	for i := 0; i < deadline && f.mcpStatus == ""; i++ {
		f.drainToolResults() // 真实路径是帧首 drain
		sleepMS(2)
	}
	if !strings.Contains(f.mcpStatus, "no such command") || !f.mcpErr {
		t.Fatalf("状态行 = (%q, err=%v)", f.mcpStatus, f.mcpErr)
	}
}

// TestMCPDeleteNeedsConfirm 删除要两次点击：先立确认态，点确认才真删。
func TestMCPDeleteNeedsConfirm(t *testing.T) {
	a := &fakeMCPAdmin{}
	u, f := mcpTestForm(t, a)

	u.dispatchMCPAction(f, "m:web:del")
	if f.mcpConfirm != "web" {
		t.Fatalf("确认态 = %q", f.mcpConfirm)
	}
	if len(a.callsOf()) != 0 {
		t.Fatal("第一次点击不该删")
	}
	u.dispatchMCPAction(f, "m:web:delyes")
	waitMCP(t, a)
	if calls := a.callsOf(); len(calls) != 1 || calls[0] != "remove:web" {
		t.Fatalf("动作 = %v", calls)
	}
	if f.mcpConfirm != "" || f.mcpOpen != "" {
		t.Fatalf("删除后应收起：confirm=%q open=%q", f.mcpConfirm, f.mcpOpen)
	}
}

// TestMCPRetrustFromPluginRow plugins 来源未信任时给「重新信任」，点了走 Retrust。
func TestMCPRetrustFromPluginRow(t *testing.T) {
	a := &fakeMCPAdmin{}
	tools := &fakeToolsAdmin{snap: ToolsSnapshot{
		Revision: 1,
		Plugins:  []PluginToolState{{Name: "ext", Source: "plugins", Enabled: true}},
	}}
	u := newHeadless(t, Options{Tools: tools, MCP: a})
	f := newSettingsForm(u)
	f.syncToolsSnapshot()

	u.dispatchToolAction(f, "p:ext:retrust")
	deadline := 500
	for i := 0; i < deadline && len(a.retrustOf()) == 0; i++ {
		sleepMS(2)
	}
	if got := a.retrustOf(); len(got) != 1 || got[0] != "ext" {
		t.Fatalf("重新信任没走到：%v", got)
	}
}
