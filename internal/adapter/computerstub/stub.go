// Package computerstub 桌面操作端口的桩：本平台还没接入时如实报「没有」。
//
// 存在的意义是让装配根不必按平台写分叉：所有平台都拿得到一份 port.Computer，能力协商里
// 报 DesktopUnavailable、Accessibility=false，两个工具因此不注册。等某个平台补上实现，
// 换掉这一个构造即可，端口与工具层不动。
package computerstub

import (
	"context"
	"encoding/json"
	"runtime"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

// New 返回桩实现。
func New() port.Computer { return stub{platform: runtime.GOOS} }

type stub struct{ platform string }

func (s stub) Capabilities() port.ComputerCapabilities {
	return port.ComputerCapabilities{
		Platform: s.platform,
		Desktop:  port.DesktopUnavailable,
		Reason:   "desktop control is not implemented on this platform yet",
	}
}

func (s stub) Apps(ctx context.Context) ([]port.ComputerApp, error) {
	return nil, port.ErrComputerUnsupported
}

func (s stub) Windows(ctx context.Context, app port.ComputerAppID) ([]port.ComputerWindow, error) {
	return nil, port.ErrComputerUnsupported
}

func (s stub) Snapshot(ctx context.Context, req port.ComputerSnapshotRequest) (port.ComputerSnapshot, error) {
	return port.ComputerSnapshot{}, port.ErrComputerUnsupported
}

func (s stub) Act(ctx context.Context, id port.ComputerSnapshotID, el port.ComputerElementID, action string, arg json.RawMessage) (port.ComputerActResult, error) {
	return port.ComputerActResult{}, port.ErrComputerUnsupported
}

func (s stub) Screenshot(ctx context.Context, win port.ComputerWindowID) (port.Image, error) {
	return port.Image{}, port.ErrComputerUnsupported
}

func (s stub) Screen(ctx context.Context) (port.Image, error) {
	return port.Image{}, port.ErrComputerUnsupported
}

var _ port.Computer = stub{}
