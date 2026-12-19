//go:build windows

// Package computerwin Windows 上的桌面操作实现（§5.24）：能力协商、窗口清单、
// UIA 读树与动作、窗口与整桌面截图（截屏复用 screencap，D408/D409）。
//
// 本进程自己的窗口可以列出与截图（截图走 GDI/PrintWindow，不经 UIA），但 Snapshot 与 Act
// 一律拒绝：同进程的 UIA 调用会在本进程 UI 线程上同步互等。DesktopState 判定当前会话
// 有没有可用的交互桌面。
package computerwin

import (
	"fmt"
	"strings"
	"syscall"
	"unsafe"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

var (
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	user32   = syscall.NewLazyDLL("user32.dll")
	wtsapi32 = syscall.NewLazyDLL("wtsapi32.dll")

	procProcessIDToSessionID        = kernel32.NewProc("ProcessIdToSessionId")
	procGetCurrentProcessID         = kernel32.NewProc("GetCurrentProcessId")
	procOpenInputDesktop            = user32.NewProc("OpenInputDesktop")
	procCloseDesktop                = user32.NewProc("CloseDesktop")
	procGetUserObjectInformationW   = user32.NewProc("GetUserObjectInformationW")
	procWTSQuerySessionInformationW = wtsapi32.NewProc("WTSQuerySessionInformationW")
	procWTSFreeMemory               = wtsapi32.NewProc("WTSFreeMemory")
)

const (
	desktopReadObjects = 0x0001
	uoiName            = 2

	wtsCurrentSession = 0xFFFFFFFF
	wtsConnectState   = 8
	wtsActive         = 0
	wtsDisconnected   = 4
)

// DesktopState 判定当前会话有没有可用的交互桌面。
//
// 这是 S0 要落的那条实测：server 产物常跑在服务或断开的远程会话里，那种环境下窗口列表为空、
// 快照全错。判据三条，都只用 Win32：
//
//  1. 进程在 session 0 → 没有交互桌面（服务会话）。
//  2. 当前会话的连接状态不是 active（如断开的 RDP 会话）→ 没有交互桌面。
//  3. 打开输入桌面，桌面名不是 `Default` → 锁屏（输入桌面切到了 `Winlogon`）。
//
// 第 2 条不能拿进程会话与 WTSGetActiveConsoleSessionId 比较：RDP 活跃会话的进程会话号
// 与控制台会话号本来就不相等，那样会把已连接、有真实桌面的 RDP 会话误判为没有桌面。
//
// 返回的 reason 是英文短句，只进日志；界面文案由调用方按状态取表。
func DesktopState() (port.DesktopState, string) {
	pid, _, _ := procGetCurrentProcessID.Call()
	var session uint32
	if ok, _, err := procProcessIDToSessionID.Call(pid, uintptr(unsafe.Pointer(&session))); ok == 0 {
		return classifyDesktop(desktopFacts{sessionErr: err.Error()})
	}
	if session == 0 {
		return classifyDesktop(desktopFacts{session: session, sessionOK: true})
	}
	var buf unsafe.Pointer
	var n uint32
	ok, _, err := procWTSQuerySessionInformationW.Call(
		0, wtsCurrentSession, wtsConnectState,
		uintptr(unsafe.Pointer(&buf)), uintptr(unsafe.Pointer(&n)),
	)
	if ok == 0 {
		return classifyDesktop(desktopFacts{
			session: session, sessionOK: true,
			connectErr: err.Error(),
		})
	}
	if n < 4 {
		procWTSFreeMemory.Call(uintptr(buf))
		return classifyDesktop(desktopFacts{
			session: session, sessionOK: true,
			connectErr: "short connect state",
		})
	}
	connect := *(*uint32)(buf)
	procWTSFreeMemory.Call(uintptr(buf))
	if connect != wtsActive {
		return classifyDesktop(desktopFacts{
			session: session, sessionOK: true,
			connectOK: true, connect: connect,
		})
	}
	handle, _, err := procOpenInputDesktop.Call(0, 0, desktopReadObjects)
	if handle == 0 {
		return classifyDesktop(desktopFacts{
			session: session, sessionOK: true,
			connectOK: true, connect: connect,
			openErr: err.Error(),
		})
	}
	defer procCloseDesktop.Call(handle)
	var nameBuf [64]uint16
	var need uint32
	if ok, _, _ := procGetUserObjectInformationW.Call(
		handle, uoiName,
		uintptr(unsafe.Pointer(&nameBuf[0])), uintptr(len(nameBuf)*2),
		uintptr(unsafe.Pointer(&need)),
	); ok == 0 {
		return classifyDesktop(desktopFacts{
			session: session, sessionOK: true,
			connectOK: true, connect: connect,
			openOK: true,
		})
	}
	return classifyDesktop(desktopFacts{
		session: session, sessionOK: true,
		connectOK: true, connect: connect,
		openOK: true, nameOK: true, name: syscall.UTF16ToString(nameBuf[:]),
	})
}

// desktopFacts 一次探测拿到的原始事实，分类逻辑单独成函数以便测试覆盖各分支。
type desktopFacts struct {
	session    uint32
	sessionOK  bool
	sessionErr string
	connectOK  bool
	connect    uint32
	connectErr string
	openOK     bool
	openErr    string
	nameOK     bool
	name       string
}

func classifyDesktop(f desktopFacts) (port.DesktopState, string) {
	if !f.sessionOK {
		return port.DesktopUnavailable, "cannot resolve this process session: " + f.sessionErr
	}
	if f.session == 0 {
		return port.DesktopNoDesktop, "this process runs outside an interactive session"
	}
	if !f.connectOK {
		return port.DesktopUnavailable, "cannot query this session's connection state: " + f.connectErr
	}
	if f.connect != wtsActive {
		if f.connect == wtsDisconnected {
			return port.DesktopNoDesktop, "this session is disconnected"
		}
		return port.DesktopNoDesktop, fmt.Sprintf("this session is not active (state %d)", f.connect)
	}
	if !f.openOK {
		return port.DesktopNoDesktop, "cannot open the input desktop: " + f.openErr
	}
	if !f.nameOK {
		return port.DesktopUnavailable, "cannot read the input desktop name"
	}
	if !strings.EqualFold(f.name, "Default") {
		return port.DesktopLocked, "the input desktop is " + f.name
	}
	return port.DesktopOK, ""
}
