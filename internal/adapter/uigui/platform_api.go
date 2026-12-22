package uigui

// 平台接口（消费方定义，D111 修订②）：`uigui` 主体只经本接口触达平台能力，具体实现见
// `internal/adapter/uigui/platform`（纯 Go、不依赖 gio，三平台可各自交叉编译与单测）。
//
// 接口随平台分批增长：每迁入一面方法，Windows 实现与非 Windows 降级实现必须同时给出
// ——差一个方法 `*platform.Plat` 就满足不了本接口，`platformImpl` 断言即编译失败。
//
// 测试替身：headless 测试可把 `u.plat` 换成假实现（原包级注入槽 presentMain/revealMain/
// visMain 随平台面迁入后退役）。

import (
	"github.com/Tonyjh07/Aquarius/assets"
	"github.com/Tonyjh07/Aquarius/internal/adapter/uigui/platform"
)

// platformImpl 当前实现满足消费方接口的编译期断言。
var _ platformAPI = (*platform.Plat)(nil)

// platformAPI 平台能力（uigui → 平台）。
type platformAPI interface {
	// NativeWindowControl 平台是否自管窗口位置/尺寸与像素提交（Windows = true；非
	// Windows = false → 常规装饰窗 + Gio 自身表面渲染）。
	NativeWindowControl() bool

	// —— 主窗句柄与几何 ——
	MainHandle() platform.Handle
	AttachMain(h platform.Handle)
	SetMainRun(platform.RunFunc)
	WindowRect() (platform.Rect, bool)
	MoveWindow(x, y int32)
	ResizeWindow(w, h int32)
	WindowDPI(h platform.Handle) float64
	MainDPI() float64
	CursorPos() platform.Point
	WindowFromPoint(platform.Point) platform.Handle
	WorkArea(platform.Point) (platform.Rect, bool)
	// WorkAreas 全部显示器的工作区（多显示器夹取用：只看最近一台会把跨屏拖动夹回来）。
	// ok = false 表示平台无枚举能力，调用方按单屏口径处理。
	WorkAreas() ([]platform.Rect, bool)
	MonitorAt(platform.Point) bool

	// —— 显隐 / 置顶 / 任务栏 ——
	HideFromTaskbar(h platform.Handle)
	Visible() bool
	TopMost() bool
	SetTopMost(on bool)

	// 启动防闪：首帧呈现前先隐藏窗口，摆好第一帧再揭示，避免露出半截白窗（D78）。
	HideUntilFirstPresent(h platform.Handle)
	EnsureLayered(h platform.Handle)
	RevealWindow(h platform.Handle)
	HideWindow(h platform.Handle)
	HideMain(h platform.Handle) // 任意线程（内部走窗口线程）

	// —— 整窗像素提交（ULW 或降级）——
	Present(x, y, w, h int32, bits []byte, alpha byte) bool

	// —— 系统外观 ——
	DarkMode() bool
	// ReduceMotion 系统是否要求减少动效（Windows = 客户端区域动画关闭；其余平台保守 false）。
	ReduceMotion() bool
	SystemFontCandidates() []string
	// SymbolFontCandidates 符号回退面（可空）：正文 CJK 字体普遍不含折叠三角
	// （U+25B8 / U+25BE）这类几何符号，缺字会渲染成方框。给定路径按序追加到字体
	// 集合末尾，正常文字仍由主面命中，只有主面缺字时才轮到它们。
	SymbolFontCandidates() []string

	// —— 外壳（托盘 / 全局热键 / 原生菜单 / 文件框；非 Windows 为降级实现）——
	SetHost(platform.Host)
	StartShell()
	ShutdownShell()
	DropTray()
	ReloadHotkey()
	// PostMenu(kind)
	PostMenu(kind platform.MenuKind)
	// Notify 托盘气泡/系统 toast（进程内，无子进程）；tag 点击时经 Host 回传。
	Notify(title, body, tag string) error
	// NotifySupported 平台是否有进程内系统通知能力（非 Windows 为 false）。
	NotifySupported() bool
	RequestFileDialog()
	// RequestPathPick 专用选择框（技能导入，D203）：kind 区分文件/文件夹，结果经
	// Host.SkillPathPicked 回传；与附件槽的多选语义分开。
	RequestPathPick(kind platform.PickKind)
	// RequestOpenFile / RequestSaveFile 通用文件框（会话进出）：过滤器与后续动作由调用方
	// 给，结果经 Host.FilePicked 带 purpose 回传。
	RequestOpenFile(req platform.OpenRequest)
	RequestSaveFile(req platform.SaveRequest)
	SubclassCloseToHide(h platform.Handle)

	// —— 剪贴板位图（D187：Ctrl+V 贴图；非 Windows 恒无图）——
	ClipboardHasImage() bool
	ClipboardImage() ([]byte, error)

	// OpenURL 用系统默认浏览器打开链接（设置窗「关于」页的项目主页）。失败返回可读
	// 原因（界面就地显示，不静默丢弃）。
	OpenURL(url string) error
	// OpenPath 用系统默认程序打开本地路径（设置窗「日志」页的「打开目录」）。与 OpenURL
	// 同一个动词、同一条错误路径，只是参数是路径而不是链接。
	OpenPath(path string) error

	// —— 次窗 ——
	CloseWindow(h platform.Handle)
	FocusWindow(h platform.Handle, run platform.RunFunc)
}

// newPlatform 构造平台实现（组装点：`uigui` 内唯一 import 具体实现处）。
// trayIconPx 托盘图标取哪一档（像素）：32 = 16 档的 4 倍像素量。**不是显示尺寸**——16px
// 是 shell 在 100% DPI 下的托盘尺寸；这里给 shell 的是**单张位图**，档位越高、高 DPI 下越
// 少插值（Windows 会自行缩到系统需要的尺寸）。48/64 档也在 aquarius.ico 里，取 32 是为
// 「清晰一倍」的最小代价：托盘图标按 16 显示，32 源在下采样时边缘干净；取 256 只会让
// 图标文件与 DIB 变大，没有更多收益（用户 2026-10-13 报障：托盘图标模糊，可再清晰一倍）。
const trayIconPx = 32

func newPlatform(opts Options, window bool) platformAPI {
	cfg := platform.Config{Hotkey: opts.Hotkey, Log: opts.Log}
	if window {
		// 托盘图标：.ico 内嵌资源 → trayIconPx 档（平台无关解析在此完成，平台只负责呈现）。
		// 档位是**交给 shell 的单张位图**：取越小，shell 在 >100% DPI 的任务栏上越要靠
		// 插值放大（用户 2026-10-13 报「托盘图标模糊，可以再清晰一倍」）。取 32px 档 =
		// 16px 档的 4 倍像素量，100% DPI 下 shell 缩一半仍是清晰下采样，125%/150% 下
		// 有原生像素可用；同时不给任务栏造成显存/带宽负担（托盘图标极小）。
		if b, err := icoImage(assets.TrayICO, trayIconPx); err == nil {
			cfg.TrayIcon = b
		}
	}
	return platform.New(cfg)
}
