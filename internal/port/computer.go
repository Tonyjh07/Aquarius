package port

import (
	"context"
	"encoding/json"
	"errors"
)

// 桌面操作的错误码（§5.24）。平台原生的 HRESULT / AXError 只进日志，出口统一成这几条：
// 模型据此决定是重读快照、换个窗口，还是彻底放弃——把这些差别藏进一句英文，它只能瞎试。
var (
	// ErrComputerUnsupported 本平台没有实现（桩）：能力协商里已经报过，工具因此不注册。
	ErrComputerUnsupported = errors.New("desktop control is not available on this platform")
	// ErrComputerNoDesktop 没有交互桌面：服务会话、断开的远程会话。
	ErrComputerNoDesktop = errors.New("no interactive desktop in this session")
	// ErrComputerLocked 桌面锁着：能开，但不该往里投递输入。
	ErrComputerLocked = errors.New("the desktop is locked")
	// ErrComputerPermission 权限不足：管理员窗口、未授予辅助功能。
	ErrComputerPermission = errors.New("permission denied by the operating system")
	// ErrComputerStaleSnapshot 元素 id 来自旧快照。不回退成坐标点击，直接让调用方重读。
	ErrComputerStaleSnapshot = errors.New("element id belongs to a stale snapshot")
	// ErrComputerWindowChanged 窗口换了或关了，快照里的坐标与 id 都作废。
	ErrComputerWindowChanged = errors.New("the target window has changed")
	// ErrComputerSelf 目标是本进程：两边会在同一个界面线程上互等，一律拒绝。
	ErrComputerSelf = errors.New("refusing to operate on this process")
	// ErrComputerUnresponsive 目标没在超时内应答（COM 调用卡死、进程挂起）。
	ErrComputerUnresponsive = errors.New("the target did not respond in time")
)

// DesktopState 桌面可用性（能力协商的一项，四态）。
//
// 单独一位是因为它决定了「工具要不要注册」：没有交互桌面时，窗口列表为空、快照全是错的，
// 让模型看着一个必然失败的工具面去猜，不如一开始就不给。
type DesktopState string

const (
	// DesktopOK 有可用桌面，可以操作。
	DesktopOK DesktopState = "ok"
	// DesktopNoDesktop 当前会话没有交互桌面（服务会话、断开的远程会话）。
	DesktopNoDesktop DesktopState = "no-desktop"
	// DesktopLocked 桌面锁着。
	DesktopLocked DesktopState = "locked"
	// DesktopUnavailable 本平台没实现，或实现判定不了。
	DesktopUnavailable DesktopState = "unavailable"
)

// ComputerRoutes 路由枚举（S3 起用，S0 只报能力）：从干扰最小的一档开始试。
const (
	// RouteAccessibility 直接走无障碍接口（UIA pattern / AX action）：不抢焦点、不动指针。
	RouteAccessibility = "accessibility"
	// RouteWindow 窗口内投递消息（Windows PostMessage）：不抢焦点，但要窗口自己处理消息。
	RouteWindow = "window"
	// RouteSystem 系统级输入（SendInput / CGEventPost）：会抢焦点，最后才选。
	RouteSystem = "system"
)

// Computer 桌面操作端口（§5.24）：列应用与窗口、读元素树、发动作、截图。
//
// 一台机器一份实现，进程内只有一个实例（桌面串行槽在装配处叠加，见 internal/adapter/computerqueue）。
// 实现只做「这台机器能做什么」，不判定权限档、不做确认、不落审计——那些在工具层与 runner。
type Computer interface {
	// Capabilities 能力协商：平台、桌面状态、两项权限、可用路由与键盘作用域。
	// 只读、无副作用，装配期与每次工具调用前都可问。
	Capabilities() ComputerCapabilities
	// Apps 可操作的应用（有可见窗口的运行中进程）。
	Apps(ctx context.Context) ([]ComputerApp, error)
	// Windows 某个应用的顶层窗口；app 为空 = 全部应用的窗口。
	Windows(ctx context.Context, app ComputerAppID) ([]ComputerWindow, error)
	// Snapshot 读一棵元素树，投影成缩进行文本；元素 id 由实现发放，只在这一份快照里有效。
	Snapshot(ctx context.Context, req ComputerSnapshotRequest) (ComputerSnapshot, error)
	// Act 对快照里的元素发一个动作（S0 只有 invoke 与 setValue）。
	// arg 是该动作的参数（setValue 是字符串值），无参动作为 nil。
	Act(ctx context.Context, snap ComputerSnapshotID, el ComputerElementID, action string, arg json.RawMessage) (ComputerActResult, error)
	// Screenshot 抓一个窗口（含被遮挡与最小化：复用原 Capture 的取法）。
	Screenshot(ctx context.Context, win ComputerWindowID) (Image, error)
	// Screen 抓整个虚拟桌面（多显示器合成）。
	Screen(ctx context.Context) (Image, error)
}

// Rect 屏幕矩形（物理 px，语义同 image.Rectangle：含 Left/Top、不含 Right/Bottom）。
type Rect struct{ Left, Top, Right, Bottom int }

// Image 已编码的图片字节（PNG）与像素尺寸。
type Image struct {
	Data          []byte
	Width, Height int
}

// 动作名（S1 定 invoke 与 setValue；坐标类动作随 S3 追加）。
const (
	// ActInvoke 按下元素（按钮、菜单项、链接）：UIA 的 InvokePattern / AX 的 AXPress。
	ActInvoke = "invoke"
	// ActSetValue 给输入框赋值：UIA 的 ValuePattern / AX 的 setter action。
	ActSetValue = "setValue"
)

// ComputerCapabilities 能力协商结果。
//
// 差异不做「抹平」，做申报：同一份工具对两台机器问出不同的可用面，工具层按这里的字段裁剪
// 描述与报因，而不是在代码里按 GOOS 分支。
type ComputerCapabilities struct {
	// Platform 实现所在的平台（`runtime.GOOS`）。
	Platform string
	// Desktop 桌面可用性（四态）。
	Desktop DesktopState
	// Accessibility 能不能读元素树并发动作（Windows 恒 true，macOS 是 TCC 辅助功能）。
	Accessibility bool
	// ScreenRecording 能不能截图（Windows 恒 true，macOS 是 TCC 屏幕录制）。
	ScreenRecording bool
	// Routes 可用路由，按干扰从小到大排（见 RouteXxx）。
	Routes []string
	// KeyboardScope 键盘输入的作用域（app / window）；空 = 不能发键盘输入。
	KeyboardScope []string
	// Reason 不可用时的英文短句（只进日志与模型侧报因；界面文案由调用方按 Desktop 取表，
	// 端口层不碰 i18n）。可用时为空。
	Reason string
}

// Readable 这台机器今天能不能读桌面：有交互桌面，且能读树或能截图。
func (c ComputerCapabilities) Readable() bool {
	return c.Desktop == DesktopOK && (c.Accessibility || c.ScreenRecording)
}

// Actable 这台机器今天能不能发动作：有交互桌面且能读树发动作。
func (c ComputerCapabilities) Actable() bool {
	return c.Desktop == DesktopOK && c.Accessibility
}

// ComputerAppID 应用的稳定标识（实现发放的不透明串，跨调用有效）。
type ComputerAppID string

// ComputerWindowID 窗口的不透明标识（实现发放，窗口关掉即作废）。
type ComputerWindowID string

// ComputerSnapshotID 一份快照的标识：元素 id 与它绑定，换快照即全部作废。
type ComputerSnapshotID string

// ComputerElementID 元素的标识（只在发放它的那份快照里有效）。
type ComputerElementID string

// ComputerApp 一个可操作的应用。
type ComputerApp struct {
	ID      ComputerAppID
	Name    string // 显示名（可执行文件名或窗口标题的前缀）
	PID     int
	Windows int // 顶层窗口数
}

// ComputerWindow 一个顶层窗口。
type ComputerWindow struct {
	ID         ComputerWindowID
	Title      string
	App        string
	Bounds     Rect // 屏幕坐标（物理 px），换算到像素与千分比在实现里做完
	Foreground bool
	Minimized  bool
}

// ComputerSnapshotRequest 读树的范围与预算。
type ComputerSnapshotRequest struct {
	// Window 目标窗口；空 = 当前前台窗口。
	Window ComputerWindowID
	// MaxNodes 元素数上限（0 = 实现缺省，约 1500）。
	MaxNodes int
	// MaxChars 文本上限（0 = 实现缺省，约 24000）：树是给模型读的，超了先截断再报 Truncated。
	MaxChars int
}

// ComputerSnapshot 一份元素树快照。
type ComputerSnapshot struct {
	ID     ComputerSnapshotID
	Window ComputerWindowID
	Title  string // 窗口标题（帮助模型确认自己读的是哪个窗口）
	// Text 缩进树：每行「- [id] role "name" value=… actions=…」。
	Text      string
	Nodes     int
	Truncated bool
}

// ComputerActResult 一次动作的回执。
type ComputerActResult struct {
	// Note 给模型的补充说明（例如「按下后弹出了新窗口，请重读」）。
	Note string
	// ForegroundChanged 动作把前台窗口换掉了：模型据此知道自己抢了焦点。
	ForegroundChanged bool
}
