package uigui

// 工具与 MCP 管理页数据面（D143）：消费方定义接口与快照类型，装配根实现。
//
// 并发规则（同 §15.7）：快照经原子槽读取（次窗 goroutine 无锁读），动作**一律异步**
// ——`Host.Enable` 拨号上限 15s、信任/能力确认弹窗在主窗，次窗同步调必冻窗；动作在
// 旁路 goroutine 执行，结果经通道回灌，完成后 Invalidate 重绘（快照 Revision 已递增）。

import (
	"strconv"
	"strings"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

// toolActionResult 工具页异步动作结果（回灌状态行）。mcp 标记这条结果属于 MCP 区，
// 回灌到它自己的状态行——同一页两处动作，混进一条状态行会让人不知道是哪件事的结果。
type toolActionResult struct {
	status string
	err    error
	mcp    bool
}

// toolsAsync 工具页动作统一异步执行（D143）：do 在旁路 goroutine 运行，返回
// 完成文案与错误；结果经通道回灌，完成即 Invalidate 重绘。任何路径都不阻塞次窗。
func (u *UI) toolsAsync(f *settingsForm, do func() (string, error)) {
	u.settingsAsync(f, false, do)
}

// mcpAsync MCP 区动作异步执行：拨号最长十几秒，与工具页同一个通道与同一套不阻塞规则。
func (u *UI) mcpAsync(f *settingsForm, do func() (string, error)) {
	u.settingsAsync(f, true, do)
}

// settingsAsync 设置窗异步动作的公共实现（工具页与 MCP 区共用）。
func (u *UI) settingsAsync(f *settingsForm, mcp bool, do func() (string, error)) {
	f.toolWait++
	go func() {
		status, err := do()
		f.toolRes <- toolActionResult{status: status, err: err, mcp: mcp}
		if f.win != nil {
			f.win.Invalidate()
		}
	}()
}

// drainToolResults 取尽异步动作结果（帧内非阻塞）：回灌状态行（错误带文案）。
func (f *settingsForm) drainToolResults() {
	for {
		select {
		case r := <-f.toolRes:
			f.toolWait--
			status, failed := r.status, r.err != nil
			if r.err != nil {
				status = i18n.Tf("ui.common.failed", "err", r.err.Error())
			}
			if r.mcp {
				f.mcpStatus, f.mcpErr = status, failed
				continue
			}
			f.toolsStatus, f.toolsErr = status, failed
		default:
			return
		}
	}
}

// syncToolsSnapshot 工具页原子快照同步（Revision 变了才重建行与按钮；同历史窗规则）。
// 帧首调用一次（settingsFrame）；测试可直接调以铺好行表。
func (f *settingsForm) syncToolsSnapshot() {
	if f.tools == nil {
		return
	}
	cur := f.tools.Snapshot()
	if cur.Revision != f.toolsRev {
		f.toolsRev = cur.Revision
		f.toolsSnap = cur
	}
}

// dispatchToolAction 工具页按钮分发（key = 动作签名，见各构建处）。按钮只在
// 「工具与 MCP」页渲染；快照取上帧同步值（1 帧滞后可接受）。一律异步。
func (u *UI) dispatchToolAction(f *settingsForm, key string) {
	snap := f.toolsSnap
	switch {
	case strings.HasPrefix(key, "m:"): // MCP 声明管理（新增 / 编辑保存 / 删除 / 测试连接）
		u.dispatchMCPAction(f, key)
	case strings.HasPrefix(key, "d:"):
		// 目录级放宽的撤销（D282）：key = "d:<工具>:<目录>"。目录里带冒号（盘符后面那个），
		// 所以只按**首个**冒号切工具名——同插件那一段的理由。
		rest := strings.TrimPrefix(key, "d:")
		if i := strings.Index(rest, ":"); i > 0 {
			tool, dir := rest[:i], rest[i+1:]
			u.toolsAsync(f, func() (string, error) {
				if err := f.tools.RevokeDirPolicy(tool, dir); err != nil {
					return "", err
				}
				return i18n.T("ui.settings.tool.dir_revoked"), nil
			})
		}
	case strings.HasPrefix(key, "b:"): // 内置工具启停
		name := strings.TrimPrefix(key, "b:")
		for _, b := range snap.Builtins {
			if b.Name == name {
				enabled := b.Enabled
				u.toolsAsync(f, func() (string, error) {
					if err := f.tools.SetBuiltinEnabled(name, !enabled); err != nil {
						return "", err
					}
					return i18n.T("ui.settings.tool.builtin_updated"), nil
				})
				return
			}
		}
	case strings.HasPrefix(key, "p:"):
		// key = "p:<name>:<action>"；action 可为 "toggle"/"logs"/"trust"/"cap:<能力>"。
		// 按**首个 ':'** 切出 name 与整段 action——能力名里的 ':' 不能当分隔符（曾致 cap 按钮失效）。
		rest := strings.TrimPrefix(key, "p:")
		i := strings.Index(rest, ":")
		if i < 0 {
			return
		}
		name, act := rest[:i], rest[i+1:]
		switch act {
		case "toggle":
			target := true
			for _, p := range snap.Plugins {
				if p.Name == name {
					target = !p.Enabled
				}
			}
			u.toolsAsync(f, func() (string, error) {
				if err := f.tools.SetPluginEnabled(name, target); err != nil {
					return "", err
				}
				return i18n.T("ui.settings.tool.plugin_updated"), nil
			})
		case "logs":
			u.toolsAsync(f, func() (string, error) { return f.tools.Logs(name) })
		case "trust":
			u.toolsAsync(f, func() (string, error) {
				if err := f.tools.RevokeTrust(name); err != nil {
					return "", err
				}
				return i18n.T("ui.settings.tool.trust_revoked"), nil
			})
		case "retrust":
			if f.mcp == nil {
				return
			}
			u.toolsAsync(f, func() (string, error) {
				if err := f.mcp.Retrust(name); err != nil {
					return "", err
				}
				return i18n.Tf("ui.settings.tool.retrusted", "name", name), nil
			})
		default: // "cap:<cap>"：已授权 = 撤销；未授权 = 手动预授权
			if !strings.HasPrefix(act, "cap:") {
				return
			}
			capName := strings.TrimPrefix(act, "cap:")
			granted := false
			for _, p := range snap.Plugins {
				if p.Name == name {
					for _, g := range p.Granted {
						if g == capName {
							granted = true
						}
					}
				}
			}
			if granted {
				u.toolsAsync(f, func() (string, error) {
					if err := f.tools.RevokeGrant(name, capName); err != nil {
						return "", err
					}
					return i18n.T("ui.settings.tool.cap_revoked"), nil
				})
			} else {
				u.toolsAsync(f, func() (string, error) {
					if err := f.tools.GrantCap(name, capName); err != nil {
						return "", err
					}
					return i18n.T("ui.settings.tool.cap_granted"), nil
				})
			}
		}
	}
}

// toolActionButton 工具页动作按钮（get-or-create 按 key 缓存；文案按帧给定）。
func (f *settingsForm) toolActionButton(gtx layout.Context, th *material.Theme, key, label string) layout.Dimensions {
	btn := f.toolBtns[key]
	if btn == nil {
		btn = new(widget.Clickable)
		f.toolBtns[key] = btn
	}
	return material.Button(th, btn, label).Layout(gtx)
}

// builtinToolRow 内置工具行：中文词表 + 工具名 + 后果提示 + 放行档位 + 启停按钮。
func (f *settingsForm) builtinToolRow(gtx layout.Context, th *material.Theme, b BuiltinToolState) layout.Dimensions {
	hint := ""
	switch b.Name {
	case "think":
		hint = i18n.T("ui.settings.tool.hint.think")
	case "context_compact":
		// 档位为「不处理」时这个工具在模型面被摘掉（app 的 dropCompactTool）：开关
		// 仍写着「启用」，页面得说清它此刻并没有交给模型，否则用户以为拨了没反应。
		hint = i18n.T("ui.settings.tool.hint.compact")
		if contextModeNorm(f.snap.ContextMode) == "none" {
			hint = i18n.T("ui.settings.tool.hint.compact_off")
		}
	}
	action := i18n.T("ui.common.disable")
	if !b.Enabled {
		action = i18n.T("ui.common.enable")
	}
	values, labels := policySegments(b.Policy)
	sel := policyIndex(values, b.Policy)
	// 确认态里把「允许」画成选中：用户点的是「允许」，写进密钥库要等用户点确认。
	if f.polConfirm == b.Name {
		sel = policyIndex(values, "allow")
	}
	pp := paperOf()
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								l := material.Body1(th, b.Label)
								if b.Exec && sel == policyIndex(values, "allow") {
									l.Color = pp.danger
								}
								return l.Layout(gtx)
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								l := material.Body2(th, b.Name)
								l.Color = tok().textDim
								return layout.Inset{Left: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									return l.Layout(gtx)
								})
							}),
						)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if hint == "" {
							return layout.Dimensions{}
						}
						l := material.Body2(th, hint)
						l.Color = tok().textMuted
						return l.Layout(gtx)
					}),
				)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return f.polSegFor(b.Name).layout(gtx, th, labels, sel)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return f.toolActionButton(gtx, th, "b:"+b.Name, action)
		}),
	)
}

// pluginStatusLabel plugin.Status → 展示名（工具页；未知原样露出状态串）。
// **必须是函数**：语言在 main 里才定，包级 map 存下的会永远是本机 locale 那套。
func pluginStatusLabel(status string) string {
	switch status {
	case "disabled":
		return i18n.T("ui.common.disable")
	case "ready":
		return i18n.T("ui.settings.tool.status.ready")
	case "connecting":
		return i18n.T("ui.settings.tool.status.connecting")
	case "failed":
		return i18n.T("ui.settings.tool.status.failed")
	case "restarting":
		return i18n.T("ui.settings.tool.status.restarting")
	case "revoked":
		return i18n.T("ui.settings.tool.status.revoked")
	case "crashed":
		return i18n.T("ui.settings.tool.status.crashed")
	}
	return status
}

// pluginToolRow 插件行：名称/状态/来源传输/能力授权/动作按钮（启停、日志、信任两个方向、
// 逐能力撤销或预授权）。行体拆成四块：头、元信息与能力、按钮、逐能力——整段塞进一个函数
// 会越过行数闸门，也让「哪一行在说什么」更难改。
func (f *settingsForm) pluginToolRow(gtx layout.Context, th *material.Theme, p PluginToolState) layout.Dimensions {
	action := i18n.T("ui.common.disable")
	if !p.Enabled {
		action = i18n.T("ui.common.enable")
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return f.pluginHeadRow(gtx, th, p)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return f.pluginMetaRow(gtx, th, p)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return f.pluginButtonsRow(gtx, th, p, action)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return f.pluginCapRow(gtx, th, p)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if p.LastErr == "" {
				return layout.Dimensions{}
			}
			l := material.Body2(th, p.LastErr)
			l.Color = tok().textError
			return l.Layout(gtx)
		}),
	)
}

// pluginHeadRow 名称 + 状态徽标。
func (f *settingsForm) pluginHeadRow(gtx layout.Context, th *material.Theme, p PluginToolState) layout.Dimensions {
	return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return material.Body1(th, p.Name).Layout(gtx)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			l := material.Body2(th, "["+pluginStatusLabel(p.Status)+"]")
			l.Color = tok().textDim
			return layout.Inset{Left: unit.Dp(6)}.Layout(gtx, l.Layout)
		}),
	)
}

// pluginMetaRow 来源 / 传输 / 重启与调用计数，以及能力授权一览。
func (f *settingsForm) pluginMetaRow(gtx layout.Context, th *material.Theme, p PluginToolState) layout.Dimensions {
	source := i18n.T("ui.settings.tool.source.plugins")
	if p.Source == "config" {
		source = "config"
	}
	meta := i18n.Tf("ui.settings.tool.meta", "source", source, "transport", orDashCN(p.Transport))
	if p.Restarts > 0 {
		meta += i18n.Tf("ui.settings.tool.meta.restarts", "n", strconv.Itoa(p.Restarts))
	}
	if p.Calls > 0 {
		meta += i18n.Tf("ui.settings.tool.meta.calls", "n", strconv.Itoa(p.Calls))
		if p.Errors > 0 {
			meta += i18n.Tf("ui.settings.tool.meta.errors", "n", strconv.Itoa(p.Errors))
		}
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			l := material.Body2(th, meta)
			l.Color = tok().textMuted
			return l.Layout(gtx)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if len(p.Capabilities) == 0 {
				return layout.Dimensions{}
			}
			var caps []string
			for _, c := range p.Capabilities {
				mark := i18n.T("ui.settings.tool.cap.ungranted")
				for _, g := range p.Granted {
					if g == c {
						mark = i18n.T("ui.settings.tool.cap.granted")
					}
				}
				caps = append(caps, c+"("+mark+")")
			}
			l := material.Body2(th, i18n.Tf("ui.settings.tool.caps_prefix", "list", strings.Join(caps, ", ")))
			l.Color = tok().textMuted
			return l.Layout(gtx)
		}),
	)
}

// pluginButtonsRow 启停 / 日志 / 信任（撤销或重新确认）。config 来源不过信任门，所以
// 那一格只有 plugins 目录来源才有；撤销之后给一条回头路，不必重启等它再问一次。
func (f *settingsForm) pluginButtonsRow(gtx layout.Context, th *material.Theme, p PluginToolState, action string) layout.Dimensions {
	pad := func(w layout.Widget) layout.Dimensions {
		return layout.Inset{Right: unit.Dp(6)}.Layout(gtx, w)
	}
	return layout.Flex{Axis: layout.Horizontal, Spacing: layout.SpaceStart}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return pad(func(gtx layout.Context) layout.Dimensions {
				return f.toolActionButton(gtx, th, "p:"+p.Name+":toggle", action)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return pad(func(gtx layout.Context) layout.Dimensions {
				return f.toolActionButton(gtx, th, "p:"+p.Name+":logs", i18n.T("ui.settings.tool.logs"))
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if p.Source != "plugins" {
				return layout.Dimensions{}
			}
			if p.Trusted {
				return f.toolActionButton(gtx, th, "p:"+p.Name+":trust", i18n.T("ui.settings.tool.revoke_trust"))
			}
			if f.mcp == nil {
				return layout.Dimensions{}
			}
			return f.toolActionButton(gtx, th, "p:"+p.Name+":retrust", i18n.T("ui.settings.tool.retrust"))
		}),
	)
}

// pluginCapRow 逐能力的授权 / 撤销按钮（能力在会话 spawn 时注入，撤销只能停用重连）。
func (f *settingsForm) pluginCapRow(gtx layout.Context, th *material.Theme, p PluginToolState) layout.Dimensions {
	if len(p.Capabilities) == 0 {
		return layout.Dimensions{}
	}
	children := make([]layout.FlexChild, 0, len(p.Capabilities))
	for _, c := range p.Capabilities {
		capName := c
		granted := false
		for _, g := range p.Granted {
			if g == capName {
				granted = true
			}
		}
		label := i18n.Tf("ui.settings.tool.grant_prefix", "cap", capName)
		if granted {
			label = i18n.Tf("ui.settings.tool.revoke_prefix", "cap", capName)
		}
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return f.toolActionButton(gtx, th, "p:"+p.Name+":cap:"+capName, label)
			})
		}))
	}
	return layout.Flex{Axis: layout.Horizontal}.Layout(gtx, children...)
}

// orDashCN 空值显示为 "-"。
func orDashCN(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
