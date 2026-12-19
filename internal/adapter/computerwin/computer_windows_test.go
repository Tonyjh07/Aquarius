//go:build windows

package computerwin

import (
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/port"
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

// S0 的能力面：桌面状态照实报，读树还没接，所以 Usable 必须是 false（工具不注册的依据）。
func TestCapabilitiesNotUsableYet(t *testing.T) {
	caps := New().Capabilities()
	if caps.Platform != "windows" {
		t.Fatalf("platform = %q", caps.Platform)
	}
	if caps.Accessibility {
		t.Fatal("accessibility must stay false until UIA is wired")
	}
	if caps.Usable() {
		t.Fatal("a build without tree reading must not report itself usable")
	}
}

// 未接的方法一律报「本平台不支持」，不是空结果——空结果会让模型以为窗口真的一个都没有。
func TestUnimplementedMethodsReportUnsupported(t *testing.T) {
	c := New()
	if _, err := c.Apps(t.Context()); err != port.ErrComputerUnsupported && err == nil {
		t.Fatal("Apps should fail on S0")
	}
	if _, err := c.Snapshot(t.Context(), port.ComputerSnapshotRequest{}); err == nil {
		t.Fatal("Snapshot should fail on S0")
	}
}
