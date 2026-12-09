package uigui

// MCP server 声明管理（v1.2.0）：在设置窗里增删改一条 MCP server、测一次连通。
//
// 在这一页之前，加一个 server 只能手写 config 的 mcpServers 再重启，配错（命令写错、
// 端点不通）要等到第一次调到工具才以报错形式出现。这里补的是这条路：表单 → 写盘 →
// 宿主登记 → 立即连上，工具面由宿主的刷新回调跟上，不需要重启。
//
// 两种来源的区别决定了能做什么：config 来源（用户在这里加的、或自己写进配置的）可编辑
// 可删；plugins 目录来源由磁盘上的 plugin.json 定义，界面只读——改它要么改文件，要么
// 删目录，界面插一脚只会让两处说法不一致。

import (
	"sort"
	"strings"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/Tonyjh07/Aquarius/internal/i18n"
)

// MCPAdmin MCP server 声明的管理面（装配根实现；线程安全——设置窗 goroutine 调用）。
type MCPAdmin interface {
	// Add 新增一条 config 声明：写盘 → 宿主登记 → 立即连接。
	Add(d ServerDraft) error
	// Update 改一条 config 来源的声明并重连（描述变了就重连，不比对差量）。
	Update(name string, d ServerDraft) error
	// Remove 删一条 config 来源的声明并断开，状态一并从 config 里清掉。
	Remove(name string) error
	// Probe 用草稿测一次连通（不保存、不登记）。**会真的起进程**：调用方必须走旁路
	// goroutine，不能占界面循环。
	Probe(d ServerDraft) (ServerProbe, error)
	// Retrust 重新过一次信任门（撤销信任之后的回头路）。只对 plugins 目录来源有意义：
	// config 来源不过信任门。
	Retrust(name string) error
}

// ServerDraft 界面交上来的一条声明（尚未保存）：字段与 config `mcpServers.<name>` 一致。
type ServerDraft struct {
	Name         string
	Transport    string // "stdio" | "streamable-http"
	Command      string
	Args         []string
	Env          map[string]string // 值可写 secret:<环境变量名>，界面只当文本存
	URL          string
	Headers      map[string]string
	Risk         string   // ""（= safe）| "safe" | "confirm"
	Capabilities []string // 需要的能力声明（首次启用逐项确认）
	// Launch 只给新增区用：stdio 的**整行命令**（含参数，含空白的参数加双引号）。
	// 非空 = 由装配根按配置同一套规则拆成 Command/Args——拆引号的规则只在那里有一份；
	// 编辑已有的 server 时填 Command 与 Args，不填这一项。
	Launch string
}

// ServerProbe 一次连通测试的回执。
type ServerProbe struct {
	Tools   []string // tools/list 的工具名（服务端给序）
	Prompts int      // prompts/list 条数
}

// mcpForm 一条 server 的编辑档（按名字 get-or-create；展开时从快照预填）。
type mcpForm struct {
	transport selectField
	command   widget.Editor
	args      widget.Editor // 一行一个参数
	env       widget.Editor // 一行一个 KEY=VALUE
	url       widget.Editor
	headers   widget.Editor // 一行一个 KEY=VALUE
	risk      selectField
	caps      widget.Editor // 逗号分隔
}

// 传输方式与风险档的展示名（值是 config 里的键，展示随语言走）。
func mcpTransportField() selectField {
	return selectField{
		values:   []string{"stdio", "streamable-http"},
		displays: []string{i18n.T("ui.page.mcp.transport.stdio"), i18n.T("ui.page.mcp.transport.http")},
	}
}

func mcpRiskField() selectField {
	return selectField{
		values:   []string{"safe", "confirm"},
		displays: []string{i18n.T("ui.page.mcp.risk.safe"), i18n.T("ui.page.mcp.risk.confirm")},
	}
}

// mcpFormFor 取一条的编辑档；首次打开时从快照预填（之后的编辑不被快照覆盖——用户正
// 在改的东西不该被后台刷新吃掉）。
func (f *settingsForm) mcpFormFor(name string) *mcpForm {
	if f.mcpForms == nil {
		f.mcpForms = map[string]*mcpForm{}
	}
	if fm := f.mcpForms[name]; fm != nil {
		return fm
	}
	fm := &mcpForm{transport: mcpTransportField(), risk: mcpRiskField()}
	for _, p := range f.toolsSnap.Plugins {
		if p.Name != name {
			continue
		}
		fm.transport.setValue(p.Transport)
		fm.risk.setValue(p.Risk)
		fm.command.SetText(p.Command)
		fm.args.SetText(strings.Join(p.Args, "\n"))
		fm.env.SetText(mapLines(p.Env))
		fm.url.SetText(p.URL)
		fm.headers.SetText(mapLines(p.Headers))
		fm.caps.SetText(strings.Join(p.Capabilities, ", "))
	}
	f.mcpForms[name] = fm
	return fm
}

// draft 编辑档 → 一条草稿（保存与测试连接共用：测的就是没保存的那份）。
func (fm *mcpForm) draft(name string) ServerDraft {
	return ServerDraft{
		Name:         name,
		Transport:    fm.transport.value(),
		Command:      strings.TrimSpace(fm.command.Text()),
		Args:         splitLines(fm.args.Text()),
		Env:          parseLines(fm.env.Text()),
		URL:          strings.TrimSpace(fm.url.Text()),
		Headers:      parseLines(fm.headers.Text()),
		Risk:         fm.risk.value(),
		Capabilities: splitList(fm.caps.Text()),
	}
}

// mapLines 环境变量 / 请求头 → 多行文本（按行排序，输出稳定）。
func mapLines(m map[string]string) string {
	if len(m) == 0 {
		return ""
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		b.WriteString(k)
		b.WriteString("=")
		b.WriteString(m[k])
		b.WriteString("\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// mcpRow 本页 MCP 行组的渲染（toolsPage.Body 兜底前调用）。
func (f *settingsForm) mcpRow(gtx layout.Context, th *material.Theme, r rowDesc) (layout.Dimensions, bool) {
	switch r.kind {
	case rowMCPTools:
		if r.field < 0 || r.field >= len(f.toolsSnap.Plugins) {
			return layout.Dimensions{}, true
		}
		return f.mcpToolsRow(gtx, th, f.toolsSnap.Plugins[r.field]), true
	case rowMCPConfirm:
		return f.mcpConfirmRow(gtx, th, r.name), true
	case rowMCPTransport:
		fm := f.mcpFormFor(r.name)
		return f.fieldRow(gtx, th, i18n.T("ui.page.mcp.transport_label"), func(gtx layout.Context) layout.Dimensions {
			return selectBtn(th, &fm.transport)(gtx)
		}), true
	case rowMCPCommand:
		fm := f.mcpFormFor(r.name)
		return f.fieldRow(gtx, th, i18n.T("ui.page.mcp.command_label"),
			editorBox(th, &fm.command, i18n.T("ui.page.mcp.command_hint"))), true
	case rowMCPArgs:
		fm := f.mcpFormFor(r.name)
		return f.mcpFieldRow(gtx, th, i18n.T("ui.page.mcp.args_label"),
			&fm.args, i18n.T("ui.page.mcp.args_hint")), true
	case rowMCPEnv:
		fm := f.mcpFormFor(r.name)
		return f.mcpFieldRow(gtx, th, i18n.T("ui.page.mcp.env_label"),
			&fm.env, i18n.T("ui.page.mcp.env_hint")), true
	case rowMCPURL:
		fm := f.mcpFormFor(r.name)
		return f.fieldRow(gtx, th, i18n.T("ui.page.mcp.url_label"),
			editorBox(th, &fm.url, i18n.T("ui.page.mcp.url_hint"))), true
	case rowMCPHeaders:
		fm := f.mcpFormFor(r.name)
		return f.mcpFieldRow(gtx, th, i18n.T("ui.page.mcp.headers_label"),
			&fm.headers, i18n.T("ui.page.mcp.headers_hint")), true
	case rowMCPRisk:
		fm := f.mcpFormFor(r.name)
		return f.fieldRow(gtx, th, i18n.T("ui.page.mcp.risk_label"), func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(selectBtn(th, &fm.risk)),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Left: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						l := material.Body2(th, i18n.T("ui.page.mcp.risk_hint"))
						l.Color = paperOf().text3
						return l.Layout(gtx)
					})
				}),
			)
		}), true
	case rowMCPCaps:
		fm := f.mcpFormFor(r.name)
		return f.fieldRow(gtx, th, i18n.T("ui.page.mcp.caps_label"),
			editorBox(th, &fm.caps, i18n.T("ui.page.mcp.caps_hint"))), true
	case rowMCPSave:
		if r.field < 0 || r.field >= len(f.toolsSnap.Plugins) {
			return layout.Dimensions{}, true
		}
		name := f.toolsSnap.Plugins[r.field].Name
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return f.toolActionButton(gtx, th, "m:"+name+":save", i18n.T("ui.page.mcp.save"))
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return f.toolActionButton(gtx, th, "m:"+name+":probe", i18n.T("ui.page.mcp.probe"))
				})
			}),
		), true
	case rowMCPAdd:
		return f.mcpAddRow(gtx, th), true
	case rowMCPStatus:
		l := material.Body2(th, f.mcpStatus)
		if f.mcpErr {
			l.Color = paperOf().danger
		} else {
			l.Color = paperOf().text3
		}
		return l.Layout(gtx), true
	}
	return layout.Dimensions{}, false
}

// mcpFieldRow 多行档的标签 + 编辑框（参数 / 环境变量 / 请求头）。
func (f *settingsForm) mcpFieldRow(gtx layout.Context, th *material.Theme, label string, ed *widget.Editor, hint string) layout.Dimensions {
	return f.fieldRow(gtx, th, label, editorBoxH(th, ed, hint, delegateMultilineH))
}

// mcpToolsRow 一条 server 的动作行：编辑/收起、测试连接、删除（只有 config 来源有这一行）。
func (f *settingsForm) mcpToolsRow(gtx layout.Context, th *material.Theme, p PluginToolState) layout.Dimensions {
	edit := i18n.T("ui.page.mcp.edit")
	if f.mcpOpen == p.Name {
		edit = i18n.T("ui.page.mcp.collapse")
	}
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return f.toolActionButton(gtx, th, "m:"+p.Name+":edit", edit)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return f.toolActionButton(gtx, th, "m:"+p.Name+":probe", i18n.T("ui.page.mcp.probe"))
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return f.toolActionButton(gtx, th, "m:"+p.Name+":del", i18n.T("ui.page.mcp.remove"))
			})
		}),
	)
}

// mcpConfirmRow 删除一条声明的行内二次确认：删掉的是 config 里的声明，工具会立即从
// 模型面上消失，重启后也不会回来。
func (f *settingsForm) mcpConfirmRow(gtx layout.Context, th *material.Theme, name string) layout.Dimensions {
	pp := paperOf()
	return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				l := material.Body2(th, i18n.Tf("ui.page.mcp.confirm_remove", "name", name))
				l.Color = pp.danger
				return l.Layout(gtx)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, layout.Spacer{}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return f.toolActionButton(gtx, th, "m:"+name+":delyes", i18n.T("ui.page.policy.confirm_ok"))
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return f.toolActionButton(gtx, th, "m:"+name+":delno", i18n.T("ui.page.policy.confirm_cancel"))
							})
						}),
					)
				})
			}),
		)
	})
}

// mcpAddRow 新增区：名字 + 传输方式 + 启动命令（或端点地址）+ 「添加」。
//
// 只给这三个字段：最常错的是名字重名与命令写错，其余字段（参数 / env / header / 风险）
// 添加后在展开区里改——新增时把九个字段一次摊开，等于让用户先读完一份说明书。
func (f *settingsForm) mcpAddRow(gtx layout.Context, th *material.Theme) layout.Dimensions {
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return f.fieldRow(gtx, th, i18n.T("ui.page.mcp.name_label"),
						editorBox(th, &f.mcpAddN, i18n.T("ui.page.mcp.name_hint")))
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Left: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return selectBtn(th, &f.mcpAddT)(gtx)
					})
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Left: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return f.toolActionButton(gtx, th, "m::add", i18n.T("ui.page.mcp.add"))
					})
				}),
			)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return f.fieldRow(gtx, th, i18n.T("ui.page.mcp.launch_label"),
					editorBox(th, &f.mcpAddC, i18n.T("ui.page.mcp.launch_hint")))
			})
		}),
	)
}
