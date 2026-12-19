//go:build windows

package computerwin

import (
	"errors"
	"fmt"
	"syscall"
	"unsafe"

	"github.com/go-ole/go-ole"
)

// 本文件是 go-ole 的唯一落点：COM 初始化、对象创建与 UIA 接口的 vtable 薄封装。
// 上层只看到 uiaClient / uiaElement 这些 Aquarius 自己的类型；接口槽位按 Windows SDK
// 头文件校对，后续 pattern 在同一布局上追加。

var (
	clsidCUIAutomation8 = ole.NewGUID("{E22AD333-B25F-460C-83D0-0581107395C9}")
	iidIUIAutomation2   = ole.NewGUID("{34723AFF-0C9D-49D0-9896-7AB52DF8CD8A}")

	iidCacheRequest  = ole.NewGUID("{B32A92B5-BC25-4078-9C08-D7EE95C48E03}")
	iidInvokePattern = ole.NewGUID("{FB377FBE-8EA6-46D5-9C73-6499642D3059}")
	iidValuePattern  = ole.NewGUID("{A94CD8B1-0844-4CD6-9D2D-640537AB39E9}")
)

// UIA 属性、控件类型与 pattern 编号（Windows SDK uiautomationclient.h）。
const (
	uiaControlTypePropertyID     = 30003
	uiaNamePropertyID            = 30005
	uiaValueValuePropertyID      = 30045
	uiaInvokePatternAvailableID  = 30031
	uiaValuePatternAvailableID   = 30043
	uiaInvokePatternID           = 10000
	uiaValuePatternID            = 10002
	uiaTreeScopeElement          = 1
	uiaTreeScopeChildren         = 2
	uiaTreeScopeElementAndKids   = uiaTreeScopeElement | uiaTreeScopeChildren
	uiaElementModeFull           = 1
	uiaConnectionTimeoutMS       = 500
	uiaTransactionTimeoutMS      = 2000
	uiaHResultAccessDenied       = 0x80070005
	uiaHResultElementUnavailable = 0x80040201
	uiaHResultElementNotEnabled  = 0x80040200
	uiaHResultTimeout            = 0x80131505
	uiaRPCETimeout               = 0x8001011F
	uiaRPCEDisconnected          = 0x80010108
)

// comInitThread 在当前线程初始化 MTA；只由专用 UIA 工作线程调用一次。
func comInitThread() error {
	return ole.CoInitializeEx(0, ole.COINIT_MULTITHREADED)
}

func comUninitThread() {
	ole.CoUninitialize()
}

// UIA2Vtbl 只列出需要调用的槽位（IUnknown 后的索引与 SDK 头文件一致）。
type uiaAutomation2Vtbl struct {
	ole.IUnknownVtbl
	CompareElements                           uintptr // 3
	CompareRuntimeIds                         uintptr // 4
	GetRootElement                            uintptr // 5
	ElementFromHandle                         uintptr // 6
	ElementFromPoint                          uintptr // 7
	GetFocusedElement                         uintptr // 8
	GetRootElementBuildCache                  uintptr // 9
	ElementFromHandleBuildCache               uintptr // 10
	ElementFromPointBuildCache                uintptr // 11
	GetFocusedElementBuildCache               uintptr // 12
	CreateTreeWalker                          uintptr // 13
	Get_ControlViewWalker                     uintptr // 14
	Get_ContentViewWalker                     uintptr // 15
	Get_RawViewWalker                         uintptr // 16
	Get_RawViewCondition                      uintptr // 17
	Get_ControlViewCondition                  uintptr // 18
	Get_ContentViewCondition                  uintptr // 19
	CreateCacheRequest                        uintptr // 20
	CreateTrueCondition                       uintptr // 21
	CreateFalseCondition                      uintptr // 22
	CreatePropertyCondition                   uintptr // 23
	CreatePropertyConditionEx                 uintptr // 24
	CreateAndCondition                        uintptr // 25
	CreateAndConditionFromArray               uintptr // 26
	CreateAndConditionFromNativeArray         uintptr // 27
	CreateOrCondition                         uintptr // 28
	CreateOrConditionFromArray                uintptr // 29
	CreateOrConditionFromNativeArray          uintptr // 30
	CreateNotCondition                        uintptr // 31
	AddAutomationEventHandler                 uintptr // 32
	RemoveAutomationEventHandler              uintptr // 33
	AddPropertyChangedEventHandlerNativeArray uintptr // 34
	AddPropertyChangedEventHandler            uintptr // 35
	RemovePropertyChangedEventHandler         uintptr // 36
	AddStructureChangedEventHandler           uintptr // 37
	RemoveStructureChangedEventHandler        uintptr // 38
	AddFocusChangedEventHandler               uintptr // 39
	RemoveFocusChangedEventHandler            uintptr // 40
	RemoveAllEventHandlers                    uintptr // 41
	IntNativeArrayToSafeArray                 uintptr // 42
	IntSafeArrayToNativeArray                 uintptr // 43
	RectToVariant                             uintptr // 44
	VariantToRect                             uintptr // 45
	SafeArrayToRectNativeArray                uintptr // 46
	CreateProxyFactoryEntry                   uintptr // 47
	Get_ProxyFactoryMapping                   uintptr // 48
	GetPropertyProgrammaticName               uintptr // 49
	GetPatternProgrammaticName                uintptr // 50
	PollForPotentialSupportedPatterns         uintptr // 51
	PollForPotentialSupportedProperties       uintptr // 52
	CheckNotSupported                         uintptr // 53
	Get_ReservedNotSupportedValue             uintptr // 54
	Get_ReservedMixedAttributeValue           uintptr // 55
	ElementFromIAccessible                    uintptr // 56
	ElementFromIAccessibleBuildCache          uintptr // 57
	Get_AutoSetFocus                          uintptr // 58
	Put_AutoSetFocus                          uintptr // 59
	Get_ConnectionTimeout                     uintptr // 60
	Put_ConnectionTimeout                     uintptr // 61
	Get_TransactionTimeout                    uintptr // 62
	Put_TransactionTimeout                    uintptr // 63
}

type uiaAutomation2 struct{ ole.IUnknown }

func (a *uiaAutomation2) vtbl() *uiaAutomation2Vtbl {
	return (*uiaAutomation2Vtbl)(unsafe.Pointer(a.RawVTable))
}

// putAutoSetFocus 关闭 UIA 在动作后的自动聚焦：调用方不要求把目标窗口提到前台。
func (a *uiaAutomation2) putAutoSetFocus(on bool) error {
	v := uintptr(0)
	if on {
		v = ^uintptr(0) // VARIANT_TRUE = -1（VARIANT_BOOL 为 16 位有符号）
	}
	hr, _, _ := syscall.SyscallN(a.vtbl().Put_AutoSetFocus, uintptr(unsafe.Pointer(a)), v)
	return hrErr(hr)
}

func (a *uiaAutomation2) putConnectionTimeout(ms int32) error {
	hr, _, _ := syscall.SyscallN(a.vtbl().Put_ConnectionTimeout,
		uintptr(unsafe.Pointer(a)), uintptr(uint32(ms)))
	return hrErr(hr)
}

func (a *uiaAutomation2) putTransactionTimeout(ms int32) error {
	hr, _, _ := syscall.SyscallN(a.vtbl().Put_TransactionTimeout,
		uintptr(unsafe.Pointer(a)), uintptr(uint32(ms)))
	return hrErr(hr)
}

func (a *uiaAutomation2) elementFromHandleBuildCache(hwnd uintptr, cache *uiaCacheRequest) (*uiaElement, error) {
	var el *uiaElement
	hr, _, _ := syscall.SyscallN(a.vtbl().ElementFromHandleBuildCache,
		uintptr(unsafe.Pointer(a)), hwnd,
		uintptr(unsafe.Pointer(cache)), uintptr(unsafe.Pointer(&el)))
	if err := hrErr(hr); err != nil {
		return nil, err
	}
	if el == nil {
		return nil, errors.New("UI Automation returned no element for the window")
	}
	return el, nil
}

func (a *uiaAutomation2) createCacheRequest() (*uiaCacheRequest, error) {
	var c *uiaCacheRequest
	hr, _, _ := syscall.SyscallN(a.vtbl().CreateCacheRequest,
		uintptr(unsafe.Pointer(a)), uintptr(unsafe.Pointer(&c)))
	if err := hrErr(hr); err != nil {
		return nil, err
	}
	if c == nil {
		return nil, errors.New("UI Automation returned no cache request")
	}
	return c, nil
}

type uiaCacheRequestVtbl struct {
	ole.IUnknownVtbl
	AddProperty               uintptr
	AddPattern                uintptr
	Clone                     uintptr
	Get_TreeScope             uintptr
	Put_TreeScope             uintptr
	Get_TreeFilter            uintptr
	Put_TreeFilter            uintptr
	Get_AutomationElementMode uintptr
	Put_AutomationElementMode uintptr
}

type uiaCacheRequest struct{ ole.IUnknown }

func (c *uiaCacheRequest) vtbl() *uiaCacheRequestVtbl {
	return (*uiaCacheRequestVtbl)(unsafe.Pointer(c.RawVTable))
}

func (c *uiaCacheRequest) addProperty(id int32) error {
	hr, _, _ := syscall.SyscallN(c.vtbl().AddProperty,
		uintptr(unsafe.Pointer(c)), uintptr(uint32(id)))
	return hrErr(hr)
}

func (c *uiaCacheRequest) putTreeScope(scope int32) error {
	hr, _, _ := syscall.SyscallN(c.vtbl().Put_TreeScope,
		uintptr(unsafe.Pointer(c)), uintptr(uint32(scope)))
	return hrErr(hr)
}

func (c *uiaCacheRequest) putAutomationElementMode(mode int32) error {
	hr, _, _ := syscall.SyscallN(c.vtbl().Put_AutomationElementMode,
		uintptr(unsafe.Pointer(c)), uintptr(uint32(mode)))
	return hrErr(hr)
}

// uiaElementVtbl 的真实槽位顺序（与 go-element / uandersonricardo 的 ElementVtbl 交叉核对）。
type uiaElementVtblFull struct {
	ole.IUnknownVtbl
	SetFocus                        uintptr // 3
	GetRuntimeId                    uintptr // 4
	FindFirst                       uintptr // 5
	FindAll                         uintptr // 6
	FindFirstBuildCache             uintptr // 7
	FindAllBuildCache               uintptr // 8
	BuildUpdatedCache               uintptr // 9
	GetCurrentPropertyValue         uintptr // 10
	GetCurrentPropertyValueEx       uintptr // 11
	GetCachedPropertyValue          uintptr // 12
	GetCachedPropertyValueEx        uintptr // 13
	GetCurrentPatternAs             uintptr // 14
	GetCachedPatternAs              uintptr // 15
	GetCurrentPattern               uintptr // 16
	GetCachedPattern                uintptr // 17
	GetCachedParent                 uintptr // 18
	GetCachedChildren               uintptr // 19
	Get_CurrentProcessId            uintptr // 20
	Get_CurrentControlType          uintptr // 21
	Get_CurrentLocalizedControlType uintptr // 22
	Get_CurrentName                 uintptr // 23
	Get_CurrentAcceleratorKey       uintptr // 24
	Get_CurrentAccessKey            uintptr // 25
	Get_CurrentHasKeyboardFocus     uintptr // 26
	Get_CurrentIsKeyboardFocusable  uintptr // 27
	Get_CurrentIsEnabled            uintptr // 28
	Get_CurrentAutomationId         uintptr // 29
	Get_CurrentClassName            uintptr // 30
	Get_CurrentHelpText             uintptr // 31
	Get_CurrentCulture              uintptr // 32
	Get_CurrentIsControlElement     uintptr // 33
	Get_CurrentIsContentElement     uintptr // 34
	Get_CurrentIsPassword           uintptr // 35
	Get_CurrentNativeWindowHandle   uintptr // 36
	Get_CurrentItemType             uintptr // 37
	Get_CurrentIsOffscreen          uintptr // 38
	Get_CurrentOrientation          uintptr // 39
	Get_CurrentFrameworkId          uintptr // 40
	Get_CurrentIsRequiredForForm    uintptr // 41
	Get_CurrentItemStatus           uintptr // 42
	Get_CurrentBoundingRectangle    uintptr // 43
	Get_CurrentLabeledBy            uintptr // 44
	Get_CurrentAriaRole             uintptr // 45
	Get_CurrentAriaProperties       uintptr // 46
	Get_CurrentIsDataValidForForm   uintptr // 47
	Get_CurrentControllerFor        uintptr // 48
	Get_CurrentDescribedBy          uintptr // 49
	Get_CurrentFlowsTo              uintptr // 50
	Get_CurrentProviderDescription  uintptr // 51
	Get_CachedProcessId             uintptr // 52
	Get_CachedControlType           uintptr // 53
	Get_CachedLocalizedControlType  uintptr // 54
	Get_CachedName                  uintptr // 55
	Get_CachedAcceleratorKey        uintptr // 56
	Get_CachedAccessKey             uintptr // 57
	Get_CachedHasKeyboardFocus      uintptr // 58
	Get_CachedIsKeyboardFocusable   uintptr // 59
	Get_CachedIsEnabled             uintptr // 60
	Get_CachedAutomationId          uintptr // 61
	Get_CachedClassName             uintptr // 62
	Get_CachedHelpText              uintptr // 63
	Get_CachedCulture               uintptr // 64
	Get_CachedIsControlElement      uintptr // 65
	Get_CachedIsContentElement      uintptr // 66
	Get_CachedIsPassword            uintptr // 67
	Get_CachedNativeWindowHandle    uintptr // 68
	Get_CachedItemType              uintptr // 69
	Get_CachedIsOffscreen           uintptr // 70
	Get_CachedOrientation           uintptr // 71
	Get_CachedFrameworkId           uintptr // 72
	Get_CachedIsRequiredForForm     uintptr // 73
	Get_CachedItemStatus            uintptr // 74
	Get_CachedBoundingRectangle     uintptr // 75
	Get_CachedLabeledBy             uintptr // 76
	Get_CachedAriaRole              uintptr // 77
	Get_CachedAriaProperties        uintptr // 78
	Get_CachedIsDataValidForForm    uintptr // 79
	Get_CachedControllerFor         uintptr // 80
	Get_CachedDescribedBy           uintptr // 81
	Get_CachedFlowsTo               uintptr // 82
	Get_CachedProviderDescription   uintptr // 83
	GetClickablePoint               uintptr // 84
}

type uiaElement struct{ ole.IUnknown }

func (e *uiaElement) vtbl() *uiaElementVtblFull {
	return (*uiaElementVtblFull)(unsafe.Pointer(e.RawVTable))
}

func (e *uiaElement) release() {
	if e != nil {
		e.IUnknown.Release()
	}
}

// buildUpdatedCache 在同一元素引用上补齐新的缓存范围：项目只缓存元素本身时，读子节点前
// 先用 Children 范围的缓存请求把直接子节点一次性取回，减少跨进程往返。
func (e *uiaElement) buildUpdatedCache(cache *uiaCacheRequest) (*uiaElement, error) {
	var updated *uiaElement
	hr, _, _ := syscall.SyscallN(e.vtbl().BuildUpdatedCache,
		uintptr(unsafe.Pointer(e)), uintptr(unsafe.Pointer(cache)), uintptr(unsafe.Pointer(&updated)))
	if err := hrErr(hr); err != nil {
		return nil, err
	}
	if updated == nil {
		return nil, errors.New("UI Automation returned no updated element")
	}
	return updated, nil
}

// cachedChildren 返回随 Children 缓存一起取回的直接子节点（每次 GetElement 都带一次引用）。
func (e *uiaElement) cachedChildren() ([]*uiaElement, error) {
	var arr *uiaElementArray
	hr, _, _ := syscall.SyscallN(e.vtbl().GetCachedChildren,
		uintptr(unsafe.Pointer(e)), uintptr(unsafe.Pointer(&arr)))
	if err := hrErr(hr); err != nil {
		return nil, err
	}
	if arr == nil {
		return nil, nil
	}
	defer arr.release()
	n, err := arr.length()
	if err != nil {
		return nil, err
	}
	out := make([]*uiaElement, 0, n)
	for i := 0; i < n; i++ {
		child, err := arr.element(i)
		if err != nil {
			for _, c := range out {
				c.release()
			}
			return nil, err
		}
		out = append(out, child)
	}
	return out, nil
}

type uiaElementArrayVtbl struct {
	ole.IUnknownVtbl
	GetLength  uintptr
	GetElement uintptr
}

type uiaElementArray struct{ ole.IUnknown }

func (a *uiaElementArray) vtbl() *uiaElementArrayVtbl {
	return (*uiaElementArrayVtbl)(unsafe.Pointer(a.RawVTable))
}

func (a *uiaElementArray) release() {
	if a != nil {
		a.IUnknown.Release()
	}
}

func (a *uiaElementArray) length() (int, error) {
	var n int32
	hr, _, _ := syscall.SyscallN(a.vtbl().GetLength,
		uintptr(unsafe.Pointer(a)), uintptr(unsafe.Pointer(&n)))
	if err := hrErr(hr); err != nil {
		return 0, err
	}
	return int(n), nil
}

func (a *uiaElementArray) element(i int) (*uiaElement, error) {
	var el *uiaElement
	hr, _, _ := syscall.SyscallN(a.vtbl().GetElement,
		uintptr(unsafe.Pointer(a)), uintptr(i), uintptr(unsafe.Pointer(&el)))
	if err := hrErr(hr); err != nil {
		return nil, err
	}
	if el == nil {
		return nil, errors.New("UI Automation returned no child element")
	}
	return el, nil
}

func (e *uiaElement) currentString(id int32) (string, error) {
	v, err := e.currentProperty(id)
	if err != nil {
		return "", err
	}
	defer v.Clear()
	return variantString(&v), nil
}

func (e *uiaElement) currentBool(id int32) (bool, error) {
	v, err := e.currentProperty(id)
	if err != nil {
		return false, err
	}
	defer v.Clear()
	return variantBool(&v), nil
}

func (e *uiaElement) currentProperty(id int32) (ole.VARIANT, error) {
	var v ole.VARIANT
	hr, _, _ := syscall.SyscallN(e.vtbl().GetCurrentPropertyValue,
		uintptr(unsafe.Pointer(e)), uintptr(uint32(id)),
		uintptr(unsafe.Pointer(&v)))
	if err := hrErr(hr); err != nil {
		return v, err
	}
	return v, nil
}

func (e *uiaElement) cachedProperty(id int32) (ole.VARIANT, error) {
	var v ole.VARIANT
	hr, _, _ := syscall.SyscallN(e.vtbl().GetCachedPropertyValue,
		uintptr(unsafe.Pointer(e)), uintptr(uint32(id)),
		uintptr(unsafe.Pointer(&v)))
	if err := hrErr(hr); err != nil {
		return v, err
	}
	return v, nil
}

func (e *uiaElement) cachedString(id int32) (string, error) {
	v, err := e.cachedProperty(id)
	if err != nil {
		return "", err
	}
	defer v.Clear()
	return variantString(&v), nil
}

func (e *uiaElement) cachedInt(id int32) (int32, error) {
	v, err := e.cachedProperty(id)
	if err != nil {
		return 0, err
	}
	defer v.Clear()
	return variantInt(&v), nil
}

func (e *uiaElement) currentInvokePattern() (*uiaInvokePattern, error) {
	var p *uiaInvokePattern
	hr, _, _ := syscall.SyscallN(e.vtbl().GetCurrentPatternAs,
		uintptr(unsafe.Pointer(e)), uintptr(uint32(uiaInvokePatternID)),
		uintptr(unsafe.Pointer(iidInvokePattern)), uintptr(unsafe.Pointer(&p)))
	if err := hrErr(hr); err != nil {
		return nil, err
	}
	return p, nil
}

func (e *uiaElement) currentValuePattern() (*uiaValuePattern, error) {
	var p *uiaValuePattern
	hr, _, _ := syscall.SyscallN(e.vtbl().GetCurrentPatternAs,
		uintptr(unsafe.Pointer(e)), uintptr(uint32(uiaValuePatternID)),
		uintptr(unsafe.Pointer(iidValuePattern)), uintptr(unsafe.Pointer(&p)))
	if err := hrErr(hr); err != nil {
		return nil, err
	}
	return p, nil
}

type uiaInvokePatternVtbl struct {
	ole.IUnknownVtbl
	Invoke uintptr
}

type uiaInvokePattern struct{ ole.IUnknown }

func (p *uiaInvokePattern) vtbl() *uiaInvokePatternVtbl {
	return (*uiaInvokePatternVtbl)(unsafe.Pointer(p.RawVTable))
}

func (p *uiaInvokePattern) release() {
	if p != nil {
		p.IUnknown.Release()
	}
}

func (p *uiaInvokePattern) invoke() error {
	hr, _, _ := syscall.SyscallN(p.vtbl().Invoke, uintptr(unsafe.Pointer(p)))
	return hrErr(hr)
}

type uiaValuePatternVtbl struct {
	ole.IUnknownVtbl
	SetValue              uintptr
	Get_CurrentValue      uintptr
	Get_CurrentIsReadOnly uintptr
	Get_CachedValue       uintptr
	Get_CachedIsReadOnly  uintptr
}

type uiaValuePattern struct{ ole.IUnknown }

func (p *uiaValuePattern) vtbl() *uiaValuePatternVtbl {
	return (*uiaValuePatternVtbl)(unsafe.Pointer(p.RawVTable))
}

func (p *uiaValuePattern) release() {
	if p != nil {
		p.IUnknown.Release()
	}
}

func (p *uiaValuePattern) currentIsReadOnly() (bool, error) {
	var ro int32
	hr, _, _ := syscall.SyscallN(p.vtbl().Get_CurrentIsReadOnly,
		uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&ro)))
	if err := hrErr(hr); err != nil {
		return false, err
	}
	return ro != 0, nil
}

func (p *uiaValuePattern) setValue(s string) error {
	bstr := ole.SysAllocString(s)
	defer ole.SysFreeString(bstr)
	hr, _, _ := syscall.SyscallN(p.vtbl().SetValue,
		uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(bstr)))
	return hrErr(hr)
}

func hrErr(hr uintptr) error {
	if hr == 0 {
		return nil
	}
	return ole.NewError(hr)
}

// variantString 从已缓存属性值取字符串；UIA 对不存在/无值的属性可能给 VT_EMPTY。
func variantString(v *ole.VARIANT) string {
	if v == nil {
		return ""
	}
	switch x := v.Value().(type) {
	case nil:
		return ""
	case string:
		return x
	default:
		return fmt.Sprint(x)
	}
}

func variantInt(v *ole.VARIANT) int32 {
	if v == nil {
		return 0
	}
	switch x := v.Value().(type) {
	case int32:
		return x
	case int:
		return int32(x)
	case int64:
		return int32(x)
	case uint32:
		return int32(x)
	case uint16:
		return int32(x)
	case uint8:
		return int32(x)
	case float64:
		return int32(x)
	default:
		return 0
	}
}

func variantBool(v *ole.VARIANT) bool {
	if v == nil {
		return false
	}
	if b, ok := v.Value().(bool); ok {
		return b
	}
	return v.Val != 0
}

// comErrorCode 取 go-ole 错误里的 HRESULT；非 COM 错误返回 false。
func comErrorCode(err error) (uint32, bool) {
	var oe *ole.OleError
	if errors.As(err, &oe) {
		return uint32(oe.Code()), true
	}
	return 0, false
}

// newUIAClient 只在工作线程上调用：创建一次 CUIAutomation8 的 IUIAutomation2，
// 关闭自动聚焦（动作不把目标窗口提到前台），设置连接/事务超时与快照缓存请求。
func newUIAClient() (*uiaClient, error) {
	unk, err := ole.CreateInstance(clsidCUIAutomation8, iidIUIAutomation2)
	if err != nil {
		return nil, err
	}
	auto := (*uiaAutomation2)(unsafe.Pointer(unk))
	if err := auto.putAutoSetFocus(false); err != nil {
		auto.Release()
		return nil, err
	}
	if err := auto.putConnectionTimeout(uiaConnectionTimeoutMS); err != nil {
		auto.Release()
		return nil, err
	}
	if err := auto.putTransactionTimeout(uiaTransactionTimeoutMS); err != nil {
		auto.Release()
		return nil, err
	}
	cache, err := auto.createCacheRequest()
	if err != nil {
		auto.Release()
		return nil, err
	}
	if err := configureSnapshotCache(cache); err != nil {
		cache.Release()
		auto.Release()
		return nil, err
	}
	return &uiaClient{auto: auto, cache: cache}, nil
}

func configureSnapshotCache(cache *uiaCacheRequest) error {
	if err := cache.putTreeScope(uiaTreeScopeElementAndKids); err != nil {
		return err
	}
	if err := cache.putAutomationElementMode(uiaElementModeFull); err != nil {
		return err
	}
	for _, id := range []int32{
		uiaControlTypePropertyID,
		uiaNamePropertyID,
	} {
		if err := cache.addProperty(id); err != nil {
			return err
		}
	}
	return nil
}

// uiaClient 是工作线程私有的 UIA 对象集合；只在 worker 的回调里使用。
type uiaClient struct {
	auto  *uiaAutomation2
	cache *uiaCacheRequest
}
