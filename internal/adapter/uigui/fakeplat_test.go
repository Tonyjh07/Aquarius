package uigui

// 假平台实现（headless 测试）：替代原先的包级注入槽（presentMain/revealMain/
// visMain/mainHWND），并记录平台调用供断言。零值语义对齐「平台未接管的降级档」。
//
// 用法：`u := newFrameUI()` 已装好一个假平台，取 `fp := fakeOf(u)` 配置钩子/读记账。
// 钩子为 nil = 只用可配置状态；记账字段仅供单 goroutine 断言（梯次 goroutine 场景用
// 原子钩子计数，见 window_test.go 的 D115 用例）。

import (
	"sync"

	"github.com/Tonyjh07/Aquarius/internal/adapter/uigui/platform"
)

type fakePlat struct {
	mu sync.Mutex

	// host 宿主回调（SetHost 装；文件框回放据此回传结果）。
	host platform.Host

	// —— 可配置状态 ——
	Native    bool            // NativeWindowControl
	Main      platform.Handle // MainHandle
	MainScore float64         // MainDPI / WindowDPI 返回值
	Rect      platform.Rect   // WindowRect 返回值
	RectOK    bool
	Cursor    platform.Point
	Work      platform.Rect
	WorkOK    bool
	// Works 多显示器工作区（非空 = 覆盖 Work，WorkArea 按点取所在屏）。
	Works           []platform.Rect
	Monitor         bool
	VisibleNow      bool // Visible
	TopNow          bool // TopMost
	PresentOK       bool // Present 返回值
	Dark            bool
	ReduceMotionNow bool // ReduceMotion
	Fonts           []string
	Symbols         []string // SymbolFontCandidates（符号回退面）
	// ClipImage 剪贴板位图（D187：nil = 剪贴板里没有图；入口据此决定是否消费 Ctrl+V）。
	ClipImage []byte
	// ClipErr ClipboardImage 的读取错误（模拟剪贴板被别的程序占用）。
	ClipErr error
	// NotifySupportedNow NotifySupported 返回值（缺省 true，模拟 Windows 托盘气泡能力）。
	NotifySupportedNow bool
	// NotifyErr Notify 返回的错误（模拟托盘未就绪）。
	NotifyErr error

	// —— 调用钩子（nil = 仅记账）——
	OnPresent  func(x, y, w, h int32, bits []byte, alpha byte) bool
	OnReveal   func(h platform.Handle)
	OnMove     func(x, y int32)
	OnResize   func(w, h int32)
	OnTopMost  func(on bool)
	OnNotice   func(msg string)
	OnMenuPost func(kind platform.MenuKind)
	// OnNotify 发通知时的钩子（便于断言标签/模拟托盘未就绪）。
	OnNotify func(title, body, tag string)
	// OnOpenRequest / OnSaveRequest 文件框请求钩子：返回 (路径, true) = 假装用户选了文件
	// （平台线程会把结果回传给宿主）；返回 "", false = 用户取消。
	OnOpenRequest func(req platform.OpenRequest) (string, bool)
	OnSaveRequest func(req platform.SaveRequest) (string, bool)
	// SaveFilterIndex 保存框回传的档位（0 起；缺省 -1 = 平台报不出，与真实现的非 Windows
	// 降级档同语义）。用例按需设成某档来断言格式选择真的生效。
	SaveFilterIndex int

	// —— 记账 ——
	Presents     int
	Reveals      int
	Hides        int
	Moves        []platform.Point
	Resizes      []platform.Point
	TopMostSets  []bool
	Subclassed   int
	Layered      int
	ShellStarts  int
	ShellStops   int
	Reloads      int
	FileRequests int
	// SkillPicks 技能导入选择框请求（D203：记录用途，不真弹框）。
	SkillPicks []platform.PickKind
	// OpenRequests / SaveRequests 会话进出的文件框请求（记录请求内容，不真弹框）。
	OpenRequests []platform.OpenRequest
	SaveRequests []platform.SaveRequest
	MenuPosts    []platform.MenuKind
	Notices      []string
	Closes       []platform.Handle
	Focuses      []platform.Handle
	// OpenURLs 请求用默认浏览器打开的链接；OpenURLErr 非 nil = 该请求失败（界面反馈）。
	OpenURLs   []string
	OpenURLErr error
	// OpenPaths 请求用默认程序打开的本地路径（日志页「打开目录」）；OpenPathErr 同上。
	OpenPaths   []string
	OpenPathErr error
	// Notifies 进程内系统通知记账（D415）：标题 / 正文 / 点击标记原样记录。
	Notifies []notifyCall
}

// notifyCall 一条进程内通知的记账形状。
type notifyCall struct {
	Title, Body, Tag string
}

// newFakePlat 构造假平台：缺省对齐「Windows 实测档」的可用语义（自管窗口、可见、置顶、
// 提交成功），个别用例按需覆盖——与旧槽注入的缺省行为一致。
func newFakePlat() *fakePlat {
	return &fakePlat{
		Native:             true,
		MainScore:          1.0,
		VisibleNow:         true,
		TopNow:             true,
		PresentOK:          true,
		Fonts:              []string{},
		NotifySupportedNow: true,
		// 缺省虚拟屏（0,0)-(1920,1080)：夹取/停靠用例要确定性几何，不随开发机显示器变；
		// MonitorAt 缺省 false = 工作区外无屏（与单显示器实机同款：接缝边可停靠）。
		Work:   platform.Rect{Left: 0, Top: 0, Right: 1920, Bottom: 1080},
		WorkOK: true,
	}
}

// fakeOf 取 UI 上的假平台（newFrameUI 已装）。
func fakeOf(u *UI) *fakePlat {
	fp, ok := u.plat.(*fakePlat)
	if !ok {
		panic("测试未装假平台：请用 newFrameUI/newHeadless")
	}
	return fp
}

func (f *fakePlat) NativeWindowControl() bool   { return f.Native }
func (f *fakePlat) MainHandle() platform.Handle { return f.Main }

// AttachMain 记下挂接句柄（与真实现同语义：此后 Present/几何才有目标窗）。
func (f *fakePlat) AttachMain(h platform.Handle) {
	f.mu.Lock()
	f.Main = h
	f.mu.Unlock()
}

func (f *fakePlat) SetMainRun(platform.RunFunc)       {}
func (f *fakePlat) WindowRect() (platform.Rect, bool) { return f.Rect, f.RectOK }
func (f *fakePlat) WindowDPI(platform.Handle) float64 { return f.MainScore }
func (f *fakePlat) MainDPI() float64                  { return f.MainScore }
func (f *fakePlat) CursorPos() platform.Point         { return f.Cursor }
func (f *fakePlat) WindowFromPoint(platform.Point) platform.Handle {
	return f.Main // 缺省「命中的就是本窗」（命中直证用例的常见语义）
}

// WorkArea 最近显示器工作区：多屏按点取所在屏（不在任何屏上取最近），单屏恒为 Work。
func (f *fakePlat) WorkArea(pt platform.Point) (platform.Rect, bool) {
	if len(f.Works) == 0 {
		return f.Work, f.WorkOK
	}
	for _, r := range f.Works {
		if pt.X >= r.Left && pt.X < r.Right && pt.Y >= r.Top && pt.Y < r.Bottom {
			return r, true
		}
	}
	return nearestWork(f.Works, pt), true
}

// WorkAreas 全部显示器工作区（多屏取 Works，单屏取 Work——与真实现的「枚举」同语义）。
func (f *fakePlat) WorkAreas() ([]platform.Rect, bool) {
	if len(f.Works) > 0 {
		return f.Works, true
	}
	if !f.WorkOK {
		return nil, false
	}
	return []platform.Rect{f.Work}, true
}

// nearestWork 点不在任何屏上时的最近工作区（对齐 MONITOR_DEFAULTTONEAREST：
// 按到矩形中心的平方距离取最近，不打平方根）。
func nearestWork(works []platform.Rect, pt platform.Point) platform.Rect {
	best, bestD := works[0], int64(1)<<62
	for _, r := range works {
		dx := int64(pt.X - (r.Left+r.Right)/2)
		dy := int64(pt.Y - (r.Top+r.Bottom)/2)
		if d := dx*dx + dy*dy; d < bestD {
			best, bestD = r, d
		}
	}
	return best
}

func (f *fakePlat) MonitorAt(platform.Point) bool         { return f.Monitor }
func (f *fakePlat) HideFromTaskbar(platform.Handle)       {}
func (f *fakePlat) Visible() bool                         { return f.VisibleNow }
func (f *fakePlat) TopMost() bool                         { return f.TopNow }
func (f *fakePlat) HideUntilFirstPresent(platform.Handle) {}
func (f *fakePlat) EnsureLayered(platform.Handle)         { f.Layered++ }
func (f *fakePlat) HideWindow(platform.Handle)            { f.Hides++ }
func (f *fakePlat) HideMain(platform.Handle)              { f.Hides++ }
func (f *fakePlat) DarkMode() bool                        { return f.Dark }
func (f *fakePlat) ReduceMotion() bool                    { return f.ReduceMotionNow }
func (f *fakePlat) SystemFontCandidates() []string        { return f.Fonts }
func (f *fakePlat) SymbolFontCandidates() []string        { return f.Symbols }
func (f *fakePlat) SetHost(h platform.Host) {
	f.mu.Lock()
	f.host = h
	f.mu.Unlock()
}

func (f *fakePlat) DropTray() {}

func (f *fakePlat) MoveWindow(x, y int32) {
	f.mu.Lock()
	f.Moves = append(f.Moves, platform.Point{X: x, Y: y})
	f.mu.Unlock()
	if f.OnMove != nil {
		f.OnMove(x, y)
	}
}

func (f *fakePlat) ResizeWindow(w, h int32) {
	f.mu.Lock()
	f.Resizes = append(f.Resizes, platform.Point{X: w, Y: h})
	f.mu.Unlock()
	if f.OnResize != nil {
		f.OnResize(w, h)
	}
}

func (f *fakePlat) SetTopMost(on bool) {
	f.mu.Lock()
	f.TopNow = on
	f.TopMostSets = append(f.TopMostSets, on)
	f.mu.Unlock()
	if f.OnTopMost != nil {
		f.OnTopMost(on)
	}
}

func (f *fakePlat) RevealWindow(h platform.Handle) {
	f.mu.Lock()
	f.Reveals++
	f.mu.Unlock()
	if f.OnReveal != nil {
		f.OnReveal(h)
	}
}

func (f *fakePlat) Present(x, y, w, h int32, bits []byte, alpha byte) bool {
	f.mu.Lock()
	f.Presents++
	f.mu.Unlock()
	if f.OnPresent != nil {
		return f.OnPresent(x, y, w, h, bits, alpha)
	}
	return f.PresentOK
}

func (f *fakePlat) StartShell()    { f.ShellStarts++ }
func (f *fakePlat) ShutdownShell() { f.ShellStops++ }
func (f *fakePlat) ReloadHotkey()  { f.Reloads++ }

func (f *fakePlat) PostMenu(kind platform.MenuKind) {
	f.MenuPosts = append(f.MenuPosts, kind)
	if f.OnMenuPost != nil {
		f.OnMenuPost(kind)
	}
}

func (f *fakePlat) RequestFileDialog() { f.FileRequests++ }

func (f *fakePlat) RequestPathPick(kind platform.PickKind) {
	f.mu.Lock()
	f.SkillPicks = append(f.SkillPicks, kind)
	f.mu.Unlock()
}

// RequestOpenFile 记下请求（钩子非 nil 时按请求回放一次选择结果，模拟用户选完）。
func (f *fakePlat) RequestOpenFile(req platform.OpenRequest) {
	f.mu.Lock()
	f.OpenRequests = append(f.OpenRequests, req)
	f.mu.Unlock()
	if f.OnOpenRequest != nil {
		if path, ok := f.OnOpenRequest(req); ok {
			f.replayPick(req.Purpose, path, -1) // 导入侧不看档位
		}
	}
}

// RequestSaveFile 同 RequestOpenFile（保存框）；档位取 SaveFilterIndex。
func (f *fakePlat) RequestSaveFile(req platform.SaveRequest) {
	f.mu.Lock()
	f.SaveRequests = append(f.SaveRequests, req)
	f.mu.Unlock()
	if f.OnSaveRequest != nil {
		if path, ok := f.OnSaveRequest(req); ok {
			f.replayPick(req.Purpose, path, f.SaveFilterIndex)
		}
	}
}

// replayPick 模拟平台线程回传（与真实现一样只发一笔、空路径 = 取消）。
func (f *fakePlat) replayPick(purpose platform.FilePurpose, path string, filterIndex int) {
	if path == "" || f.host == nil {
		return
	}
	f.host.FilePicked(purpose, path, filterIndex)
}

func (f *fakePlat) SubclassCloseToHide(platform.Handle) {
	f.Subclassed++
}

// —— 剪贴板位图（D187）——
func (f *fakePlat) ClipboardHasImage() bool { return f.ClipImage != nil }

func (f *fakePlat) ClipboardImage() ([]byte, error) {
	if f.ClipErr != nil {
		return nil, f.ClipErr
	}
	if f.ClipImage == nil {
		return nil, platform.ErrNoClipboardImage
	}
	return f.ClipImage, nil
}

func (f *fakePlat) CloseWindow(h platform.Handle) {
	f.Closes = append(f.Closes, h)
}

// —— 打开链接（「关于」页的项目主页）——
func (f *fakePlat) OpenURL(url string) error {
	f.mu.Lock()
	f.OpenURLs = append(f.OpenURLs, url)
	err := f.OpenURLErr
	f.mu.Unlock()
	return err
}

// —— 打开本地路径（「日志」页的打开目录）——
func (f *fakePlat) OpenPath(path string) error {
	f.mu.Lock()
	f.OpenPaths = append(f.OpenPaths, path)
	err := f.OpenPathErr
	f.mu.Unlock()
	return err
}

func (f *fakePlat) FocusWindow(h platform.Handle, _ platform.RunFunc) {
	f.Focuses = append(f.Focuses, h)
}

// —— 进程内系统通知（D415）——

func (f *fakePlat) Notify(title, body, tag string) error {
	f.mu.Lock()
	f.Notifies = append(f.Notifies, notifyCall{Title: title, Body: body, Tag: tag})
	err := f.NotifyErr
	hook := f.OnNotify
	f.mu.Unlock()
	if hook != nil {
		hook(title, body, tag)
	}
	return err
}

func (f *fakePlat) NotifySupported() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.NotifySupportedNow
}
