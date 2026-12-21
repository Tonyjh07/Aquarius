package plugin

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// ---------------------------------------------------------------------------
// 测试替身
// ---------------------------------------------------------------------------

// fakeSession 脚本化会话：Wait 由 Close/崩溃信号唤醒。
type fakeSession struct {
	mu     sync.Mutex
	closes int
	waitCh chan error
	tools  []port.Tool // tools/list 回执（探针与工具面测试用；nil = 空清单）
}

func newFakeSession() *fakeSession { return &fakeSession{waitCh: make(chan error, 1)} }

func (f *fakeSession) Tools(context.Context) ([]port.Tool, error)    { return f.tools, nil }
func (f *fakeSession) Memory() port.MemoryStore                      { return nil }
func (f *fakeSession) Prompts(context.Context) ([]PromptInfo, error) { return nil, nil }
func (f *fakeSession) RenderPrompt(context.Context, string, []string) (string, error) {
	return "", nil
}
func (f *fakeSession) Stats() Stats { return Stats{} }

func (f *fakeSession) Wait() error { return <-f.waitCh }

func (f *fakeSession) Close() error {
	f.mu.Lock()
	f.closes++
	f.mu.Unlock()
	select { // 唤醒 Wait（主动关闭路径）
	case f.waitCh <- errors.New("closed"):
	default:
	}
	return nil
}

// crash 模拟异常终止（不经 Close）。
func (f *fakeSession) crash() { f.waitCh <- errors.New("boom") }

// closedCount 被关过几次（探针必须收掉自己起的会话）。
func (f *fakeSession) closedCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.closes
}

// fakeDial 记录拨号次数并维护存活会话列表（崩溃测试逐个击落最新会话）。
type fakeDial struct {
	mu       sync.Mutex
	calls    int
	live     []*fakeSession
	dialErr  error
	failNext int         // 接下来 N 次拨号失败（测重连退避期间暂时失败）
	tools    []port.Tool // 每个新会话的 tools/list 回执
}

func (d *fakeDial) dialer() Dialer {
	return func(context.Context, Decl) (Session, error) {
		d.mu.Lock()
		defer d.mu.Unlock()
		d.calls++
		if d.failNext > 0 {
			d.failNext--
			return nil, errors.New("dial temporarily down")
		}
		if d.dialErr != nil {
			return nil, d.dialErr
		}
		s := newFakeSession()
		s.tools = d.tools
		d.live = append(d.live, s)
		return s, nil
	}
}

func (d *fakeDial) callCount() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.calls
}

func (d *fakeDial) setFailNext(n int) {
	d.mu.Lock()
	d.failNext = n
	d.mu.Unlock()
}

func (d *fakeDial) latest() *fakeSession {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.live) == 0 {
		return nil
	}
	return d.live[len(d.live)-1]
}

// fakeConfirm 脚本化确认器。
type fakeConfirm struct {
	mu      sync.Mutex
	answers []bool
	prompts []string
}

func (c *fakeConfirm) Confirm(_ context.Context, req port.ConfirmRequest) (port.ConfirmAnswer, error) {
	prompt := req.Prompt
	c.mu.Lock()
	defer c.mu.Unlock()
	c.prompts = append(c.prompts, prompt)
	if len(c.answers) == 0 {
		return port.ConfirmAnswer{}, errors.New("确认脚本耗尽")
	}
	a := c.answers[0]
	c.answers = c.answers[1:]
	return port.ConfirmAnswer{Allow: a}, nil
}

// waitFor 轮询等待条件成立。
func waitFor(t *testing.T, cond func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("超时等待: %s", msg)
}

// stdioDecl 无能力的普通声明。
func stdioDecl() MCPServer {
	return MCPServer{MCPConfig: MCPConfig{Transport: "stdio", Command: "srv"}}
}

// statusOf 按名取状态。
func statusOf(h *Host, name string) Status {
	for _, info := range h.List() {
		if info.Name == name {
			return info.Status
		}
	}
	return ""
}

// ---------------------------------------------------------------------------
// 发现与授权
// ---------------------------------------------------------------------------

// TestHostStartGrantAndConnect 授权通过 → 写入磁盘 granted → 连接就绪 → OnChange 触发。
func TestHostStartGrantAndConnect(t *testing.T) {
	dial := &fakeDial{}
	conf := &fakeConfirm{answers: []bool{true}}
	var persisted map[string]State
	var persists int
	changes := 0

	h := New(Deps{
		Dial:    dial.dialer(),
		Confirm: conf,
		ConfigServers: map[string]MCPServer{
			"web": {MCPConfig: MCPConfig{Transport: "stdio", Command: "web-mcp"}, Capabilities: []string{"network"}},
		},
		Persist: func(s map[string]State) error {
			persists++
			persisted = s
			return nil
		},
		OnChange: func() { changes++ },
	})
	h.Start(context.Background())
	defer h.Close()

	if statusOf(h, "web") != StatusReady {
		t.Fatalf("status = %s, want ready", statusOf(h, "web"))
	}
	if dial.callCount() != 1 {
		t.Fatalf("dial = %d, want 1", dial.callCount())
	}
	if len(conf.prompts) != 1 || !strings.Contains(conf.prompts[0], "network") {
		t.Fatalf("prompts = %v, want 含 network 的能力确认", conf.prompts)
	}
	if persists == 0 || !persisted["web"].HasGranted("network") {
		t.Fatalf("persisted = %+v（%d 次），want granted network", persisted, persists)
	}
	if changes == 0 {
		t.Fatal("应触发 OnChange")
	}
	if len(h.Ready()) != 1 {
		t.Fatalf("Ready = %d, want 1", len(h.Ready()))
	}

	// 再次 Start 不重复拨号（幂等：已就绪短路）——直接 Enable 一次验证。
	if err := h.Enable(context.Background(), "web"); err != nil {
		t.Fatalf("enable: %v", err)
	}
	if dial.callCount() != 1 {
		t.Fatalf("dial = %d, want 仍为 1（就绪短路）", dial.callCount())
	}
}

// TestHostGrantRejected 授权拒绝 → revoked、不拨号；无确认器 fail-closed 同效。
func TestHostGrantRejected(t *testing.T) {
	t.Run("用户拒绝", func(t *testing.T) {
		dial := &fakeDial{}
		h := New(Deps{
			Dial:    dial.dialer(),
			Confirm: &fakeConfirm{answers: []bool{false}},
			ConfigServers: map[string]MCPServer{
				"web": {MCPConfig: MCPConfig{Transport: "stdio", Command: "x"}, Capabilities: []string{"network"}},
			},
		})
		h.Start(context.Background())
		defer h.Close()
		if statusOf(h, "web") != StatusRevoked || dial.callCount() != 0 {
			t.Fatalf("status = %s dial = %d, want revoked/0", statusOf(h, "web"), dial.callCount())
		}
	})
	t.Run("无确认器 fail-closed", func(t *testing.T) {
		dial := &fakeDial{}
		h := New(Deps{
			Dial: dial.dialer(),
			ConfigServers: map[string]MCPServer{
				"web": {MCPConfig: MCPConfig{Transport: "stdio", Command: "x"}, Capabilities: []string{"network"}},
			},
		})
		h.Start(context.Background())
		defer h.Close()
		if statusOf(h, "web") != StatusRevoked || dial.callCount() != 0 {
			t.Fatalf("status = %s dial = %d, want revoked/0", statusOf(h, "web"), dial.callCount())
		}
	})
	t.Run("已授权跳过确认", func(t *testing.T) {
		dial := &fakeDial{}
		conf := &fakeConfirm{} // 脚本为空：一旦弹确认即失败
		on := true
		h := New(Deps{
			Dial:    dial.dialer(),
			Confirm: conf,
			ConfigServers: map[string]MCPServer{
				"web": {MCPConfig: MCPConfig{Transport: "stdio", Command: "x"}, Capabilities: []string{"network"}},
			},
			States: map[string]State{"web": {Enabled: &on, Granted: []string{"network"}}},
		})
		h.Start(context.Background())
		defer h.Close()
		if statusOf(h, "web") != StatusReady || len(conf.prompts) != 0 {
			t.Fatalf("status = %s prompts = %v, want ready 且不弹确认", statusOf(h, "web"), conf.prompts)
		}
	})
}

// TestHostDisabledSkips 配置停用的插件不拨号。
func TestHostDisabledSkips(t *testing.T) {
	dial := &fakeDial{}
	off := false
	h := New(Deps{
		Dial:          dial.dialer(),
		ConfigServers: map[string]MCPServer{"web": stdioDecl()},
		States:        map[string]State{"web": {Enabled: &off}},
	})
	h.Start(context.Background())
	defer h.Close()
	if statusOf(h, "web") != StatusDisabled || dial.callCount() != 0 {
		t.Fatalf("status = %s dial = %d, want disabled/0", statusOf(h, "web"), dial.callCount())
	}
}

// TestHostDiscoverMerges plugin.json 与 config 合并（同名 config 优先）、坏 manifest 记 broken。
func TestHostDiscoverMerges(t *testing.T) {
	dir := t.TempDir()
	writeManifest := func(sub, body string) {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, sub, "plugin.json"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeManifest("onlyfile", `{"name":"onlyfile","mcp":{"transport":"stdio","command":"x"}}`)
	writeManifest("dup", `{"name":"dup","mcp":{"transport":"stdio","command":"from-file"},"capabilities":["network"],"risk":"confirm"}`)
	writeManifest("bad", `{"name":"bad","mcp":{"transport":"stdio","command":"x"},"risk":"wild"}`)
	writeManifest("kept", `{"name":"kept","mcp":{"transport":"stdio","command":"from-file"},"risk":"confirm"}`)
	if err := os.WriteFile(filepath.Join(dir, "stray.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	off := false
	dial := &fakeDial{}
	h := New(Deps{
		Dial:       dial.dialer(),
		PluginsDir: dir,
		ConfigServers: map[string]MCPServer{
			"dup":  {MCPConfig: MCPConfig{Transport: "stdio", Command: "from-config"}},
			"kept": {MCPConfig: MCPConfig{Transport: "stdio", Command: "from-config"}, Risk: "safe"},
		},
		States: map[string]State{
			"onlyfile": {Enabled: &off},
			"dup":      {Enabled: &off},
			"kept":     {Enabled: &off},
		},
	})
	h.Start(context.Background())
	defer h.Close()

	byName := map[string]Info{}
	for _, info := range h.List() {
		byName[info.Name] = info
	}
	if info, ok := byName["onlyfile"]; !ok || info.Source != SourcePlugins {
		t.Fatalf("onlyfile = %+v, want 来自 plugin.json", info)
	}
	if info, ok := byName["dup"]; !ok || info.Source != SourceConfig {
		t.Fatalf("dup = %+v, want config 覆盖 plugin.json（D31）", info)
	}
	// 审查修复：config 省略安全字段 ≠ 降级——capabilities/risk 继承 plugin.json。
	if info := byName["dup"]; info.Risk != "confirm" || len(info.Capabilities) != 1 ||
		info.Capabilities[0] != "network" {
		t.Fatalf("dup 安全声明 = risk %q caps %v, want 继承 confirm/network", info.Risk, info.Capabilities)
	}
	// config 显式表达过的字段不被继承覆盖（本机权威）。
	if info := byName["kept"]; info.Risk != "safe" {
		t.Fatalf("kept risk = %q, want 保持 config 的 safe", info.Risk)
	}
	bad, ok := byName["bad"]
	if !ok || bad.Status != StatusFailed || !strings.Contains(bad.LastErr, "risk") {
		t.Fatalf("bad = %+v, want broken 记报因", bad)
	}
	if _, ok := byName["stray.txt"]; ok {
		t.Fatal("非目录条目不应成为插件")
	}
	if dial.callCount() != 0 {
		t.Fatalf("全停用不应拨号: %d", dial.callCount())
	}
}

// ---------------------------------------------------------------------------
// 生命周期
// ---------------------------------------------------------------------------

// TestHostCrashRestarts 崩溃限次重启（§6.4 #4）：3 次退避重启后置 crashed。
func TestHostCrashRestarts(t *testing.T) {
	dial := &fakeDial{}
	h := New(Deps{
		Dial:          dial.dialer(),
		ConfigServers: map[string]MCPServer{"web": stdioDecl()},
	})
	h.backoff = func(int) time.Duration { return time.Millisecond } // 测试注入：零等待
	h.Start(context.Background())
	defer h.Close()

	if dial.callCount() != 1 {
		t.Fatalf("dial = %d, want 1", dial.callCount())
	}
	for i := 1; i <= maxRestarts; i++ {
		dial.latest().crash()
		want := i + 1
		waitFor(t, func() bool { return dial.callCount() == want },
			"第 "+itoa(i)+" 次重启拨号")
		waitFor(t, func() bool { return statusOf(h, "web") == StatusReady },
			"重启后回到 ready")
	}
	// 第 maxRestarts+1 次崩溃：超限，不再拨号。
	dial.latest().crash()
	waitFor(t, func() bool { return statusOf(h, "web") == StatusCrashed }, "置 crashed")
	time.Sleep(20 * time.Millisecond)
	if dial.callCount() != maxRestarts+1 {
		t.Fatalf("dial = %d, want %d（限次后不再重启）", dial.callCount(), maxRestarts+1)
	}
	for _, info := range h.List() {
		// 报因整句出自文案表模板；{err} 是进程退出原因（平台相关），锁到 err 之前的整段。
		wantCrashLimit := i18n.Tf("plugin.host.crash_limit", "n", maxRestarts, "err", "")
		if info.Name == "web" && (info.Restarts != maxRestarts || !strings.Contains(info.LastErr, wantCrashLimit)) {
			t.Fatalf("info = %+v, want 重启计满 + 超限报因", info)
		}
	}
}

// TestHostReconnectRetriesAfterDialFailure 重连退避：崩溃后的拨号暂时失败也占一次
// 重启预算，下一轮继续按退避重试，直到连上；不能一次失败就停在 failed 不再重试。
func TestHostReconnectRetriesAfterDialFailure(t *testing.T) {
	dial := &fakeDial{}
	h := New(Deps{
		Dial:          dial.dialer(),
		ConfigServers: map[string]MCPServer{"web": stdioDecl()},
	})
	h.backoff = func(int) time.Duration { return time.Millisecond }
	h.Start(context.Background())
	defer h.Close()
	waitFor(t, func() bool { return statusOf(h, "web") == StatusReady }, "首连就绪")
	if dial.callCount() != 1 {
		t.Fatalf("dial = %d, want 1", dial.callCount())
	}

	dial.setFailNext(2)
	dial.latest().crash()
	waitFor(t, func() bool { return dial.callCount() == 4 && statusOf(h, "web") == StatusReady },
		"两次拨号失败后第三次重连成功")
	if got := statusOf(h, "web"); got == StatusCrashed {
		t.Fatal("暂时拨号失败不应直接判死")
	}
	for _, info := range h.List() {
		if info.Name == "web" && info.Restarts != maxRestarts {
			t.Fatalf("restarts = %d, want %d", info.Restarts, maxRestarts)
		}
	}
}

// TestHostRestartBudgetResetsAfterStableUptime 稳定在线超过窗口后清零重启计数：
// 长跑会话偶发故障后再挂从 1 计起，不因历史几次抖动直接判 crashed。
func TestHostRestartBudgetResetsAfterStableUptime(t *testing.T) {
	dial := &fakeDial{}
	h := New(Deps{
		Dial:          dial.dialer(),
		ConfigServers: map[string]MCPServer{"web": stdioDecl()},
	})
	h.backoff = func(int) time.Duration { return time.Millisecond }
	h.stableUptime = 10 * time.Millisecond
	h.Start(context.Background())
	defer h.Close()
	waitFor(t, func() bool { return statusOf(h, "web") == StatusReady }, "首连就绪")

	// 秒崩：占一次重启预算。
	dial.latest().crash()
	waitFor(t, func() bool {
		return dial.callCount() == 2 && statusOf(h, "web") == StatusReady
	}, "第一次重启")
	restartsOf := func() int {
		for _, info := range h.List() {
			if info.Name == "web" {
				return info.Restarts
			}
		}
		return -1
	}
	if got := restartsOf(); got != 1 {
		t.Fatalf("restarts = %d, want 1", got)
	}

	// 在线超过稳定窗口后再崩：计数清零重新计为 1，而不是 2。
	time.Sleep(25 * time.Millisecond)
	second := h.Ready()["web"]
	dial.latest().crash()
	waitFor(t, func() bool {
		cur := h.Ready()["web"]
		return cur != nil && cur != second && statusOf(h, "web") == StatusReady
	}, "稳定期后重连")
	if got := restartsOf(); got != 1 {
		t.Fatalf("稳定期后 restarts = %d, want 1（窗口后清零）", got)
	}
}

// TestHostDisableNoRestart 主动停用不计崩溃：Close 唤醒 Wait 后不重启；状态写回。
func TestHostDisableNoRestart(t *testing.T) {
	dial := &fakeDial{}
	var persisted map[string]State
	off := false
	h := New(Deps{
		Dial:          dial.dialer(),
		ConfigServers: map[string]MCPServer{"web": stdioDecl()},
		States:        map[string]State{"web": {Enabled: &off}}, // 先停用
		Persist: func(s map[string]State) error {
			persisted = s
			return nil
		},
	})
	h.backoff = func(int) time.Duration { return time.Millisecond }
	h.Start(context.Background())
	defer h.Close()

	if err := h.Enable(context.Background(), "web"); err != nil {
		t.Fatalf("enable: %v", err)
	}
	waitFor(t, func() bool { return statusOf(h, "web") == StatusReady }, "enable 后就绪")
	if persisted == nil || !persisted["web"].IsEnabled() {
		t.Fatalf("persisted = %+v, want enabled=true", persisted)
	}

	if err := h.Disable("web"); err != nil {
		t.Fatalf("disable: %v", err)
	}
	time.Sleep(30 * time.Millisecond) // 若误判崩溃会在此窗口重启
	if dial.callCount() != 1 {
		t.Fatalf("dial = %d, want 1（主动停用不重启）", dial.callCount())
	}
	if statusOf(h, "web") != StatusDisabled {
		t.Fatalf("status = %s, want disabled", statusOf(h, "web"))
	}
	if persisted == nil || persisted["web"].IsEnabled() {
		t.Fatalf("persisted = %+v, want enabled=false 写回", persisted)
	}
	if len(h.Ready()) != 0 {
		t.Fatal("停用后不应有就绪会话")
	}

	// 未声明的插件启停报错。
	if err := h.Enable(context.Background(), "ghost"); err == nil {
		t.Fatal("enable ghost 应报错")
	}
	if err := h.Disable("ghost"); err == nil {
		t.Fatal("disable ghost 应报错")
	}
}

// TestHostDialFailureIsSoft 首连失败不致命：failed + 报因，其余插件照常。
func TestHostDialFailureIsSoft(t *testing.T) {
	dial := &fakeDial{dialErr: errors.New("spawn failed")}
	h := New(Deps{
		Dial: dial.dialer(),
		ConfigServers: map[string]MCPServer{
			"web": stdioDecl(),
		},
	})
	h.Start(context.Background())
	defer h.Close()
	if statusOf(h, "web") != StatusFailed {
		t.Fatalf("status = %s, want failed", statusOf(h, "web"))
	}
	for _, info := range h.List() {
		if info.Name == "web" && !strings.Contains(info.LastErr, "spawn failed") {
			t.Fatalf("LastErr = %q", info.LastErr)
		}
	}
}

// TestHostDisableEnableReconnect 审查修复：stopping 必须可复位——
// disable 后再 enable 必须真的重连（旧实现 stopping 永不复位，enable 后被
// connect 的临界区直接掐掉新连接，status 卡 connecting）。
func TestHostDisableEnableReconnect(t *testing.T) {
	dial := &fakeDial{}
	h := New(Deps{
		Dial:          dial.dialer(),
		ConfigServers: map[string]MCPServer{"web": stdioDecl()},
	})
	h.Start(context.Background())
	defer h.Close()
	waitFor(t, func() bool { return statusOf(h, "web") == StatusReady }, "首连就绪")

	if err := h.Disable("web"); err != nil {
		t.Fatalf("disable: %v", err)
	}
	if statusOf(h, "web") != StatusDisabled || dial.callCount() != 1 {
		t.Fatalf("status=%s dial=%d", statusOf(h, "web"), dial.callCount())
	}

	if err := h.Enable(context.Background(), "web"); err != nil {
		t.Fatalf("enable: %v", err)
	}
	waitFor(t, func() bool { return statusOf(h, "web") == StatusReady }, "重新就绪")
	if dial.callCount() != 2 {
		t.Fatalf("dial = %d, want 2（enable 必须真拨号）", dial.callCount())
	}
	if len(h.Ready()) != 1 {
		t.Fatalf("Ready = %d, want 1", len(h.Ready()))
	}
}

// TestHostDisableDuringBackoffNotResurrected 审查修复：崩溃退避窗口内 disable，
// 退避醒来不得重启（旧实现 connect 不复检启用态，运行态会被翻案成 ready）。
func TestHostDisableDuringBackoffNotResurrected(t *testing.T) {
	dial := &fakeDial{}
	h := New(Deps{
		Dial:          dial.dialer(),
		ConfigServers: map[string]MCPServer{"web": stdioDecl()},
	})
	h.backoff = func(int) time.Duration { return 50 * time.Millisecond }
	h.Start(context.Background())
	defer h.Close()
	waitFor(t, func() bool { return statusOf(h, "web") == StatusReady }, "首连就绪")

	dial.latest().crash() // 进入退避（session 已 nil、stopping=false）
	waitFor(t, func() bool { return statusOf(h, "web") == StatusRestarting }, "进入重启中")
	if err := h.Disable("web"); err != nil {
		t.Fatalf("disable: %v", err)
	}
	if statusOf(h, "web") != StatusDisabled {
		t.Fatalf("status = %s, want disabled", statusOf(h, "web"))
	}
	// 等过退避窗口：不得复活。
	time.Sleep(120 * time.Millisecond)
	if statusOf(h, "web") != StatusDisabled {
		t.Fatalf("退避醒来后 status = %s, want 保持 disabled", statusOf(h, "web"))
	}
	if dial.callCount() != 1 {
		t.Fatalf("dial = %d, want 1（退避不得拨号）", dial.callCount())
	}
}

// TestHostEnableResetsRestartBudget 审查修复：手动 enable 复位崩溃计数——
// 否则累计 3 次后即使 enable 成功，下一次崩溃也直接判死。
func TestHostEnableResetsRestartBudget(t *testing.T) {
	dial := &fakeDial{}
	h := New(Deps{
		Dial:          dial.dialer(),
		ConfigServers: map[string]MCPServer{"web": stdioDecl()},
	})
	h.backoff = func(int) time.Duration { return time.Millisecond }
	h.Start(context.Background())
	defer h.Close()
	waitFor(t, func() bool { return statusOf(h, "web") == StatusReady }, "首连就绪")

	for i := 0; i <= maxRestarts; i++ {
		dial.latest().crash()
		want := i + 2
		waitFor(t, func() bool {
			return dial.callCount() == want || statusOf(h, "web") == StatusCrashed
		}, "重启计数推进")
	}
	waitFor(t, func() bool { return statusOf(h, "web") == StatusCrashed }, "超限判死")

	if err := h.Enable(context.Background(), "web"); err != nil {
		t.Fatalf("enable: %v", err)
	}
	waitFor(t, func() bool { return statusOf(h, "web") == StatusReady }, "enable 后就绪")
	wantDial := dial.callCount() + 1
	dial.latest().crash() // 计数已复位：这应当触发一次重启而不是立即判死
	waitFor(t, func() bool { return dial.callCount() == wantDial }, "复位后仍可重启")
	if statusOf(h, "web") == StatusCrashed {
		t.Fatal("enable 复位后不应一次崩溃即判死")
	}
}

// TestHostGrantPartialPersist 审查修复：能力逐项确认中途拒绝，
// 已授予项仍须写入磁盘（不留"内存已授、磁盘未授"）。
func TestHostGrantPartialPersist(t *testing.T) {
	dial := &fakeDial{}
	var persisted map[string]State
	persists := 0
	h := New(Deps{
		Dial:    dial.dialer(),
		Confirm: &fakeConfirm{answers: []bool{true, false}}, // network 允、fs 拒
		ConfigServers: map[string]MCPServer{
			"web": {MCPConfig: stdioDecl().MCPConfig, Capabilities: []string{"network", "fs"}},
		},
		Persist: func(s map[string]State) error {
			persists++
			persisted = s
			return nil
		},
	})
	h.Start(context.Background())
	defer h.Close()

	if statusOf(h, "web") != StatusRevoked || dial.callCount() != 0 {
		t.Fatalf("status=%s dial=%d, want revoked/0", statusOf(h, "web"), dial.callCount())
	}
	if persists == 0 || !persisted["web"].HasGranted("network") {
		t.Fatalf("persisted = %+v（%d 次），want network 已写入磁盘", persisted, persists)
	}
	if persisted["web"].HasGranted("fs") {
		t.Fatal("被拒绝的 fs 不应写入磁盘")
	}
}

// TestHostPersistErrorSurfaced 审查修复：写回失败向用户上抛（运行态仍生效），
// 不再静默吞掉。
func TestHostPersistErrorSurfaced(t *testing.T) {
	dial := &fakeDial{}
	h := New(Deps{
		Dial:          dial.dialer(),
		ConfigServers: map[string]MCPServer{"web": stdioDecl()},
		States:        map[string]State{"web": {Enabled: boolPtr(false)}},
		Persist:       func(map[string]State) error { return errors.New("disk full") },
	})
	h.Start(context.Background())
	defer h.Close()

	err := h.Enable(context.Background(), "web")
	// 报因 = 文案表模板 + 包装的写回错误（测试喂的 disk full 原样带回）。
	wantEnable := i18n.Tf("plugin.host.err_enable_persist", "name", "web") + ": disk full"
	if err == nil || err.Error() != wantEnable {
		t.Fatalf("err = %v, want %v", err, wantEnable)
	}
	waitFor(t, func() bool { return statusOf(h, "web") == StatusReady }, "运行态仍就绪")

	err = h.Disable("web")
	wantDisable := i18n.Tf("plugin.host.err_disable_persist", "name", "web") + ": disk full"
	if err == nil || err.Error() != wantDisable {
		t.Fatalf("disable err = %v, want %v", err, wantDisable)
	}
	if statusOf(h, "web") != StatusDisabled {
		t.Fatalf("status = %s, want disabled（运行态仍生效）", statusOf(h, "web"))
	}
}

// boolPtr 状态字面量辅助。
func boolPtr(b bool) *bool { return &b }

// ---------------------------------------------------------------------------
// 管理面（D143）：GrantCap / RevokeGrant / RevokeTrust
// ---------------------------------------------------------------------------

// TestHostGrantCapManual 手动预授权：免确认写入 granted + 写入磁盘 + 触发 OnChange。
// 未声明插件报错。
func TestHostGrantCapManual(t *testing.T) {
	changed := 0
	var persisted map[string]State
	h := New(Deps{
		Dial: (&fakeDial{}).dialer(),
		ConfigServers: map[string]MCPServer{
			"web": {MCPConfig: MCPConfig{Transport: "stdio", Command: "srv"}, Capabilities: []string{"network"}},
		},
		Persist:  func(s map[string]State) error { persisted = s; return nil },
		OnChange: func() { changed++ },
	})
	defer h.Close()
	h.Start(context.Background()) // 无 Confirmer：revoked；授权态独立于连接态

	before := changed
	if err := h.GrantCap("web", "network"); err != nil {
		t.Fatalf("GrantCap: %v", err)
	}
	st, ok := persisted["web"]
	if !ok || !st.HasGranted("network") {
		t.Fatalf("GrantCap 未写入磁盘 granted: %+v", persisted)
	}
	found := false
	for _, i := range h.List() {
		if i.Name == "web" {
			found = contains(i.Granted, "network")
		}
	}
	if !found {
		t.Fatal("List 未反映新授权")
	}
	if changed != before+1 {
		t.Fatalf("OnChange 次数 %d → %d, want +1", before, changed)
	}
	// 幂等：重复预授权不重复追加。
	if err := h.GrantCap("web", "network"); err != nil {
		t.Fatalf("重复 GrantCap: %v", err)
	}
	for _, i := range h.List() {
		if i.Name == "web" && countOf(i.Granted, "network") != 1 {
			t.Fatalf("granted 重复: %v", i.Granted)
		}
	}
	wantUnknown := i18n.Tf("plugin.host.err_unknown_short", "name", "nope")
	if err := h.GrantCap("nope", "x"); err == nil || err.Error() != wantUnknown {
		t.Fatalf("未声明插件 GrantCap err = %v, want %v", err, wantUnknown)
	}
}

// TestHostRevokeGrantDisables 撤销能力 = 同时停用该插件并清除 granted（D143）；
// 再启用重走能力确认。
func TestHostRevokeGrantDisables(t *testing.T) {
	on := true
	var persisted map[string]State
	conf := &fakeConfirm{answers: []bool{true}}
	dial := &fakeDial{}
	h := New(Deps{
		Dial:    dial.dialer(),
		Confirm: conf,
		ConfigServers: map[string]MCPServer{
			"web": {MCPConfig: MCPConfig{Transport: "stdio", Command: "srv"}, Capabilities: []string{"network"}},
		},
		States:  map[string]State{"web": {Enabled: &on, Granted: []string{"network"}}},
		Persist: func(s map[string]State) error { persisted = s; return nil },
	})
	h.Start(context.Background())
	defer h.Close()
	waitFor(t, func() bool { return statusOf(h, "web") == StatusReady }, "初始就绪")

	if err := h.RevokeGrant("web", "network"); err != nil {
		t.Fatalf("RevokeGrant: %v", err)
	}
	st := persisted["web"]
	if st.IsEnabled() || len(st.Granted) != 0 {
		t.Fatalf("RevokeGrant 后 state = %+v, want 停用 + 清 granted", st)
	}
	if statusOf(h, "web") != StatusDisabled {
		t.Fatalf("status = %s, want disabled", statusOf(h, "web"))
	}
	if len(h.Ready()) != 0 {
		t.Fatal("撤销后不应有就绪会话")
	}
	// 再启用：能力确认重新弹（conf 有剩余 true）→ 重新授权 + 就绪。
	if err := h.Enable(context.Background(), "web"); err != nil {
		t.Fatalf("Enable: %v", err)
	}
	waitFor(t, func() bool { return statusOf(h, "web") == StatusReady }, "重启用就绪")
	// 预授权（Granted）已在初始态：Start 不弹；重启用才重走能力确认（正好 1 条）。
	if got := len(conf.prompts); got != 1 {
		t.Fatalf("确认提示 = %d, want 1（仅重启用的能力确认）", got)
	}
}

// TestHostRevokeTrust 撤销插件目录来源插件的启动信任：config 来源报错；plugins 来源
// 清指纹 + 断开 + 状态 revoked；再启用重走信任门。
func TestHostRevokeTrust(t *testing.T) {
	on := true
	h1 := New(Deps{
		Dial:          (&fakeDial{}).dialer(),
		ConfigServers: map[string]MCPServer{"web": stdioDecl()},
		States:        map[string]State{"web": {Enabled: &on}},
	})
	if err := h1.RevokeTrust("web"); err == nil || !strings.Contains(err.Error(), "config") {
		t.Fatalf("config 来源 RevokeTrust err = %v, want 报错", err)
	}

	h, conf, persisted, _ := trustHost(t, stdioManifest(), nil)
	h.Start(context.Background())
	defer h.Close()
	if statusOf(h, "p") != StatusReady {
		t.Fatalf("status = %s, want ready", statusOf(h, "p"))
	}
	before := len(conf.prompts)
	if err := h.RevokeTrust("p"); err != nil {
		t.Fatalf("RevokeTrust: %v", err)
	}
	if persisted()["p"].Trusted != "" {
		t.Fatal("RevokeTrust 未清信任指纹")
	}
	if statusOf(h, "p") != StatusRevoked {
		t.Fatalf("status = %s, want revoked", statusOf(h, "p"))
	}
	// 再启用：信任门重走（新确认）。
	if err := h.Enable(context.Background(), "p"); err != nil {
		t.Fatalf("Enable: %v", err)
	}
	if len(conf.prompts) != before+1 {
		t.Fatalf("重启用应重走信任门: prompts %d → %d", before, len(conf.prompts))
	}
	waitFor(t, func() bool { return statusOf(h, "p") == StatusReady }, "重信任后就绪")
}

// contains / countOf 小清单辅助（测试用）。
func contains(list []string, s string) bool { return countOf(list, s) > 0 }

func countOf(list []string, s string) int {
	n := 0
	for _, v := range list {
		if v == s {
			n++
		}
	}
	return n
}

// itoa 小整数转串（测试用，避免额外依赖）。
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

// TestHostUnattendedSkipsApproval 无人值守下信任门与能力授权都**不问也不放行**：
// 没人能批准，插件本次不启动，状态不写入磁盘（下次交互启动重新问）。
func TestHostUnattendedSkipsApproval(t *testing.T) {
	unattended := func(context.Context) bool { return true }

	t.Run("能力授权", func(t *testing.T) {
		dial := &fakeDial{}
		conf := &fakeConfirm{} // 脚本为空：一旦问就报错
		persists := 0
		h := New(Deps{
			Dial:       dial.dialer(),
			Confirm:    conf,
			Unattended: unattended,
			ConfigServers: map[string]MCPServer{
				"web": {MCPConfig: MCPConfig{Transport: "stdio", Command: "x"}, Capabilities: []string{"network"}},
			},
			Persist: func(map[string]State) error { persists++; return nil },
		})
		h.Start(context.Background())
		defer h.Close()
		if statusOf(h, "web") != StatusRevoked || dial.callCount() != 0 {
			t.Fatalf("status = %s dial = %d, want revoked/0", statusOf(h, "web"), dial.callCount())
		}
		if len(conf.prompts) != 0 {
			t.Fatalf("无人值守不该问用户: %v", conf.prompts)
		}
		if persists != 0 {
			t.Fatalf("不该写入磁盘授权（下次启动要重问）: %d 次", persists)
		}
	})

	t.Run("信任门", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(dir, "loose"), 0o755); err != nil {
			t.Fatal(err)
		}
		manifest := `{"name":"loose","mcp":{"transport":"stdio","command":"x"}}`
		if err := os.WriteFile(filepath.Join(dir, "loose", "plugin.json"), []byte(manifest), 0o644); err != nil {
			t.Fatal(err)
		}
		dial := &fakeDial{}
		conf := &fakeConfirm{}
		persists := 0
		h := New(Deps{
			Dial:       dial.dialer(),
			Confirm:    conf,
			Unattended: unattended,
			PluginsDir: dir,
			Persist:    func(map[string]State) error { persists++; return nil },
		})
		h.Start(context.Background())
		defer h.Close()
		if statusOf(h, "loose") != StatusRevoked || dial.callCount() != 0 {
			t.Fatalf("status = %s dial = %d, want revoked/0", statusOf(h, "loose"), dial.callCount())
		}
		if len(conf.prompts) != 0 || persists != 0 {
			t.Fatalf("不该问也不该写入磁盘: prompts=%v persists=%d", conf.prompts, persists)
		}
	})
}
