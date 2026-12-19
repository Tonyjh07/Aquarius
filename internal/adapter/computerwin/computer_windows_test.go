//go:build windows

package computerwin

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/port"
	"github.com/go-ole/go-ole"
)

// TestClassifyDesktop 分类逻辑覆盖服务会话、断开的 RDP 会话、锁屏与正常桌面。
func TestClassifyDesktop(t *testing.T) {
	cases := []struct {
		name       string
		facts      desktopFacts
		want       port.DesktopState
		wantReason string
	}{
		{"session resolve error", desktopFacts{sessionErr: "boom"},
			port.DesktopUnavailable, "cannot resolve this process session: boom"},
		// session 0（服务会话）已实测；没有交互桌面。
		{"session zero", desktopFacts{session: 0, sessionOK: true},
			port.DesktopNoDesktop, "this process runs outside an interactive session"},
		{"query connect state failed", desktopFacts{session: 3, sessionOK: true, connectErr: "denied"},
			port.DesktopUnavailable, "cannot query this session's connection state: denied"},
		// 断开的 RDP 会话（WTSDisconnected）已实测；活跃 RDP 会话（WTSActive）不是这个分支。
		{"disconnected session", desktopFacts{session: 3, sessionOK: true, connectOK: true, connect: wtsDisconnected},
			port.DesktopNoDesktop, "this session is disconnected"},
		{"inactive session", desktopFacts{session: 3, sessionOK: true, connectOK: true, connect: 1},
			port.DesktopNoDesktop, "this session is not active (state 1)"},
		{"open input desktop failed", desktopFacts{session: 3, sessionOK: true, connectOK: true, connect: wtsActive, openErr: "denied"},
			port.DesktopNoDesktop, "cannot open the input desktop: denied"},
		{"read desktop name failed", desktopFacts{session: 3, sessionOK: true, connectOK: true, connect: wtsActive, openOK: true},
			port.DesktopUnavailable, "cannot read the input desktop name"},
		{"locked desktop", desktopFacts{session: 3, sessionOK: true, connectOK: true, connect: wtsActive, openOK: true, nameOK: true, name: "Winlogon"},
			port.DesktopLocked, "the input desktop is Winlogon"},
		{"normal desktop", desktopFacts{session: 3, sessionOK: true, connectOK: true, connect: wtsActive, openOK: true, nameOK: true, name: "Default"},
			port.DesktopOK, ""},
	}
	for _, c := range cases {
		got, reason := classifyDesktop(c.facts)
		if got != c.want || reason != c.wantReason {
			t.Errorf("%s: got (%q, %q), want (%q, %q)", c.name, got, reason, c.want, c.wantReason)
		}
	}
}

// 探测必须给出四态里的一个、且不挂；有桌面时 reason 为空。
func TestDesktopState(t *testing.T) {
	state, reason := DesktopState()
	t.Logf("desktop state = %q reason = %q", state, reason)
	switch state {
	case port.DesktopOK, port.DesktopNoDesktop, port.DesktopLocked, port.DesktopUnavailable:
	default:
		t.Fatalf("unexpected desktop state %q", state)
	}
	if state == port.DesktopOK && reason != "" {
		t.Fatalf("ok state must not carry a reason, got %q", reason)
	}
	if state != port.DesktopOK && reason == "" {
		t.Fatalf("state %q must explain itself", state)
	}
}

// S1 能力面：Windows 的 UIA 与截屏都报 true；能否读/操作只看桌面是否可用。
func TestCapabilities(t *testing.T) {
	caps := New().Capabilities()
	if caps.Platform != "windows" {
		t.Fatalf("platform = %q", caps.Platform)
	}
	if !caps.Accessibility {
		t.Fatal("accessibility must be true with UIA wired")
	}
	if !caps.ScreenRecording {
		t.Fatal("screen recording must be true with window capture wired")
	}
	if len(caps.Routes) != 1 || caps.Routes[0] != port.RouteAccessibility {
		t.Fatalf("routes = %v, want [%s]", caps.Routes, port.RouteAccessibility)
	}
	if caps.Desktop != port.DesktopOK {
		if caps.Readable() || caps.Actable() {
			t.Fatalf("desktop %q must not report readable/actable", caps.Desktop)
		}
		return
	}
	if !caps.Readable() || !caps.Actable() {
		t.Fatal("ok desktop with UIA and capture must be readable and actable")
	}
}

func TestAppAndWindowIDs(t *testing.T) {
	app := appIDFromPID(4321)
	if pid, ok := parseAppID(app); !ok || pid != 4321 {
		t.Fatalf("parseAppID(%q) = %d, %v", app, pid, ok)
	}
	for _, bad := range []port.ComputerAppID{"", "app:", "app:0", "app:-3", "app:x", "pid:9"} {
		if _, ok := parseAppID(bad); ok {
			t.Fatalf("parseAppID(%q) should fail", bad)
		}
	}
	win := windowIDFromHandle(4321, 0x1a2b)
	if pid, hwnd, ok := parseWindowID(win); !ok || pid != 4321 || hwnd != 0x1a2b {
		t.Fatalf("parseWindowID(%q) = %d, %#x, %v", win, pid, hwnd, ok)
	}
	for _, bad := range []port.ComputerWindowID{"", "win:1", "win:x:1", "win:0:1", "win:1:zz", "win:1:0", "other:1:2"} {
		if _, _, ok := parseWindowID(bad); ok {
			t.Fatalf("parseWindowID(%q) should fail", bad)
		}
	}
}

func TestParseSetValueArg(t *testing.T) {
	good := []struct {
		raw  string
		want string
	}{
		{`"hello"`, "hello"},
		{`""`, ""},
		{` "with space" `, "with space"},
	}
	for _, c := range good {
		got, err := parseSetValueArg(json.RawMessage(c.raw))
		if err != nil || got != c.want {
			t.Errorf("parseSetValueArg(%s) = %q, %v; want %q", c.raw, got, err, c.want)
		}
	}
	for _, raw := range []string{``, `null`, `123`, `true`, `["x"]`, `{"x":1}`, `"unterminated`} {
		if got, err := parseSetValueArg(json.RawMessage(raw)); err == nil {
			t.Errorf("parseSetValueArg(%s) = %q, want error", raw, got)
		}
	}
}

func TestMapUIAError(t *testing.T) {
	if mapUIAError(nil) != nil {
		t.Fatal("nil should stay nil")
	}
	wrapped := errors.Join(errors.New("outer"), port.ErrComputerStaleSnapshot)
	if !errors.Is(mapUIAError(wrapped), port.ErrComputerStaleSnapshot) {
		t.Fatal("sentinel must pass through")
	}
	cases := []struct {
		hr   uintptr
		want error
	}{
		{0x80070005, port.ErrComputerPermission},
		{0x80040201, port.ErrComputerWindowChanged},
		{0x80010108, port.ErrComputerWindowChanged},
		{0x80131505, port.ErrComputerUnresponsive},
		{0x8001011F, port.ErrComputerUnresponsive},
	}
	for _, c := range cases {
		err := mapUIAError(ole.NewError(c.hr))
		if !errors.Is(err, c.want) {
			t.Errorf("hr %#x -> %v, want %v", c.hr, err, c.want)
		}
	}
	other := mapUIAError(ole.NewError(0x80004005))
	if other == nil || !strings.Contains(other.Error(), "UI Automation failed") {
		t.Fatalf("generic COM error = %v, want wrapped UI Automation failure", other)
	}
	plain := mapUIAError(errors.New("provider says no"))
	if plain == nil || plain.Error() != "provider says no" {
		t.Fatalf("plain error = %v", plain)
	}
}

func TestMapActionError(t *testing.T) {
	el := port.ComputerElementID("e7")
	cases := []struct {
		hr   uintptr
		want string
		sent error
	}{
		{0x80040200, "not enabled", nil},
		{0x80070005, "", port.ErrComputerPermission},
		{0x80040201, "", port.ErrComputerWindowChanged},
		{0x80010108, "not enabled", nil}, // 仅确认下列具体报因不混入平台缺失
		{0x80131505, "", port.ErrComputerUnresponsive},
		{0x80040204, "does not support invoke", nil},
		{0x80131509, "could not complete invoke", nil},
	}
	for _, c := range cases {
		if c.hr == 0x80010108 {
			// RPC 断开映射为窗口已变，不是「未启用」。
			err := mapActionError(ole.NewError(c.hr), el, port.ActInvoke)
			if !errors.Is(err, port.ErrComputerWindowChanged) {
				t.Errorf("disconnect -> %v", err)
			}
			continue
		}
		err := mapActionError(ole.NewError(c.hr), el, port.ActInvoke)
		if c.sent != nil {
			if !errors.Is(err, c.sent) {
				t.Errorf("hr %#x -> %v, want %v", c.hr, err, c.sent)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("hr %#x -> %v, want message containing %q", c.hr, err, c.want)
		}
		if errors.Is(err, port.ErrComputerUnsupported) {
			t.Errorf("hr %#x must not degrade to ErrComputerUnsupported", c.hr)
		}
	}
}

// 看门狗到点拒绝返回 ErrComputerUnresponsive，不等卡死的 COM 调用。
func TestWorkerWatchdog(t *testing.T) {
	w := &uiaWorker{ch: make(chan *uiaRequest), watchdog: 40 * time.Millisecond}
	release := make(chan struct{})
	defer close(release)
	go func() {
		<-w.ch // 取走后不关闭 done：模拟 COM 调用卡住
		<-release
	}()
	start := time.Now()
	err := w.do(context.Background(), func(*uiaClient, func() bool) error { return nil })
	if !errors.Is(err, port.ErrComputerUnresponsive) {
		t.Fatalf("err = %v, want ErrComputerUnresponsive", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("watchdog returned after %v", elapsed)
	}
}

// 看门狗返回后请求标成已放弃：排队中的请求不再执行，迟到的闭包也能看到放弃标记。
func TestWorkerMarksTimedOutRequestAbandoned(t *testing.T) {
	w := &uiaWorker{ch: make(chan *uiaRequest), watchdog: 30 * time.Millisecond}
	seen := make(chan *uiaRequest, 1)
	release := make(chan struct{})
	defer close(release)
	ran := make(chan bool, 1)
	fn := func(_ *uiaClient, abandoned func() bool) error {
		ran <- abandoned()
		return nil
	}
	go func() {
		req := <-w.ch
		seen <- req
		<-release // 不关闭 done：模拟卡在 COM 调用里
	}()
	if err := w.do(context.Background(), fn); !errors.Is(err, port.ErrComputerUnresponsive) {
		t.Fatalf("err = %v, want ErrComputerUnresponsive", err)
	}
	req := <-seen
	if req == nil || !req.abandoned.Load() {
		t.Fatal("watchdog 返回后请求应标成已放弃")
	}
	// 迟到的执行拿到的 abandoned() 必须为 true，闭包据此在提交状态/发动作前退出。
	req.fn(nil, func() bool { return req.abandoned.Load() })
	if !<-ran {
		t.Fatal("迟到的闭包应看到放弃标记")
	}
}

// 排队等待也受看门狗约束：线程被占着或卡死时不必等到 ctx 取消。
func TestWorkerQueueWaitWatchdog(t *testing.T) {
	w := &uiaWorker{ch: make(chan *uiaRequest), watchdog: 30 * time.Millisecond}
	start := time.Now()
	err := w.do(context.Background(), func(*uiaClient, func() bool) error { return nil })
	if !errors.Is(err, port.ErrComputerUnresponsive) {
		t.Fatalf("err = %v, want ErrComputerUnresponsive", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("queue watchdog returned after %v", elapsed)
	}
}

// ctx 取消耗 wx 的看门狗：返回 ctx.Err()（context canceled 原样）。
func TestWorkerContextCancel(t *testing.T) {
	w := &uiaWorker{ch: make(chan *uiaRequest), watchdog: 5 * time.Second}
	release := make(chan struct{})
	defer close(release)
	go func() {
		<-w.ch
		<-release
	}()
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(20 * time.Millisecond)
		cancel()
	}()
	start := time.Now()
	err := w.do(ctx, func(*uiaClient, func() bool) error { return nil })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("cancel returned after %v", elapsed)
	}
}

// ctx 自带超时也归为不可响应；调用前已取消的 ctx 直接返回，不排队。
func TestWorkerContextDeadline(t *testing.T) {
	w := &uiaWorker{ch: make(chan *uiaRequest), watchdog: 5 * time.Second}
	release := make(chan struct{})
	defer close(release)
	go func() {
		<-w.ch
		<-release
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
	defer cancel()
	if err := w.do(ctx, func(*uiaClient, func() bool) error { return nil }); !errors.Is(err, port.ErrComputerUnresponsive) {
		t.Fatalf("deadline err = %v, want ErrComputerUnresponsive", err)
	}
	canceled, cancelNow := context.WithCancel(context.Background())
	cancelNow()
	if err := w.do(canceled, func(*uiaClient, func() bool) error { return nil }); !errors.Is(err, context.Canceled) {
		t.Fatalf("pre-canceled err = %v, want context.Canceled", err)
	}
}
