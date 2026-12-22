package uigui

// 平台回调宿主（D111 修订②）：平台层只回传动作枚举，业务语义（命令注入、开窗、写
// config、帖转写）都留在这里。实现须线程安全——回调可能来自托盘线程/对话框 goroutine。

import "github.com/Tonyjh07/Aquarius/internal/adapter/uigui/platform"

// platHost 把平台回调桥到 UI（u 的方法本身已按跨线程规则实现：post 线程安全、
// 菜单项集只读原子槽/回调访问器）。
type platHost struct{ u *UI }

// MenuItems 按出处现组菜单项集（勾选态/权限档随时间变，故呈现前回调现取）。
func (h *platHost) MenuItems(kind platform.MenuKind) []platform.MenuItem {
	return h.u.menuItems(kind)
}

// MenuChosen 菜单项被选中 → 交回 uigui 分发（与键入同路径的语义在此）。
func (h *platHost) MenuChosen(kind platform.MenuKind, id uintptr) {
	h.u.menuChosen(kind, id)
}

// ToggleShow 托盘左键：显隐切换。
func (h *platHost) ToggleShow() { h.u.toggleWindow() }

// HotkeyPressed 全局快捷键：隐藏 → 呼出；可见 → 展开↔收起。
func (h *platHost) HotkeyPressed() { h.u.hotkeyToggle() }

// ToggleTopMost 置顶开关（含位置记忆写入磁盘）。
func (h *platHost) ToggleTopMost() { h.u.toggleTopMost() }

// Exit 菜单退出（中断进行中轮次 → EOF 收尾）。
func (h *platHost) Exit() { h.u.exitViaShell() }

// FilesPicked 文件选择框选中（可多选；空 = 取消）：投 attachMsg 进事件循环暂存。
func (h *platHost) FilesPicked(paths []string) {
	if len(paths) == 0 {
		return
	}
	h.u.post(attachMsg{paths: paths})
}

// SkillPathPicked 专用选择框结果（空 = 取消）：技能导入投专用通道，角色卡导入投角色
// 页自己的通道。不走主窗 post——设置窗是独立次窗 goroutine（§15.7：跨窗只经原子快照/
// 通道 + Invalidate）。
func (h *platHost) SkillPathPicked(kind platform.PickKind, path string) {
	if path == "" {
		return
	}
	if kind == platform.PickCharacterCard {
		h.u.pushCharPick(charPathPick{path: path})
		return
	}
	h.u.pushSkillPick(skillPathPick{kind: kind, path: path})
}

// FilePicked 通用文件框结果（空 = 取消，平台侧已滤掉）：投会话进出专用通道，由历史窗
// 帧首取走并投内核命令。filterIndex 原样带过去（-1 = 平台报不出档位）。
// 图片预览窗的「另存为」走自己的通道（D379）：那两个窗各自取自己那一路，不会互相吃掉。
func (h *platHost) FilePicked(purpose platform.FilePurpose, path string, filterIndex int) {
	if path == "" {
		return
	}
	if purpose == platform.PurposeImageSave {
		h.u.pushImagePick(path)
		return
	}
	h.u.pushFilePick(filePick{purpose: purpose, path: path, filterIndex: filterIndex})
}

// SystemThemeChanged 系统深浅变化（仅 system 档重解析）。
func (h *platHost) SystemThemeChanged() { h.u.post(sysThemeMsg{}) }

// HotkeySetting 当前快捷键配置（平台注册/改绑时现取；空 = 未配置）。
func (h *platHost) HotkeySetting() string {
	if v, ok := h.u.hotkeyCfg.Load().(string); ok {
		return v
	}
	return h.u.opts.Hotkey
}

// Notice 平台降级提示 → 转写区一条纯文本（用户可见的中文提示）。
func (h *platHost) Notice(msg string) {
	if msg == "" {
		return
	}
	h.u.post(sayMsg{text: msg})
}

// NotificationClicked 用户点击托盘气泡（D415）：呼出主窗并切回通知所属会话（经与会话
// 行点击同一条 /switch 命令通道，后台会话正在跑也能立即换焦点）；标记为空只呼出窗口。
// 从托盘线程回调，showMain 与 postCommand 都是跨线程安全的。
func (h *platHost) NotificationClicked(tag string) {
	h.u.showMain()
	if tag == "" {
		return
	}
	postCommand(h.u, uiCmdSwitch, tag)
}
