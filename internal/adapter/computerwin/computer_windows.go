//go:build windows

package computerwin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/adapter/screencap"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// New Windows 实现：能力协商、窗口清单、UIA 快照与动作、窗口与整桌面截图。
func New() port.Computer {
	return &computer{watchdog: defaultUIAWatchdog}
}

type computer struct {
	mu       sync.Mutex
	worker   *uiaWorker
	watchdog time.Duration
	snap     *snapshotState
	nextSnap uint64
}

type snapshotElement struct {
	node    *comNode
	actions map[string]bool
}

type snapshotState struct {
	ID     port.ComputerSnapshotID
	Window port.ComputerWindowID
	HWND   uintptr
	PID    int
	elems  map[port.ComputerElementID]snapshotElement
}

func (s *snapshotState) release() {
	if s == nil {
		return
	}
	for _, e := range s.elems {
		if e.node != nil && e.node.el != nil {
			e.node.el.release()
		}
	}
	s.elems = nil
}

// Capabilities Windows 的 UIA 与截屏能力都报 true；桌面是否可用由 Desktop 四态单独申报。
func (c *computer) Capabilities() port.ComputerCapabilities {
	state, reason := DesktopState()
	return port.ComputerCapabilities{
		Platform:        "windows",
		Desktop:         state,
		Accessibility:   true,
		ScreenRecording: true,
		Routes:          []string{port.RouteAccessibility},
		Reason:          reason,
	}
}

func (c *computer) checkDesktop() error {
	state, reason := DesktopState()
	switch state {
	case port.DesktopOK:
		return nil
	case port.DesktopLocked:
		return port.ErrComputerLocked
	case port.DesktopNoDesktop:
		return port.ErrComputerNoDesktop
	default:
		if reason != "" {
			return fmt.Errorf("%w: %s", port.ErrComputerNoDesktop, reason)
		}
		return port.ErrComputerNoDesktop
	}
}

func (c *computer) workerLocked() *uiaWorker {
	if c.worker == nil {
		c.worker = newUIAWorker(c.watchdog)
	}
	return c.worker
}

func (c *computer) Apps(ctx context.Context) ([]port.ComputerApp, error) {
	if err := c.checkDesktop(); err != nil {
		return nil, err
	}
	wins, err := screencap.Windows(ctx)
	if err != nil {
		return nil, err
	}
	index := make(map[int]int)
	var apps []port.ComputerApp
	for _, w := range wins {
		if w.PID <= 0 {
			continue
		}
		if i, ok := index[w.PID]; ok {
			apps[i].Windows++
			if apps[i].Name == "" && w.App != "" {
				apps[i].Name = w.App
			}
			continue
		}
		name := w.App
		if name == "" {
			name = w.Title
		}
		index[w.PID] = len(apps)
		apps = append(apps, port.ComputerApp{
			ID:      appIDFromPID(w.PID),
			Name:    name,
			PID:     w.PID,
			Windows: 1,
		})
	}
	return apps, nil
}

func (c *computer) Windows(ctx context.Context, app port.ComputerAppID) ([]port.ComputerWindow, error) {
	if err := c.checkDesktop(); err != nil {
		return nil, err
	}
	wantPID := 0
	filter := false
	if app != "" {
		pid, ok := parseAppID(app)
		if !ok {
			return []port.ComputerWindow{}, nil
		}
		wantPID = pid
		filter = true
	}
	wins, err := screencap.Windows(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]port.ComputerWindow, 0, len(wins))
	for _, w := range wins {
		if filter && w.PID != wantPID {
			continue
		}
		out = append(out, port.ComputerWindow{
			ID:         windowIDFromHandle(w.PID, w.Handle),
			Title:      w.Title,
			App:        w.App,
			Bounds:     w.Rect,
			Foreground: w.Foreground,
			Minimized:  w.Minimized,
		})
	}
	return out, nil
}

func (c *computer) Snapshot(ctx context.Context, req port.ComputerSnapshotRequest) (port.ComputerSnapshot, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.checkDesktop(); err != nil {
		return port.ComputerSnapshot{}, err
	}
	if req.Window == "" {
		if pid, ok := windowPID(foregroundWindow()); ok && pid == os.Getpid() {
			return port.ComputerSnapshot{}, port.ErrComputerSelf
		}
	} else if pid, hwnd, ok := parseWindowID(req.Window); ok && pid == os.Getpid() && windowStillValid(hwnd, pid) {
		return port.ComputerSnapshot{}, port.ErrComputerSelf
	}
	target, err := resolveTargetWindow(ctx, req.Window)
	if err != nil {
		return port.ComputerSnapshot{}, err
	}
	if target.PID == os.Getpid() {
		return port.ComputerSnapshot{}, port.ErrComputerSelf
	}
	winID := req.Window
	if winID == "" {
		winID = windowIDFromHandle(target.PID, target.Handle)
	}
	snapNum := c.nextSnap + 1
	snapID := port.ComputerSnapshotID("s" + fmt.Sprint(snapNum))

	var out port.ComputerSnapshot
	var newSnap *snapshotState
	worker := c.workerLocked()
	err = worker.do(ctx, func(cl *uiaClient, abandoned func() bool) error {
		if abandoned() {
			return errRequestAbandoned
		}
		src := &comSnapshotSource{client: cl, elems: make(map[port.ComputerElementID]snapshotElement)}
		keep := true
		defer func() {
			if keep {
				for _, e := range src.elems {
					if e.node != nil && e.node.el != nil {
						e.node.el.release()
					}
				}
			}
		}()
		rootEl, err := cl.auto.elementFromHandleBuildCache(target.Handle, cl.cache)
		if err != nil {
			return err
		}
		root := &comNode{el: rootEl, childrenCached: true}
		proj, err := projectSnapshot[*comNode](src, root, req.MaxNodes, req.MaxChars)
		if err != nil {
			return err
		}
		// 超时/取消后迟到的请求不提交：既不换掉调用方手里仍有效的那份快照，也不改 ID 状态。
		if abandoned() {
			return errRequestAbandoned
		}
		newSnap = &snapshotState{
			ID:     snapID,
			Window: winID,
			HWND:   target.Handle,
			PID:    target.PID,
			elems:  src.elems,
		}
		keep = false
		// 新快照生成成功后才释放上一份 COM 引用；失败时旧快照仍然有效。
		if c.snap != nil {
			c.snap.release()
		}
		c.snap = newSnap
		c.nextSnap = snapNum
		out = port.ComputerSnapshot{
			ID:        snapID,
			Window:    winID,
			Title:     target.Title,
			Text:      proj.Text,
			Nodes:     proj.Nodes,
			Truncated: proj.Truncated,
		}
		return nil
	})
	if err != nil {
		return port.ComputerSnapshot{}, mapUIAError(err)
	}
	return out, nil
}

// comNode 是一份 UIA 元素引用；childrenCached 表示该引用已带 Children 范围的缓存
// （根由 ElementFromHandleBuildCache 一次取回，其他节点在读子节点前用 BuildUpdatedCache 补齐）。
type comNode struct {
	el             *uiaElement
	childrenCached bool
	controlType    int32
	hasType        bool
}

type comSnapshotSource struct {
	client *uiaClient
	elems  map[port.ComputerElementID]snapshotElement
}

func (s *comSnapshotSource) read(ref *comNode) (nodeData, error) {
	el := ref.el
	var d nodeData
	ct, err := s.controlType(ref)
	if err != nil {
		return d, err
	}
	d.ControlType = ct
	name, err := el.cachedString(uiaNamePropertyID)
	if err != nil {
		return d, err
	}
	d.Name = name
	// 这些叶控件没有 Invoke/Value pattern，省掉两次属性读取。
	if leafWithoutActions(ct) {
		return d, nil
	}
	// 容器类控件不提供这两个 pattern，按类型直接跳过现读。
	if nonActionContainerType(ct) {
		return d, nil
	}
	// pattern 可用性不随批量缓存下发：缓存所有子节点时只带 Name/ControlType 两项，
	// 把取子开销留给真正可能带动作的节点去现读。
	invokeAvail, err := el.currentBool(uiaInvokePatternAvailableID)
	if err != nil {
		return d, err
	}
	if invokeAvail {
		d.Actions = append(d.Actions, port.ActInvoke)
	}
	valueAvail, err := el.currentBool(uiaValuePatternAvailableID)
	if err != nil {
		return d, err
	}
	if valueAvail {
		// 值文本不随批量缓存请求下发（它有值的控件只占少数，全量缓存会抬高每个节点的取子开销），
		// 只对真的支持 ValuePattern 的节点现读一次。
		value, err := el.currentString(uiaValueValuePropertyID)
		if err != nil {
			return d, err
		}
		d.Value = value
		d.Actions = append(d.Actions, port.ActSetValue)
	}
	return d, nil
}

func (s *comSnapshotSource) controlType(ref *comNode) (int32, error) {
	if ref.hasType {
		return ref.controlType, nil
	}
	ct, err := ref.el.cachedInt(uiaControlTypePropertyID)
	if err != nil {
		return 0, err
	}
	ref.controlType, ref.hasType = ct, true
	return ct, nil
}

// children 一次取回直接子节点：已知叶控件不跨进程取子节点；其余节点先补齐 Children 缓存，
// 再从缓存里列出子元素，避免逐节点走 TreeWalker 的两次跨进程往返。
func (s *comSnapshotSource) children(ref *comNode) ([]*comNode, error) {
	if ref.el == nil {
		return nil, nil
	}
	ct, err := s.controlType(ref)
	if err != nil {
		return nil, err
	}
	if leafControlType(ct) {
		return nil, nil
	}
	if !ref.childrenCached {
		updated, err := ref.el.buildUpdatedCache(s.client.cache)
		if err != nil {
			return nil, err
		}
		ref.el.release()
		ref.el = updated
		ref.childrenCached = true
	}
	els, err := ref.el.cachedChildren()
	if err != nil {
		return nil, err
	}
	out := make([]*comNode, 0, len(els))
	for _, el := range els {
		out = append(out, &comNode{el: el})
	}
	return out, nil
}

// leafControlType 这些控件类型在 ControlView 里没有子节点，省掉一次跨进程的缓存补齐。
// 只收确定是叶子的类型；可能带子节点的容器、按钮、列表项等一律走正常取子节点路径。
// 这是性能启发式而非契约：若某个 provider 给这些类型挂上子节点或额外 pattern，这里会
// 静默漏掉——遇到漏读/漏动作时先回退这一层（去掉对应类型或改全量现读）。
func leafControlType(ct int32) bool {
	switch ct {
	case 50004, // Edit
		50006, // Image
		50012, // ProgressBar
		50020, // Text
		50022, // ToolTip
		50027, // Thumb
		50038: // Separator
		return true
	}
	return false
}

// leafWithoutActions 是 leafControlType 中不具备 Invoke/Value pattern 的那些；Edit 需要读写值，排除。
func leafWithoutActions(ct int32) bool {
	return leafControlType(ct) && ct != 50004
}

// nonActionContainerType 容器类控件（窗口、面板、分组、标题栏、菜单条、列表框等）在
// ControlView 里不实现 Invoke/Value pattern，省掉两次现读的属性往返。
func nonActionContainerType(ct int32) bool {
	switch ct {
	case 50008, // List
		50009, // Menu
		50010, // MenuBar
		50017, // StatusBar
		50018, // Tab
		50021, // ToolBar
		50023, // Tree
		50026, // Group
		50028, // DataGrid
		50032, // Window
		50033, // Pane
		50034, // Header
		50036, // Table
		50039, // SemanticZoom
		50040: // AppBar
		return true
	}
	return false
}

func (s *comSnapshotSource) keep(ref *comNode, id port.ComputerElementID, actions []string) {
	set := make(map[string]bool, len(actions))
	for _, a := range actions {
		set[a] = true
	}
	s.elems[id] = snapshotElement{node: ref, actions: set}
}

func (s *comSnapshotSource) release(ref *comNode) {
	if ref != nil && ref.el != nil {
		ref.el.release()
	}
}

func (c *computer) Act(ctx context.Context, id port.ComputerSnapshotID, el port.ComputerElementID, action string, arg json.RawMessage) (port.ComputerActResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.checkDesktop(); err != nil {
		return port.ComputerActResult{}, err
	}
	var result port.ComputerActResult
	worker := c.workerLocked()
	err := worker.do(ctx, func(_ *uiaClient, abandoned func() bool) error {
		if abandoned() {
			return errRequestAbandoned
		}
		if c.snap == nil || c.snap.ID != id {
			return port.ErrComputerStaleSnapshot
		}
		node, ok := c.snap.elems[el]
		if !ok {
			return port.ErrComputerStaleSnapshot
		}
		if !windowStillValid(c.snap.HWND, c.snap.PID) {
			return port.ErrComputerWindowChanged
		}
		switch action {
		case port.ActInvoke:
			if !node.actions[port.ActInvoke] {
				return fmt.Errorf("element %s does not support invoke", el)
			}
			if trimmed := bytes.TrimSpace(arg); len(trimmed) != 0 && string(trimmed) != "null" {
				return errors.New(`action "invoke" takes no value`)
			}
			elem := node.node.el
			before := foregroundWindow()
			p, err := elem.currentInvokePattern()
			if err != nil {
				return err
			}
			if p == nil {
				return fmt.Errorf("element %s does not support invoke", el)
			}
			if abandoned() {
				p.release()
				return errRequestAbandoned
			}
			err = p.invoke()
			p.release()
			if err != nil {
				return mapActionError(err, el, action)
			}
			result.ForegroundChanged = before != foregroundWindow()
		case port.ActSetValue:
			if !node.actions[port.ActSetValue] {
				return fmt.Errorf("element %s does not support setValue", el)
			}
			value, err := parseSetValueArg(arg)
			if err != nil {
				return err
			}
			elem := node.node.el
			before := foregroundWindow()
			p, err := elem.currentValuePattern()
			if err != nil {
				return err
			}
			if p == nil {
				return fmt.Errorf("element %s does not support setValue", el)
			}
			readOnly, err := p.currentIsReadOnly()
			if err != nil {
				p.release()
				return err
			}
			if readOnly {
				p.release()
				return fmt.Errorf("element %s is read-only and cannot be set", el)
			}
			if abandoned() {
				p.release()
				return errRequestAbandoned
			}
			err = p.setValue(value)
			p.release()
			if err != nil {
				return mapActionError(err, el, action)
			}
			result.ForegroundChanged = before != foregroundWindow()
		default:
			return fmt.Errorf("unsupported action %q; use %q or %q", action, port.ActInvoke, port.ActSetValue)
		}
		return nil
	})
	if err != nil {
		return port.ComputerActResult{}, mapUIAError(err)
	}
	return result, nil
}

func parseSetValueArg(arg json.RawMessage) (string, error) {
	trimmed := bytes.TrimSpace(arg)
	if len(trimmed) == 0 {
		return "", errors.New(`action "setValue" needs a value`)
	}
	if trimmed[0] != '"' {
		return "", errors.New(`action "setValue" takes a string value`)
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err != nil {
		return "", errors.New(`action "setValue" takes a string value`)
	}
	return s, nil
}

// Screenshot 抓一个窗口的图像（含被遮挡与最小化）。走 GDI/PrintWindow，不经 UIA，
// 所以本进程自己的窗口也允许截（读树与动作仍由 Snapshot/Act 拒绝本进程）。
func (c *computer) Screenshot(ctx context.Context, win port.ComputerWindowID) (port.Image, error) {
	if err := c.checkDesktop(); err != nil {
		return port.Image{}, err
	}
	if _, _, ok := parseWindowID(win); !ok {
		return port.Image{}, port.ErrComputerWindowChanged
	}
	target, err := resolveTargetWindow(ctx, win)
	if err != nil {
		return port.Image{}, err
	}
	img, err := screencap.Window(ctx, target.Handle)
	if err != nil {
		if !windowStillValid(target.Handle, target.PID) {
			return port.Image{}, port.ErrComputerWindowChanged
		}
		return port.Image{}, err
	}
	return img, nil
}

func (c *computer) Screen(ctx context.Context) (port.Image, error) {
	if err := c.checkDesktop(); err != nil {
		return port.Image{}, err
	}
	return screencap.Screen(ctx)
}

// mapActionError 把动作层的 COM 错误翻成具体报因：不支持/只读/未启用不用平台缺失代替。
func mapActionError(err error, el port.ComputerElementID, action string) error {
	if hr, ok := comErrorCode(err); ok {
		switch hr {
		case uiaHResultElementNotEnabled:
			return fmt.Errorf("element %s is not enabled", el)
		case uiaHResultAccessDenied:
			return port.ErrComputerPermission
		case uiaHResultElementUnavailable, uiaRPCEDisconnected:
			return port.ErrComputerWindowChanged
		case uiaHResultTimeout, uiaRPCETimeout:
			return port.ErrComputerUnresponsive
		case 0x80040204: // UIA_E_NOTSUPPORTED
			return fmt.Errorf("element %s does not support %s", el, action)
		case 0x80131509: // UIA_E_INVALIDOPERATION
			return fmt.Errorf("element %s could not complete %s in its current state", el, action)
		}
	}
	return mapUIAError(err)
}

func mapUIAError(err error) error {
	if err == nil {
		return nil
	}
	for _, sentinel := range []error{
		port.ErrComputerUnsupported, port.ErrComputerNoDesktop, port.ErrComputerLocked,
		port.ErrComputerPermission, port.ErrComputerStaleSnapshot, port.ErrComputerWindowChanged,
		port.ErrComputerSelf, port.ErrComputerUnresponsive,
	} {
		if errors.Is(err, sentinel) {
			return err
		}
	}
	if hr, ok := comErrorCode(err); ok {
		switch hr {
		case uiaHResultAccessDenied:
			return port.ErrComputerPermission
		case uiaHResultElementUnavailable, uiaRPCEDisconnected:
			return port.ErrComputerWindowChanged
		case uiaHResultTimeout, uiaRPCETimeout:
			return port.ErrComputerUnresponsive
		}
		return fmt.Errorf("UI Automation failed: %w", err)
	}
	if strings.TrimSpace(err.Error()) == "" {
		return errors.New("UI Automation operation failed")
	}
	return err
}

var _ port.Computer = (*computer)(nil)
