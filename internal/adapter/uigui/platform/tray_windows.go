//go:build windows

// 托盘图标（Windows）：Shell_NotifyIconW 增删、内嵌 ico 解析呈现与托盘右键菜单
// 呈现入口（菜单项集回调宿主现取，见 shell_windows.go 的 PostMenu 与 menu_windows.go）。
package platform

import (
	"fmt"
	"strings"
	"unicode/utf16"

	"github.com/Tonyjh07/Aquarius/internal/port"
	"syscall"
	"unsafe"
)

var shell32 = syscall.NewLazyDLL("shell32.dll")

var (
	procShellNotifyIconW         = shell32.NewProc("Shell_NotifyIconW")
	procLoadIconW                = user32.NewProc("LoadIconW")
	procCreateIconFromResourceEx = user32.NewProc("CreateIconFromResourceEx")
)

// 托盘常量（Win32 头文件取值）。
const (
	trayCallback = wmApp + 1 // 托盘回调消息

	nimAdd    = 0x00000000
	nimModify = 0x00000001
	nimDelete = 0x00000002
	nifIcon   = 0x00000002
	nifTip    = 0x00000004
	nifMsg    = 0x00000001
	nifInfo   = 0x00000010

	niifInfo = 0x00000001

	// ninBalloonUserClick 用户点击气泡时的托盘回调通知码（lParam 低 16 位）。
	ninBalloonUserClick = 0x0405

	idIApplication = 32512 // IDI_APPLICATION（图标解析失败的系统回退）

	iconResVersion = 0x30000 // RT_ICON 资源版本（CreateIconFromResourceEx）
)

// notifyIconData：x64 布局与 C 一致。
type notifyIconData struct {
	cbSize           uint32
	hWnd             uintptr
	uID              uint32
	uFlags           uint32
	uCallbackMessage uint32
	hIcon            uintptr
	szTip            [128]uint16
	dwState          uint32
	dwStateMask      uint32
	szInfo           [256]uint16
	uVersion         uint32
	szInfoTitle      [64]uint16
	dwInfoFlags      uint32
	guidItem         [16]byte
	hBalloonIcon     uintptr
}

// addTrayIcon 托盘图标 + 提示（v3 回调：legacy WM_LBUTTONUP/WM_RBUTTONUP）。
func (p *Plat) addTrayIcon(hwnd uintptr) {
	icon := p.trayIcon()
	var nid notifyIconData
	nid.cbSize = uint32(unsafe.Sizeof(nid))
	nid.hWnd = hwnd
	nid.uID = 1
	nid.uFlags = nifIcon | nifTip | nifMsg
	nid.uCallbackMessage = trayCallback
	nid.hIcon = icon
	copy(nid.szTip[:], syscall.StringToUTF16("Aquarius"))
	if r, _, err := procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&nid))); r != 0 {
		p.logf(port.LogInfo, "log.ui.tray_icon_ok", "log.act.continue")
	} else {
		p.logf(port.LogWarn, "log.ui.tray_icon_failed", "log.act.tray_off", "err", err)
	}
}

// trayIcon 托盘图标：内嵌 ico（uigui 侧已解析出 16px 档）→ CreateIconFromResourceEx；
// 未给图标/解析失败回落系统默认图标（spike 规则）。
func (p *Plat) trayIcon() uintptr {
	if b := p.cfg.TrayIcon; len(b) > 0 {
		if h, _, _ := procCreateIconFromResourceEx.Call(
			uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)), 1, iconResVersion, 0, 0); h != 0 {
			return h
		}
	}
	h, _, _ := procLoadIconW.Call(0, idIApplication)
	return h
}

// DropTray 移除托盘图标（NIM_DELETE 自带消息投递，线程无关；幂等）。
// 关窗销毁与退出清理两处调用，防悬浮区残留。
func (p *Plat) DropTray() {
	h := shellHWND.Load()
	if h == 0 {
		return
	}
	var nid notifyIconData
	nid.cbSize = uint32(unsafe.Sizeof(nid))
	nid.hWnd = h
	nid.uID = 1
	procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&nid)))
	shellHWND.Store(0)
}

// Notify 在托盘图标上弹系统气泡（Windows 10+ 由系统呈现为 toast）：进程内调用
// Shell_NotifyIconW，无子进程。title/body 按 Win32 上限截断（标题 63、正文 255 个
// UTF-16 码元，留一个 NUL 位）；tag 原样记住，用户点击气泡时经 Host 回传。
// 失败只返回错误（托盘未就绪 / 调用失败），由调用方记日志。
func (p *Plat) Notify(title, body, tag string) error {
	if strings.TrimSpace(body) == "" {
		return nil
	}
	h := shellHWND.Load()
	if h == 0 {
		return ErrNotifyUnavailable
	}
	nid := balloonNID(h, title, body)
	p.notifyMu.Lock()
	p.notifyTag = tag
	p.notifyMu.Unlock()
	if r, _, err := procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nid))); r == 0 {
		return fmt.Errorf("notify: %w", err)
	}
	return nil
}

// NotifySupported Windows 具备托盘气泡能力（是否已起托盘由 Notify 的返回决定）。
func (p *Plat) NotifySupported() bool { return true }

// balloonNID 组装 NIM_MODIFY + NIF_INFO 的托盘数据结构（纯构造，便于断言字段与截断）。
func balloonNID(hwnd uintptr, title, body string) notifyIconData {
	var nid notifyIconData
	nid.cbSize = uint32(unsafe.Sizeof(nid))
	nid.hWnd = hwnd
	nid.uID = 1
	nid.uFlags = nifInfo
	nid.dwInfoFlags = niifInfo
	copy(nid.szInfoTitle[:], utf16Clip(title, len(nid.szInfoTitle)-1))
	copy(nid.szInfo[:], utf16Clip(body, len(nid.szInfo)-1))
	return nid
}

// utf16Clip 转 UTF-16 并截到 max 个码元（不劈开代理对）；NUL 直接剔除（Win32 串以 NUL
// 结尾，内嵌 NUL 会截断文案）。
func utf16Clip(s string, max int) []uint16 {
	s = strings.ReplaceAll(s, "\x00", "")
	u := utf16.Encode([]rune(s))
	if len(u) > max {
		u = u[:max]
		// 截点落在代理对中间时只留高半（0xD800–0xDBFF）：去掉它，不留半个字符。
		if n := len(u); n > 0 && u[n-1] >= 0xD800 && u[n-1] <= 0xDBFF {
			u = u[:n-1]
		}
	}
	return u
}

// notifyClicked 托盘气泡被点击：把最近一条通知的标记交回宿主（空 = 只呼出窗口）。
func (p *Plat) notifyClicked() {
	if p.host == nil {
		return
	}
	p.notifyMu.Lock()
	tag := p.notifyTag
	p.notifyMu.Unlock()
	p.host.NotificationClicked(tag)
}

// showTrayMenu 托盘右键菜单呈现（§15.1：显示/隐藏、置顶开关、功能窗入口（§15.7，随各窗
// 步启用）+ 退出）；项集回调宿主现取，建单/呈现/分发走共享件（D72）。
func (p *Plat) showTrayMenu(hwnd uintptr) {
	if p.host == nil {
		return
	}
	p.dispatch(MenuTray, p.runMenu(hwnd, p.host.MenuItems(MenuTray)))
}
