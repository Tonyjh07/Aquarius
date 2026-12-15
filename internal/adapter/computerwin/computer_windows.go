//go:build windows

package computerwin

import (
	"context"
	"encoding/json"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

// New Windows 实现（S0：能力协商已接，读树与动作未接）。
func New() port.Computer { return computer{} }

type computer struct{}

// Capabilities 能力协商：桌面状态取真实探测结果，读树能力在 S1 之前如实报 false。
func (computer) Capabilities() port.ComputerCapabilities {
	state, reason := DesktopState()
	return port.ComputerCapabilities{
		Platform:        "windows",
		Desktop:         state,
		Accessibility:   false, // S1 接 UIA 后置 true
		ScreenRecording: true,
		Reason:          reason,
	}
}

func (computer) Apps(ctx context.Context) ([]port.ComputerApp, error) {
	return nil, port.ErrComputerUnsupported
}

func (computer) Windows(ctx context.Context, app port.ComputerAppID) ([]port.ComputerWindow, error) {
	return nil, port.ErrComputerUnsupported
}

func (computer) Snapshot(ctx context.Context, req port.ComputerSnapshotRequest) (port.ComputerSnapshot, error) {
	return port.ComputerSnapshot{}, port.ErrComputerUnsupported
}

func (computer) Act(ctx context.Context, id port.ComputerSnapshotID, el port.ComputerElementID, action string, arg json.RawMessage) (port.ComputerActResult, error) {
	return port.ComputerActResult{}, port.ErrComputerUnsupported
}

func (computer) Screenshot(ctx context.Context, win port.ComputerWindowID) (port.Image, error) {
	return port.Image{}, port.ErrComputerUnsupported
}

var _ port.Computer = computer{}
