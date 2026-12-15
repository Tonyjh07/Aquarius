//go:build windows

package computerwin

import (
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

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
