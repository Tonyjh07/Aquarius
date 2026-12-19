//go:build !windows

package screencap

import (
	"context"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

// Windows 非 Windows 平台没有实现，返回端口层的「本平台不支持」哨兵。
func Windows(context.Context) ([]WindowInfo, error) {
	return nil, port.ErrComputerUnsupported
}

// Screen 非 Windows 平台没有实现。
func Screen(context.Context) (port.Image, error) {
	return port.Image{}, port.ErrComputerUnsupported
}

// Window 非 Windows 平台没有实现。
func Window(context.Context, uintptr) (port.Image, error) {
	return port.Image{}, port.ErrComputerUnsupported
}
