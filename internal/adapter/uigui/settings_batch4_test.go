package uigui

import (
	"testing"

	"gioui.org/io/input"
	"gioui.org/layout"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// batch4Mem 记忆来源管理面的最小替身（只测打开按钮的命令投递）。
type batch4Mem struct{}

func (batch4Mem) MemoryOptions() MemoryOptions {
	return MemoryOptions{Source: "builtin", Active: "builtin"}
}
func (batch4Mem) SetMemorySource(string) error { return nil }

// eventsGtx 只带事件源的布局上下文：Events 只需要它来读控件 Update。
func eventsGtx() layout.Context {
	return layout.Context{Source: new(input.Router).Source()}
}

// takeUICommand 取走界面投出的一条命令；没有即失败。
func takeUICommand(t *testing.T, u *UI) port.Command {
	t.Helper()
	select {
	case in := <-u.inCh:
		if in.Command == nil {
			t.Fatalf("投出了非命令输入: %+v", in)
		}
		return *in.Command
	default:
		t.Fatal("inCh 未收到命令")
		return port.Command{}
	}
}

// TestMemoryOpenButtonsPostMemoryCommand 记忆页两个打开按钮经 /memory 命令通道投递：
// 全局带 global，本会话带当前会话 ID；没有会话 ID 时那颗按钮不投递。
func TestMemoryOpenButtonsPostMemoryCommand(t *testing.T) {
	t.Parallel()
	u := &UI{inCh: make(chan port.UserInput, 8)}
	f := newSettingsFormState()
	f.mem = batch4Mem{}
	f.sess.view = SessionSettingsView{Wired: true, SessionID: "conv-abc"}
	gtx := eventsGtx()

	f.memOpenGlobal.Click()
	memoryPage{}.Events(gtx, u, f)
	if cmd := takeUICommand(t, u); cmd.Name != "memory" || len(cmd.Args) != 1 || cmd.Args[0] != "global" {
		t.Fatalf("全局记忆命令 = %+v", cmd)
	}
	if f.memErr || f.memStatus != i18nT("ui.page.memory.open_sent") {
		t.Fatalf("状态 = %q err=%v", f.memStatus, f.memErr)
	}

	f.memOpenSession.Click()
	memoryPage{}.Events(gtx, u, f)
	if cmd := takeUICommand(t, u); cmd.Name != "memory" || len(cmd.Args) != 1 || cmd.Args[0] != "conv-abc" {
		t.Fatalf("本会话记忆命令 = %+v", cmd)
	}

	// 会话 ID 为空：按钮置灰，点击不投递。
	f.sess.view.SessionID = ""
	f.memOpenSession.Click()
	memoryPage{}.Events(gtx, u, f)
	select {
	case in := <-u.inCh:
		t.Fatalf("无会话 ID 不该投递命令: %+v", in)
	default:
	}
}

// TestSessionCompactNowNeedsConfirm 立即压缩：第一次点只进入确认态、不投命令；确认后
// 走 /compact 命令通道；取消退回按钮态。结果状态行回灌。
func TestSessionCompactNowNeedsConfirm(t *testing.T) {
	t.Parallel()
	u := &UI{inCh: make(chan port.UserInput, 4)}
	f := newSettingsFormState()
	f.sess.admin = &fakeSessionAdmin{view: SessionSettingsView{Wired: true}}
	f.sess.view = SessionSettingsView{Wired: true}
	gtx := eventsGtx()

	f.sess.compactNow.Click()
	sessionPage{}.Events(gtx, u, f)
	if !f.sess.compactConfirm {
		t.Fatal("第一次点应进入确认态")
	}
	if len(u.inCh) != 0 {
		t.Fatalf("未确认不该投命令: %d", len(u.inCh))
	}
	// 取消：回到按钮态。
	f.sess.compactCancel.Click()
	sessionPage{}.Events(gtx, u, f)
	if f.sess.compactConfirm {
		t.Fatal("取消后应退出确认态")
	}
	// 再进确认并确认：投 /compact。
	f.sess.compactNow.Click()
	sessionPage{}.Events(gtx, u, f)
	f.sess.compactDo.Click()
	sessionPage{}.Events(gtx, u, f)
	if cmd := takeUICommand(t, u); cmd.Name != "compact" || len(cmd.Args) != 0 {
		t.Fatalf("压缩命令 = %+v", cmd)
	}
	if f.sess.err || f.sess.status == "" {
		t.Fatalf("状态 = %q err=%v", f.sess.status, f.sess.err)
	}
}

// TestLogsDiagButtonsPostCommands 日志页「诊断与审计」八颗按钮各投对应命令。
func TestLogsDiagButtonsPostCommands(t *testing.T) {
	t.Parallel()
	want := []string{"doctor", "diag", "audit", "context", "raw", "lore", "code", "watch"}
	u := &UI{inCh: make(chan port.UserInput, 16)}
	f := newSettingsFormState()
	gtx := eventsGtx()
	if len(logDiagActions) != len(want) {
		t.Fatalf("诊断按钮 = %d, want %d", len(logDiagActions), len(want))
	}
	for i, name := range want {
		f.logDiagBtns[i].Click()
		logsPage{}.Events(gtx, u, f)
		if cmd := takeUICommand(t, u); cmd.Name != name {
			t.Fatalf("按钮 %d 命令 = %q, want %q", i, cmd.Name, name)
		}
		if f.logErr || f.logStatus != i18nT("ui.page.logs.diag_sent") {
			t.Fatalf("按钮 %d 状态 = %q err=%v", i, f.logStatus, f.logErr)
		}
	}
}

// TestPluginsReloadAndOpenDir 插件页：重新扫描走异步通道回灌状态并重建清单；
// 打开插件目录走平台 OpenPath。
func TestPluginsReloadAndOpenDir(t *testing.T) {
	t.Parallel()
	u := &UI{inCh: make(chan port.UserInput, 4), plat: newFakePlat()}
	admin := &fakePluginAdmin{
		list: []PluginState{{Name: "memory", State: "active", Enabled: true}},
		dir:  `C:\profile\plugins`,
	}
	f := newSettingsFormState()
	f.plug.admin = admin
	f.plugRes = make(chan plugActionResult, 4)
	gtx := eventsGtx()

	f.plug.reloadBtn.Click()
	pluginsPage{}.Events(gtx, u, f)
	r := <-f.plugRes
	f.plugRes <- r // drain 读出同一条结果
	f.drainPlugResults()
	if admin.reloads != 1 {
		t.Fatalf("Reload 调用 = %d, want 1", admin.reloads)
	}
	if f.plug.err || f.plug.status == "" {
		t.Fatalf("状态 = %q err=%v", f.plug.status, f.plug.err)
	}

	f.plug.dirBtn.Click()
	pluginsPage{}.Events(gtx, u, f)
	openPaths := fakeOf(u).OpenPaths
	if len(openPaths) != 1 || openPaths[0] != `C:\profile\plugins` {
		t.Fatalf("打开目录 = %v", openPaths)
	}
	if f.plug.status != i18nT("ui.page.plugins.dir_opened") {
		t.Fatalf("状态 = %q", f.plug.status)
	}
}

// TestProviderModelCacheCostAndCurrencyPatch 缓存三格与币种：快照回显区分「空」与「0」；
// patch 逐格带上；非法币种与负缓存价在表单侧拦住。
func TestProviderModelCacheCostAndCurrencyPatch(t *testing.T) {
	t.Parallel()
	mgr := &fakeProviderMgr{snap: []ProviderSnapshot{{
		Name: "a", BaseURL: "http://a/v1", Primary: true,
		Models: []ProviderModelSnapshot{{
			Name: "m1", Enabled: true, CostIn: 2, CostOut: 8, Currency: "CNY",
			CostCacheRead: testFloatPtr(0), CostCacheWrite: testFloatPtr(0.5),
		}},
	}}}
	u := newHeadless(t, Options{ProviderMgr: mgr})
	f := newSettingsForm(u)
	mf := f.provs[0].modelForms[0]
	if mf.currency.Text() != "CNY" || mf.costCacheRead.Text() != "0" ||
		mf.costCacheWrite.Text() != "0.5" || mf.costCacheWrite1h.Text() != "" {
		t.Fatalf("回显 = (%q,%q,%q,%q)", mf.currency.Text(), mf.costCacheRead.Text(),
			mf.costCacheWrite.Text(), mf.costCacheWrite1h.Text())
	}

	u.applyProviderChanges(f)
	if len(mgr.applied) != 1 {
		t.Fatalf("apply 次数 = %d", len(mgr.applied))
	}
	got := mgr.applied[0][0].Models[0]
	if got.Currency != "CNY" || got.CostCacheRead == nil || *got.CostCacheRead != 0 ||
		got.CostCacheWrite == nil || *got.CostCacheWrite != 0.5 || got.CostCacheWrite1h != nil {
		t.Fatalf("patch 缓存价 = %+v", got)
	}

	// 重新取表单（apply 后已重建）：非法币种被拦。
	mf = f.provs[0].modelForms[0]
	mf.currency.SetText("US")
	u.applyProviderChanges(f)
	if len(mgr.applied) != 1 || !f.provErr || f.provStatus != i18n.Tf("ui.settings.prov.bad_currency", "model", "m1") {
		t.Fatalf("非法币种应被拦: applied=%d err=%v status=%q", len(mgr.applied), f.provErr, f.provStatus)
	}
	// 负缓存价被拦。
	mf.currency.SetText("usd")
	mf.costCacheRead.SetText("-1")
	u.applyProviderChanges(f)
	if len(mgr.applied) != 1 || !f.provErr {
		t.Fatalf("负缓存价应被拦: applied=%d err=%v status=%q", len(mgr.applied), f.provErr, f.provStatus)
	}
}

// i18nT 文案表取值（测试里断言与界面同源）。
func i18nT(key string) string {
	return i18n.T(key)
}

func testFloatPtr(v float64) *float64 { return &v }
