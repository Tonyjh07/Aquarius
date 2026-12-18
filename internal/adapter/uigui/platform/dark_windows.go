//go:build windows

package platform

import (
	"syscall"
	"unsafe"
)

var advapi32 = syscall.NewLazyDLL("advapi32.dll")

var (
	procRegOpenKeyExW         = advapi32.NewProc("RegOpenKeyExW")
	procRegQueryValueExW      = advapi32.NewProc("RegQueryValueExW")
	procRegCloseKey           = advapi32.NewProc("RegCloseKey")
	procSystemParametersInfoW = user32.NewProc("SystemParametersInfoW")
)

// 系统深浅检测相关常量（Win32 头文件取值）。
const (
	hkeyCurrentUser = 0x80000001 // HKEY_CURRENT_USER（预定义句柄，与 x/sys 同一套规则零扩展）
	keyRead         = 0x20019    // KEY_READ
	regDWORD        = 4          // REG_DWORD
	personalizePath = `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`
	appsUseLight    = "AppsUseLightTheme" // 0 = 深色应用主题，1 = 浅色

	spiGetClientAreaAnimation = 0x1042 // SystemParametersInfoW：客户端区域动画开关（0 = 减少动效）
)

// ReduceMotion 系统是否要求减少动效（Windows「设置 → 辅助功能 → 视觉效果 → 动画效果」关）。
// 查询失败按 false 回落，不误停呼吸动画；变动随 WM_SETTINGCHANGE 广播触发重查。
func (p *Plat) ReduceMotion() bool {
	var on uint32
	r, _, _ := procSystemParametersInfoW.Call(spiGetClientAreaAnimation, 0,
		uintptr(unsafe.Pointer(&on)), 0)
	if r == 0 {
		return false
	}
	return on == 0
}

// DarkMode 系统深浅检测（§15.4/D61：Win32 注册表 `AppsUseLightTheme`，键缺失/读取失败
// = 浅色保守回落）。查询类调用可跨线程直调（§15.6 铁律 1 不限）；运行中变化经主窗
// WM_SETTINGCHANGE 广播（见 shell_windows.go 的窗口过程）触发 Host.SystemThemeChanged。
func (p *Plat) DarkMode() bool {
	key, err := syscall.UTF16PtrFromString(personalizePath)
	if err != nil {
		return false
	}
	name, err := syscall.UTF16PtrFromString(appsUseLight)
	if err != nil {
		return false
	}
	var hkey uintptr
	r, _, _ := procRegOpenKeyExW.Call(hkeyCurrentUser,
		uintptr(unsafe.Pointer(key)), 0, keyRead,
		uintptr(unsafe.Pointer(&hkey)))
	if r != 0 || hkey == 0 {
		return false
	}
	defer procRegCloseKey.Call(hkey)
	var val, typ, size uint32
	q, _, _ := procRegQueryValueExW.Call(hkey,
		uintptr(unsafe.Pointer(name)), 0,
		uintptr(unsafe.Pointer(&typ)), uintptr(unsafe.Pointer(&val)),
		uintptr(unsafe.Pointer(&size)))
	if q != 0 || typ != regDWORD || size < 4 {
		return false
	}
	return val == 0
}

// SystemFontCandidates 系统中文字体候选路径（§15.6 spike 实证：msyh.ttc → opentype）。
// 平台无关的解析/回落（gofont）留在 uigui 侧：本方法只给路径。
//
// 顺序语义 = **默认家族优先级**：调用方取首个能解析的候选，其余只在首选缺失时轮到
// （D147）。所以 msyhbd.ttc 排第二**不是**「粗体面来源」——粗体由 Gio 的系统字体扫描
// 补齐；此处保留 msyhbd.ttc 是为雅黑常规缺失时仍有可用的中文字面。
func (p *Plat) SystemFontCandidates() []string {
	return []string{
		`C:\Windows\Fonts\msyh.ttc`,
		`C:\Windows\Fonts\msyhbd.ttc`,
		`C:\Windows\Fonts\simhei.ttf`,
		`C:\Windows\Fonts\simsun.ttc`,
	}
}

// SymbolFontCandidates 几何符号回退面：雅黑、黑体、宋体与 Segoe UI 都不含 ▸（U+25B8）
// 与 ▾（U+25BE），折叠指示会渲染成方框。Segoe UI Symbol 有这两个字形，排在集合末尾
// 只补缺字，不抢正常文字。
func (p *Plat) SymbolFontCandidates() []string {
	return []string{
		`C:\Windows\Fonts\seguisym.ttf`,
	}
}
