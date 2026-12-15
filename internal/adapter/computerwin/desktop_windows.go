//go:build windows

// Package computerwin Windows 上的桌面操作实现（§5.24）。
//
// S0 只落桌面可用性探测：UIA 绑窗口读树在 S1（1.7）。在此之前能力协商里
// Accessibility 如实报 false，两个工具因此不注册——桩和「半接」用同一条判据，
// 不必让工具层知道哪一步接了、哪一步没接。
package computerwin

import (
	"strings"
	"syscall"
	"unsafe"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

var (
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	user32   = syscall.NewLazyDLL("user32.dll")

	procWTSGetActiveConsoleSessionID = kernel32.NewProc("WTSGetActiveConsoleSessionId")
	procProcessIDToSessionID         = kernel32.NewProc("ProcessIdToSessionId")
	procGetCurrentProcessID          = kernel32.NewProc("GetCurrentProcessId")
	procOpenInputDesktop             = user32.NewProc("OpenInputDesktop")
	procCloseDesktop                 = user32.NewProc("CloseDesktop")
	procGetUserObjectInformationW    = user32.NewProc("GetUserObjectInformationW")
)

const (
	desktopReadObjects = 0x0001
	uoiName            = 2
)

// DesktopState 判定当前会话有没有可用的交互桌面。
//
// 这是 S0 要落的那条实测：server 产物常跑在服务或断开的远程会话里，那种环境下窗口列表为空、
// 快照全错。判据两条，都只用 Win32：
//
//  1. 进程所在会话与活动控制台会话不是同一个 → 没有交互桌面（服务会话、断开的 RDP 会话）。
//  2. 打开输入桌面，桌面名不是 `Default` → 锁屏（输入桌面切到了 `Winlogon`）。
//
// 返回的 reason 是英文短句，只进日志；界面文案由调用方按状态取表。
func DesktopState() (port.DesktopState, string) {
	active, _, _ := procWTSGetActiveConsoleSessionID.Call()
	if int32(uint32(active)) == -1 {
		return port.DesktopNoDesktop, "no console session is active"
	}
	pid, _, _ := procGetCurrentProcessID.Call()
	var session uint32
	if ok, _, err := procProcessIDToSessionID.Call(pid, uintptr(unsafe.Pointer(&session))); ok == 0 {
		return port.DesktopUnavailable, "cannot resolve this process session: " + err.Error()
	}
	if session != uint32(active) {
		return port.DesktopNoDesktop, "this process runs outside the console session"
	}
	handle, _, err := procOpenInputDesktop.Call(0, 0, desktopReadObjects)
	if handle == 0 {
		return port.DesktopNoDesktop, "cannot open the input desktop: " + err.Error()
	}
	defer procCloseDesktop.Call(handle)
	var buf [64]uint16
	var need uint32
	if ok, _, _ := procGetUserObjectInformationW.Call(
		handle, uoiName,
		uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)*2),
		uintptr(unsafe.Pointer(&need)),
	); ok == 0 {
		return port.DesktopUnavailable, "cannot read the input desktop name"
	}
	if name := syscall.UTF16ToString(buf[:]); !strings.EqualFold(name, "Default") {
		return port.DesktopLocked, "the input desktop is " + name
	}
	return port.DesktopOK, ""
}
