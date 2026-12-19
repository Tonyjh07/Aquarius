//go:build windows

package computerwin

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

// 这个文件里的 TestComputerWinHelperProcess 平时是空跑；父测试用环境变量把它拉起来，
// 作为独立进程建一个带标准控件的顶层窗口，验证真实 UIA 读取与后台动作。

var (
	itUser32   = syscall.NewLazyDLL("user32.dll")
	itKernel32 = syscall.NewLazyDLL("kernel32.dll")

	itRegisterClassExW    = itUser32.NewProc("RegisterClassExW")
	itCreateWindowExW     = itUser32.NewProc("CreateWindowExW")
	itDefWindowProcW      = itUser32.NewProc("DefWindowProcW")
	itShowWindow          = itUser32.NewProc("ShowWindow")
	itUpdateWindow        = itUser32.NewProc("UpdateWindow")
	itGetMessageW         = itUser32.NewProc("GetMessageW")
	itTranslateMessage    = itUser32.NewProc("TranslateMessage")
	itDispatchMessageW    = itUser32.NewProc("DispatchMessageW")
	itPostQuitMessage     = itUser32.NewProc("PostQuitMessage")
	itDestroyWindow       = itUser32.NewProc("DestroyWindow")
	itGetDlgItem          = itUser32.NewProc("GetDlgItem")
	itSetWindowTextW      = itUser32.NewProc("SetWindowTextW")
	itGetCursorPos        = itUser32.NewProc("GetCursorPos")
	itSetForegroundWindow = itUser32.NewProc("SetForegroundWindow")
	itPostMessageW        = itUser32.NewProc("PostMessageW")
	itGetModuleHandleW    = itKernel32.NewProc("GetModuleHandleW")
	itTestWndProcCallback = syscall.NewCallback(testWindowProc)
	itGetSystemTimes      = itKernel32.NewProc("GetSystemTimes")
	itClassName, _        = syscall.UTF16PtrFromString("AqComputerWinIntegrationClass")
	itClassOnce           sync.Once
	itClassErr            error
	itHelperClickCount    uintptr
	itWMCommand           = uintptr(0x0111)
	itWMClose             = uintptr(0x0010)
	itWMDestroy           = uintptr(0x0002)
	itWSOverlappedWindow  = uintptr(0x00CF0000)
	itWSVisible           = uintptr(0x10000000)
	itWSChild             = uintptr(0x40000000)
	itWSBorder            = uintptr(0x00800000)
	itWSTabStop           = uintptr(0x00010000)
	itESAutoHScroll       = uintptr(0x0080)
	itCtrlButton          = 101
	itCtrlEdit            = 102
	itCtrlStatic          = 103
	itCtrlFirstGenerated  = 1000
)

type itWndClassEx struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     uintptr
	hIcon         uintptr
	hCursor       uintptr
	hbrBackground uintptr
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       uintptr
}

type itMsg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      struct{ x, y int32 }
	private uint32
}

func itDefWindowProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	r, _, _ := itDefWindowProcW.Call(hwnd, msg, wParam, lParam)
	return r
}

func testWindowProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	switch msg {
	case itWMCommand:
		if int(wParam&0xFFFF) == itCtrlButton {
			itHelperClickCount++
			if static, _, _ := itGetDlgItem.Call(hwnd, uintptr(itCtrlStatic)); static != 0 {
				itSetText(static, fmt.Sprintf("clicked %d", itHelperClickCount))
			}
		}
	case itWMDestroy:
		itPostQuitMessage.Call(0)
	}
	return itDefWindowProc(hwnd, msg, wParam, lParam)
}

func itSetText(hwnd uintptr, text string) {
	p, err := syscall.UTF16PtrFromString(text)
	if err != nil {
		return
	}
	itSetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(p)))
}

func itRegisterClass() error {
	itClassOnce.Do(func() {
		hinst, _, _ := itGetModuleHandleW.Call(0)
		wc := itWndClassEx{
			cbSize:        uint32(unsafe.Sizeof(itWndClassEx{})),
			style:         0x0003, // CS_HREDRAW | CS_VREDRAW
			lpfnWndProc:   itTestWndProcCallback,
			hInstance:     hinst,
			hbrBackground: 6, // COLOR_WINDOW + 1
			lpszClassName: itClassName,
		}
		r, _, err := itRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
		if r == 0 {
			itClassErr = fmt.Errorf("RegisterClassExW: %w", err)
		}
	})
	return itClassErr
}

// createTestWindow 建一个固定尺寸的顶层窗口；nodes > 0 时在客户区铺 nodes 个静态子控件，
// 用来模拟节点数较多的窗口。窗口以不抢前台的方式显示（SW_SHOWNOACTIVATE），
// 测试不改变当前前台窗口。调用进程负责跑消息循环或销毁窗口。
func createTestWindow(title string, nodes int) (uintptr, error) {
	if err := itRegisterClass(); err != nil {
		return 0, err
	}
	cls, _ := syscall.UTF16PtrFromString("AqComputerWinIntegrationClass")
	ttl, err := syscall.UTF16PtrFromString(title)
	if err != nil {
		return 0, err
	}
	hinst, _, _ := itGetModuleHandleW.Call(0)
	hwnd, _, callErr := itCreateWindowExW.Call(
		0, uintptr(unsafe.Pointer(cls)), uintptr(unsafe.Pointer(ttl)),
		itWSOverlappedWindow,
		120, 120, 520, 360,
		0, 0, hinst, 0,
	)
	if hwnd == 0 {
		return 0, fmt.Errorf("CreateWindowExW: %w", callErr)
	}
	itShowWindow.Call(hwnd, 4) // SW_SHOWNOACTIVATE：可见但不抢前台
	itUpdateWindow.Call(hwnd)
	if nodes > 0 {
		// 一个分组容器挂全部静态文本：仍走 Window → Group → Text 的层级，
		// 又不会因为大量并列分组把窗口根节点的跨进程读取撑得过大。
		groupCls, _ := syscall.UTF16PtrFromString("BUTTON")
		staticCls, _ := syscall.UTF16PtrFromString("STATIC")
		groupStyle := itWSChild | itWSVisible | 0x7 // BS_GROUPBOX
		staticStyle := itWSChild | itWSVisible
		const perGroup = 1300
		created := 0
		for g := 0; created < nodes; g++ {
			groupName, _ := syscall.UTF16PtrFromString("g" + strconv.Itoa(g))
			gx := 8 + (g%3)*170
			gy := 8 + (g/3)*36
			group, _, gErr := itCreateWindowExW.Call(
				0, uintptr(unsafe.Pointer(groupCls)), uintptr(unsafe.Pointer(groupName)),
				groupStyle, uintptr(gx), uintptr(gy), 160, 100,
				hwnd, uintptr(2000+g), hinst, 0,
			)
			if group == 0 {
				itDestroyWindow.Call(hwnd)
				return 0, fmt.Errorf("create group %d: %w", g, gErr)
			}
			n := nodes - created
			if n > perGroup {
				n = perGroup
			}
			for i := 0; i < n; i++ {
				idx := created + i
				name, _ := syscall.UTF16PtrFromString("n" + strconv.Itoa(idx))
				x := 4 + (i%10)*15
				y := 12 + (i/10)*14
				child, _, cErr := itCreateWindowExW.Call(
					0, uintptr(unsafe.Pointer(staticCls)), uintptr(unsafe.Pointer(name)),
					staticStyle, uintptr(x), uintptr(y), 14, 12,
					group, uintptr(itCtrlFirstGenerated+idx), hinst, 0,
				)
				if child == 0 {
					itDestroyWindow.Call(hwnd)
					return 0, fmt.Errorf("create static %d: %w", idx, cErr)
				}
			}
			created += n
		}
		return hwnd, nil
	}
	buttonCls, _ := syscall.UTF16PtrFromString("BUTTON")
	editCls, _ := syscall.UTF16PtrFromString("EDIT")
	staticCls, _ := syscall.UTF16PtrFromString("STATIC")
	buttonLabel, _ := syscall.UTF16PtrFromString("Press Me")
	initial, _ := syscall.UTF16PtrFromString("initial")
	ready, _ := syscall.UTF16PtrFromString("ready")
	children := []struct {
		class *uint16
		text  *uint16
		style uintptr
		x, y  uintptr
		w, h  uintptr
		id    int
	}{
		{buttonCls, buttonLabel, itWSChild | itWSVisible | itWSTabStop, 20, 20, 120, 32, itCtrlButton},
		{editCls, initial, itWSChild | itWSVisible | itWSBorder | itESAutoHScroll, 20, 70, 220, 28, itCtrlEdit},
		{staticCls, ready, itWSChild | itWSVisible, 20, 115, 220, 24, itCtrlStatic},
	}
	for _, c := range children {
		child, _, cErr := itCreateWindowExW.Call(
			0, uintptr(unsafe.Pointer(c.class)), uintptr(unsafe.Pointer(c.text)),
			c.style, c.x, c.y, c.w, c.h,
			hwnd, uintptr(c.id), hinst, 0,
		)
		if child == 0 {
			itDestroyWindow.Call(hwnd)
			return 0, fmt.Errorf("create child %d: %w", c.id, cErr)
		}
	}
	return hwnd, nil
}

func pumpTestMessages() {
	var m itMsg
	for {
		r, _, _ := itGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			return
		}
		itTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		itDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}

// selfWindow 测试进程内建的带消息泵顶层窗口：窗口与消息循环钉在同一条 OS 线程上，
// 这样跨线程枚举标题与截图不会卡在无泵的窗口上。
type selfWindow struct {
	hwnd uintptr
	done chan struct{}
}

func startSelfWindow(t *testing.T, title string) *selfWindow {
	t.Helper()
	if err := itRegisterClass(); err != nil {
		t.Fatalf("register test window class: %v", err)
	}
	type created struct {
		hwnd uintptr
		err  error
	}
	ch := make(chan created, 1)
	sw := &selfWindow{done: make(chan struct{})}
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		hwnd, err := createTestWindow(title, 0)
		ch <- created{hwnd: hwnd, err: err}
		if err != nil {
			close(sw.done)
			return
		}
		pumpTestMessages()
		close(sw.done)
	}()
	c := <-ch
	if c.err != nil {
		t.Fatalf("create own window: %v", c.err)
	}
	sw.hwnd = c.hwnd
	t.Cleanup(sw.close)
	return sw
}

// close 发 WM_CLOSE 让窗口在自己的线程上销毁并退出消息循环。
func (s *selfWindow) close() {
	if s == nil || s.hwnd == 0 {
		return
	}
	itPostMessageW.Call(s.hwnd, itWMClose, 0, 0)
	select {
	case <-s.done:
	case <-time.After(5 * time.Second):
	}
	s.hwnd = 0
}

// TestComputerWinHelperProcess 仅作为子进程窗口宿主；正常测试运行下立即返回。
func TestComputerWinHelperProcess(t *testing.T) {
	mode := os.Getenv("AQ_CW_HELPER")
	if mode == "" {
		return
	}
	// 窗口属于创建它的 OS 线程，消息循环必须留在同一线程上。
	runtime.LockOSThread()
	nodes := 0
	if mode == "many" {
		nodes, _ = strconv.Atoi(os.Getenv("AQ_CW_HELPER_NODES"))
		if nodes <= 0 {
			nodes = 1300
		}
	}
	title := "AQ ComputerWin Test " + strconv.Itoa(os.Getpid())
	hwnd, err := createTestWindow(title, nodes)
	if err != nil {
		fmt.Fprintf(os.Stderr, "helper create window: %v\n", err)
		os.Exit(2)
	}
	itShowWindow.Call(hwnd, 4) // SW_SHOWNOACTIVATE：可见但不抢前台
	itUpdateWindow.Call(hwnd)
	fmt.Printf("READY %d %d\n", hwnd, os.Getpid())
	os.Stdout.Sync()
	pumpTestMessages()
}

// itSystemTimes 返回系统累计空闲时间与总时间（FILETIME 100ns 刻度），用来识别外部 CPU 负载。
func itSystemTimes() (idle, total uint64) {
	var i, k, u syscall.Filetime
	r, _, _ := itGetSystemTimes.Call(
		uintptr(unsafe.Pointer(&i)), uintptr(unsafe.Pointer(&k)), uintptr(unsafe.Pointer(&u)))
	if r == 0 {
		return 0, 0
	}
	ticks := func(ft syscall.Filetime) uint64 {
		return uint64(ft.HighDateTime)<<32 | uint64(ft.LowDateTime)
	}
	kt := ticks(k)
	return ticks(i), kt + ticks(u)
}

type helperProc struct {
	cmd  *exec.Cmd
	hwnd uintptr
	pid  int
	err  *bytes.Buffer
	once sync.Once
}

func startHelper(t *testing.T, mode string, nodes int) *helperProc {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestComputerWinHelperProcess$")
	env := append(os.Environ(), "AQ_CW_HELPER="+mode)
	if nodes > 0 {
		env = append(env, fmt.Sprintf("AQ_CW_HELPER_NODES=%d", nodes))
	}
	cmd.Env = env
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	stderr := &bytes.Buffer{}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	h := &helperProc{cmd: cmd, err: stderr}
	t.Cleanup(h.stop)

	type ready struct {
		hwnd uintptr
		pid  int
		err  error
	}
	ch := make(chan ready, 1)
	go func() {
		sc := bufio.NewScanner(stdout)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if !strings.HasPrefix(line, "READY ") {
				continue
			}
			fields := strings.Fields(line)
			if len(fields) != 3 {
				ch <- ready{err: fmt.Errorf("malformed READY line %q", line)}
				return
			}
			hw, err := strconv.ParseUint(fields[1], 10, 64)
			if err != nil {
				ch <- ready{err: err}
				return
			}
			pid, _ := strconv.Atoi(fields[2])
			ch <- ready{hwnd: uintptr(hw), pid: pid}
			return
		}
		ch <- ready{err: fmt.Errorf("helper exited before READY: %s", stderr.String())}
	}()
	select {
	case r := <-ch:
		if r.err != nil {
			t.Fatalf("start helper: %v", r.err)
		}
		h.hwnd, h.pid = r.hwnd, r.pid
	case <-time.After(15 * time.Second):
		t.Fatalf("helper did not report READY in 15s")
	}
	return h
}

func (h *helperProc) stop() {
	h.once.Do(func() {
		if h.cmd.Process != nil {
			_ = h.cmd.Process.Kill()
		}
		_ = h.cmd.Wait()
	})
}

func (h *helperProc) waitGone(t *testing.T, c port.Computer) {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		ws, err := c.Windows(context.Background(), appIDFromPID(h.pid))
		if err == nil {
			found := false
			for _, w := range ws {
				if w.ID == windowIDFromHandle(h.pid, h.hwnd) {
					found = true
				}
			}
			if !found {
				return
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("helper window %#x still enumerated after the process exited", h.hwnd)
}

func findWindow(wins []port.ComputerWindow, id port.ComputerWindowID) (port.ComputerWindow, bool) {
	for _, w := range wins {
		if w.ID == id {
			return w, true
		}
	}
	return port.ComputerWindow{}, false
}

func elementByText(t *testing.T, snap port.ComputerSnapshot, fragments ...string) port.ComputerElementID {
	t.Helper()
	for _, line := range strings.Split(snap.Text, "\n") {
		ok := true
		for _, f := range fragments {
			if !strings.Contains(line, f) {
				ok = false
				break
			}
		}
		if !ok {
			continue
		}
		start := strings.Index(line, "[")
		end := strings.Index(line, "]")
		if start < 0 || end <= start+1 {
			t.Fatalf("line has no element id: %q", line)
		}
		return port.ComputerElementID(line[start+1 : end])
	}
	t.Fatalf("no snapshot line contains %v in:\n%s", fragments, snap.Text)
	return ""
}

type itPoint struct{ x, y int32 }

func cursorPos() itPoint {
	var p itPoint
	itGetCursorPos.Call(uintptr(unsafe.Pointer(&p)))
	return p
}

func itHasPNG(data []byte) bool {
	return len(data) > 8 && bytes.Equal(data[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})
}

// 真实 UIA 集成：读树、复用工作线程、旧快照拒绝、后台 invoke/setValue、目标本进程拒绝、
// 窗口关闭后返回窗口已变、窗口截图与整桌面截图。
func TestComputerWinIntegration(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in -short")
	}
	if state, reason := DesktopState(); state != port.DesktopOK {
		t.Skipf("desktop not available: %s (%s)", state, reason)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	helper := startHelper(t, "interact", 0)
	winID := windowIDFromHandle(helper.pid, helper.hwnd)
	c := New()
	cc := c.(*computer)

	// 等窗口出现在清单里；顺便验证 Apps 归并与窗口过滤。
	var win port.ComputerWindow
	deadline := time.Now().Add(8 * time.Second)
	for {
		ws, err := c.Windows(ctx, appIDFromPID(helper.pid))
		if err != nil {
			t.Fatalf("Windows(app): %v", err)
		}
		if w, ok := findWindow(ws, winID); ok {
			win = w
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("helper window %s not enumerated; app windows = %+v", winID, ws)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !strings.Contains(win.Title, "AQ ComputerWin Test") || win.Bounds.Right <= win.Bounds.Left {
		t.Fatalf("window = %+v", win)
	}
	apps, err := c.Apps(ctx)
	if err != nil {
		t.Fatalf("Apps: %v", err)
	}
	foundApp := false
	for _, a := range apps {
		if a.ID == appIDFromPID(helper.pid) && a.Windows >= 1 && a.PID == helper.pid {
			foundApp = true
		}
	}
	if !foundApp {
		t.Fatalf("Apps 缺 helper 进程 %d: %+v", helper.pid, apps)
	}
	if ws, err := c.Windows(ctx, "not-an-app"); err != nil || len(ws) != 0 {
		t.Fatalf("Windows(invalid) = %v, %v; want empty", ws, err)
	}

	// 本进程窗口：能列出、能截图（截屏不经 UIA，不走同进程互等那条路），但读树仍拒。
	self := startSelfWindow(t, "AQ ComputerWin Self")
	selfID := windowIDFromHandle(os.Getpid(), self.hwnd)
	selfDeadline := time.Now().Add(5 * time.Second)
	for {
		ws, err := c.Windows(ctx, appIDFromPID(os.Getpid()))
		if err != nil {
			t.Fatalf("Windows(self app): %v", err)
		}
		if _, ok := findWindow(ws, selfID); ok {
			break
		}
		if time.Now().After(selfDeadline) {
			t.Fatalf("own window %s missing from windows: %+v", selfID, ws)
		}
		time.Sleep(50 * time.Millisecond)
	}
	_, selfErr := c.Snapshot(ctx, port.ComputerSnapshotRequest{Window: selfID})
	if !errors.Is(selfErr, port.ErrComputerSelf) {
		t.Fatalf("Snapshot(self) = %v, want ErrComputerSelf", selfErr)
	}
	selfShot, err := c.Screenshot(ctx, selfID)
	if err != nil {
		t.Fatalf("Screenshot(self): %v", err)
	}
	if selfShot.Width <= 0 || selfShot.Height <= 0 || !itHasPNG(selfShot.Data) {
		t.Fatalf("self screenshot = %dx%d, %d bytes", selfShot.Width, selfShot.Height, len(selfShot.Data))
	}

	// 第一次快照：标准控件应出现且带动作标记。
	start := time.Now()
	snap1, err := c.Snapshot(ctx, port.ComputerSnapshotRequest{Window: winID})
	if err != nil {
		t.Fatalf("Snapshot 1: %v", err)
	}
	t.Logf("snapshot 1: %d nodes, %d chars, %v\n%s", snap1.Nodes, len(snap1.Text), time.Since(start), snap1.Text)
	if snap1.ID != "s1" || snap1.Window != winID || snap1.Title != win.Title {
		t.Fatalf("snap1 metadata = id:%q window:%q title:%q", snap1.ID, snap1.Window, snap1.Title)
	}
	if !strings.Contains(snap1.Text, `Button "Press Me"`) || !strings.Contains(snap1.Text, "actions=invoke") {
		t.Fatalf("snapshot 1 missing button:\n%s", snap1.Text)
	}
	if !strings.Contains(snap1.Text, `value="initial"`) || !strings.Contains(snap1.Text, "actions=setValue") {
		t.Fatalf("snapshot 1 missing edit:\n%s", snap1.Text)
	}
	if !strings.Contains(snap1.Text, `"ready"`) {
		t.Fatalf("snapshot 1 missing static text:\n%s", snap1.Text)
	}
	buttonID := elementByText(t, snap1, `Button "Press Me"`)
	editID := elementByText(t, snap1, "actions=setValue")

	// 第二次快照复用同一工作线程与 COM 对象，旧快照整体作废。
	workerBefore := cc.worker
	snap2, err := c.Snapshot(ctx, port.ComputerSnapshotRequest{Window: winID})
	if err != nil {
		t.Fatalf("Snapshot 2: %v", err)
	}
	if snap2.ID != "s2" || cc.worker != workerBefore {
		t.Fatalf("snap2 id=%q workerReused=%v", snap2.ID, cc.worker == workerBefore)
	}
	if cc.snap == nil || cc.snap.ID != "s2" {
		t.Fatalf("active snapshot not replaced: %+v", cc.snap)
	}
	if _, err := c.Act(ctx, snap1.ID, buttonID, port.ActInvoke, nil); !errors.Is(err, port.ErrComputerStaleSnapshot) {
		t.Fatalf("Act(old snapshot) = %v, want ErrComputerStaleSnapshot", err)
	}
	if _, err := c.Act(ctx, snap2.ID, "e9999", port.ActInvoke, nil); !errors.Is(err, port.ErrComputerStaleSnapshot) {
		t.Fatalf("Act(unknown element) = %v, want ErrComputerStaleSnapshot", err)
	}
	if _, err := c.Act(ctx, snap2.ID, editID, "click", nil); err == nil || !strings.Contains(err.Error(), `unsupported action`) {
		t.Fatalf("Act(unsupported) = %v", err)
	}
	if _, err := c.Act(ctx, snap2.ID, buttonID, port.ActSetValue, json.RawMessage(`"x"`)); err == nil || !strings.Contains(err.Error(), "does not support setValue") {
		t.Fatalf("Act(setValue on button) = %v", err)
	}
	if _, err := c.Act(ctx, snap2.ID, buttonID, port.ActInvoke, json.RawMessage(`"x"`)); err == nil || !strings.Contains(err.Error(), "takes no value") {
		t.Fatalf("Act(invoke with arg) = %v", err)
	}

	// 后台 invoke：光标与前台窗口都不动，控件收到点击并更新静态文本。
	beforeFG := foregroundWindow()
	beforePos := cursorPos()
	actRes, err := c.Act(ctx, snap2.ID, buttonID, port.ActInvoke, nil)
	if err != nil {
		t.Fatalf("Act(invoke): %v", err)
	}
	afterFG := foregroundWindow()
	afterPos := cursorPos()
	externalForegroundChange := false
	if afterFG != beforeFG {
		if afterFG == helper.hwnd {
			t.Fatalf("background invoke brought helper window to foreground: %#x -> %#x", beforeFG, afterFG)
		}
		// 本机同时有人在切换窗口时会改全局前台，不能归因于 invoke；只要求没把 helper 抢到前台。
		externalForegroundChange = true
		t.Logf("foreground changed by another window during background invoke: %#x -> %#x", beforeFG, afterFG)
	}
	if afterPos != beforePos {
		// UIA Invoke 不注入鼠标事件；本机同时有人在动鼠标时坐标可能变，记日志不判失败。
		t.Logf("cursor moved during background invoke: %+v -> %+v", beforePos, afterPos)
	}
	if !externalForegroundChange && actRes.ForegroundChanged {
		t.Fatal("ForegroundChanged reported true while foreground stayed put")
	}
	snap3, err := c.Snapshot(ctx, port.ComputerSnapshotRequest{Window: winID})
	if err != nil {
		t.Fatalf("Snapshot 3: %v", err)
	}
	if !strings.Contains(snap3.Text, `"clicked 1"`) {
		t.Fatalf("invoke did not reach helper window:\n%s", snap3.Text)
	}

	// setValue：写入 Edit 的标准 ValuePattern，下一次快照读到新值。
	editID3 := elementByText(t, snap3, "actions=setValue")
	if _, err := c.Act(ctx, snap3.ID, editID3, port.ActSetValue, json.RawMessage(`"hello uia"`)); err != nil {
		t.Fatalf("Act(setValue): %v", err)
	}
	snap4, err := c.Snapshot(ctx, port.ComputerSnapshotRequest{Window: winID})
	if err != nil {
		t.Fatalf("Snapshot 4: %v", err)
	}
	if !strings.Contains(snap4.Text, `value="hello uia"`) {
		t.Fatalf("setValue not reflected in next snapshot:\n%s", snap4.Text)
	}
	if _, err := c.Act(ctx, snap4.ID, editID3, port.ActSetValue, json.RawMessage(`null`)); err == nil || !strings.Contains(err.Error(), "takes a string value") {
		t.Fatalf("Act(setValue null) = %v", err)
	}

	// 空 id 取前台：仅当本测试进程能把 helper 窗口提到前台时验证。
	prevFG := foregroundWindow()
	itSetForegroundWindow.Call(helper.hwnd)
	time.Sleep(150 * time.Millisecond)
	if foregroundWindow() == helper.hwnd {
		fgSnap, err := c.Snapshot(ctx, port.ComputerSnapshotRequest{})
		if err != nil {
			t.Fatalf("Snapshot(foreground): %v", err)
		}
		if fgSnap.Window != winID {
			t.Fatalf("Snapshot(foreground) window = %q, want %q", fgSnap.Window, winID)
		}
	} else {
		t.Log("could not bring helper to foreground; skipped empty-window Snapshot check")
	}
	if prevFG != 0 && prevFG != helper.hwnd {
		itSetForegroundWindow.Call(prevFG)
	}

	// 截图：窗口与整桌面都必须给出 PNG 字节和正尺寸。
	winShot, err := c.Screenshot(ctx, winID)
	if err != nil {
		t.Fatalf("Screenshot(window): %v", err)
	}
	if winShot.Width <= 0 || winShot.Height <= 0 || !itHasPNG(winShot.Data) {
		t.Fatalf("window screenshot = %dx%d, %d bytes", winShot.Width, winShot.Height, len(winShot.Data))
	}
	if _, err := c.Screenshot(ctx, "not-a-window-id"); !errors.Is(err, port.ErrComputerWindowChanged) {
		t.Fatalf("Screenshot(invalid) = %v, want ErrComputerWindowChanged", err)
	}
	screenShot, err := c.Screen(ctx)
	if err != nil {
		t.Fatalf("Screen: %v", err)
	}
	if screenShot.Width <= 0 || screenShot.Height <= 0 || !itHasPNG(screenShot.Data) {
		t.Fatalf("screen screenshot = %dx%d, %d bytes", screenShot.Width, screenShot.Height, len(screenShot.Data))
	}

	// 窗口关闭：关闭前重新读一份快照（前面的前台检查可能已覆盖旧快照），
	// 关闭后对这份快照发动作报窗口已变，再读旧窗口 id 也报窗口已变。
	snapClose, err := c.Snapshot(ctx, port.ComputerSnapshotRequest{Window: winID})
	if err != nil {
		t.Fatalf("Snapshot(before close): %v", err)
	}
	closeButtonID := elementByText(t, snapClose, `Button "Press Me"`)
	helper.stop()
	helper.waitGone(t, c)
	if _, err := c.Act(ctx, snapClose.ID, closeButtonID, port.ActInvoke, nil); !errors.Is(err, port.ErrComputerWindowChanged) {
		t.Fatalf("Act(after close) = %v, want ErrComputerWindowChanged", err)
	}
	if _, err := c.Snapshot(ctx, port.ComputerSnapshotRequest{Window: winID}); !errors.Is(err, port.ErrComputerWindowChanged) {
		t.Fatalf("Snapshot(after close) = %v, want ErrComputerWindowChanged", err)
	}
	if _, err := c.Screenshot(ctx, winID); !errors.Is(err, port.ErrComputerWindowChanged) {
		t.Fatalf("Screenshot(after close) = %v, want ErrComputerWindowChanged", err)
	}
}

// 约 1300 个节点的窗口：第二次读取复用缓存会话，须在 1.5s 内完成。
func TestComputerWinManyNodes(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test skipped in -short")
	}
	if state, reason := DesktopState(); state != port.DesktopOK {
		t.Skipf("desktop not available: %s (%s)", state, reason)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	const nodeCount = 1300
	helper := startHelper(t, "many", nodeCount)
	winID := windowIDFromHandle(helper.pid, helper.hwnd)
	c := &computer{watchdog: 2 * time.Minute} // 并发 go test 下首次预热可能排队很久，放宽只为让计时测试跑完；生产默认 4s
	cc := c

	deadline := time.Now().Add(10 * time.Second)
	for {
		ws, err := c.Windows(ctx, appIDFromPID(helper.pid))
		if err == nil {
			if _, ok := findWindow(ws, winID); ok {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("many-node helper window not enumerated")
		}
		time.Sleep(50 * time.Millisecond)
	}

	req := port.ComputerSnapshotRequest{Window: winID, MaxNodes: 2000, MaxChars: 100000}
	firstStart := time.Now()
	snap1, err := c.Snapshot(ctx, req)
	if err != nil {
		t.Fatalf("first snapshot: %v", err)
	}
	firstDur := time.Since(firstStart)
	if snap1.Nodes < nodeCount {
		t.Fatalf("first snapshot nodes = %d, want >= %d", snap1.Nodes, nodeCount)
	}
	worker := cc.worker
	idle0, total0 := itSystemTimes()
	secondStart := time.Now()
	snap2, err := c.Snapshot(ctx, req)
	if err != nil {
		t.Fatalf("second snapshot: %v", err)
	}
	secondDur := time.Since(secondStart)
	idle1, total1 := itSystemTimes()
	busy := 0.0
	if total1 > total0 {
		busy = float64((total1-total0)-(idle1-idle0)) / float64(total1-total0)
	}
	t.Logf("nodes=%d first=%v second=%v systemBusy=%.0f%% chars=%d",
		snap2.Nodes, firstDur, secondDur, busy*100, len(snap2.Text))
	if snap2.Nodes < nodeCount {
		t.Fatalf("second snapshot nodes = %d, want >= %d", snap2.Nodes, nodeCount)
	}
	if cc.worker != worker {
		t.Fatal("second snapshot rebuilt the UIA worker")
	}
	// 1.5s 是空闲机器上的交互预算；并行 go test 会吃满核，外部负载把墙钟拉长时只告警，
	// 机器空闲时仍严格执行预算（生产路径的看门狗默认 4s，这里放宽只为让计时测试能在满载下跑完）。
	const secondBudget = 1500 * time.Millisecond
	const loadedThreshold = 0.30
	const hardLimit = 15 * time.Second
	if secondDur > secondBudget {
		if secondDur > hardLimit {
			t.Fatalf("second read of %d nodes took %v, beyond hard limit %v (system CPU busy %.0f%%)",
				snap2.Nodes, secondDur, hardLimit, busy*100)
		}
		if busy > loadedThreshold || raceInstrumented {
			t.Logf("WARN second read of %d nodes took %v (> %v) under %.0f%% system CPU load (race=%v); skipping strict budget check",
				snap2.Nodes, secondDur, secondBudget, busy*100, raceInstrumented)
		} else {
			t.Fatalf("second read of %d nodes took %v, want <= %v (system CPU busy %.0f%%)",
				snap2.Nodes, secondDur, secondBudget, busy*100)
		}
	}
}
