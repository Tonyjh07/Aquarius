//go:build !windows

package platform

import (
	"errors"
	"testing"
)

// TestNotifyUnsupported 非 Windows 无进程内托盘气泡：报不支持，装配根据此跳过通知输出。
func TestNotifyUnsupported(t *testing.T) {
	t.Parallel()
	p := New(Config{})
	if p.NotifySupported() {
		t.Fatal("非 Windows 不应报告支持进程内通知")
	}
	if err := p.Notify("Aquarius", "正文", "C1"); !errors.Is(err, ErrNotifyUnsupported) {
		t.Fatalf("err = %v, want ErrNotifyUnsupported", err)
	}
}
