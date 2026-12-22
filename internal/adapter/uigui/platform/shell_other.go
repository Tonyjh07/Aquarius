//go:build !windows

// 非 Windows 外壳面（降级，D111③）：无托盘、无全局热键、无原生右键菜单——启动时一次性
// 发降级提示（不静默装死）；文件选择框改走桌面环境命令（zenity/kdialog、macOS osascript）。
package platform

import (
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"os/exec"
	"runtime"
	"strings"
)

// StartShell 非 Windows 无托盘/全局热键：发一次降级提示，让用户知道呼出与常驻不在
// （D111 修订④「缺失项发一次性降级 notice」）。
func (p *Plat) StartShell() {
	p.Notice(unsupported(i18n.T("ui.platform.feature.tray")))
}

// ReloadHotkey 无全局热键可重注册（改配置不报错，只是不生效）。
func (p *Plat) ReloadHotkey() {}

// ShutdownShell 无托盘/热键需注销。
func (p *Plat) ShutdownShell() {}

// DropTray 无托盘图标可清。
func (p *Plat) DropTray() {}

// Notify 非 Windows 无进程内托盘气泡（D415）：报不支持，由装配根跳过通知输出器。
func (p *Plat) Notify(string, string, string) error { return ErrNotifyUnsupported }

// NotifySupported 非 Windows 无进程内系统通知能力。
func (p *Plat) NotifySupported() bool { return false }

// PostMenu 无原生菜单：首次请求发一条降级提示，此后静默（避免每次右键都刷转写区）。
func (p *Plat) PostMenu(MenuKind) {
	p.noticeOnce(&p.menuNotice, unsupported(i18n.T("ui.platform.feature.menu")))
}

// SubclassCloseToHide 无 WM_CLOSE 拦截概念：关窗即销毁（由窗口管理器与 Gio 处理）。
func (p *Plat) SubclassCloseToHide(Handle) {}

// RequestFileDialog 请求文件选择（非 Windows）：外部对话框本身就是阻塞调用（Windows 侧
// 由 shell 线程承担模态泵），此处交独立 goroutine，不卡 Gio 帧循环。
func (p *Plat) RequestFileDialog() { go p.showFileDlg() }

// showFileDlg 呈现文件选择框（独立 goroutine）：选中回传宿主，取消/失败静默或提示。
func (p *Plat) showFileDlg() {
	paths, ok := pickFileCommand()
	if !ok {
		p.Notice(unsupported(i18n.T("ui.platform.dlg.unavailable_open")))
		return
	}
	if len(paths) == 0 || p.host == nil {
		return // 用户取消
	}
	p.host.FilesPicked(paths)
}

// pickFileCommand 按平台挑一条可用命令取文件路径（可多选，D186）；ok=false = 无可用命令。
// 返回空列表 = 用户取消（命令成功但未选）。
func pickFileCommand() (paths []string, ok bool) {
	switch runtime.GOOS {
	case "darwin":
		out, err := exec.Command("osascript", "-e",
			`POSIX path of (choose file with prompt `+appleScriptString(i18n.T("ui.platform.dlg.pick_attachment"))+
				` with multiple selections allowed)`).Output()
		if err != nil {
			return nil, true // 命令存在但用户取消/报错：视同取消，不再降级
		}
		return splitLines(string(out)), true
	default:
		for _, cmd := range [][]string{
			{"zenity", "--file-selection", "--multiple", "--separator=\n", "--title=" + i18n.T("ui.platform.dlg.pick_attachment")},
			{"kdialog", "--getopenfilename", ".", "*", "--multiple", "--separate-output"},
		} {
			if _, err := exec.LookPath(cmd[0]); err != nil {
				continue
			}
			out, err := exec.Command(cmd[0], cmd[1:]...).Output()
			if err != nil {
				return nil, true // 取消/失败：视同取消（避免回落第二条命令再弹一次）
			}
			return splitLines(string(out)), true
		}
		return nil, false
	}
}

// splitLines 按行切非空路径（多选命令的输出格式：一行一个）。
func splitLines(s string) []string {
	var out []string
	for _, line := range strings.Split(s, "\n") {
		if p := strings.TrimSpace(line); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// CloseWindow 非 Windows 无原生关闭消息：Gio 侧由调用方走窗口自身关闭路径
// （次窗真关闭语义不变，见 uigui/winmgr.go）。
func (p *Plat) CloseWindow(Handle) {}

// FocusWindow 非 Windows 无原生聚焦能力（窗口管理器决定）。
func (p *Plat) FocusWindow(Handle, RunFunc) {}
