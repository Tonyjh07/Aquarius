package uigui

// settings_page_tools.go 「工具与 MCP」页（D162 页面注册表；数据面与动作见
// settings_tools.go，D143）：内置工具启停 + 每行放行档位（D280/D282）+ 插件管理 +
// 外部代理整来源的放行档位。行数随快照变化，状态行由动作结果回灌。

import (
	"strings"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/perm"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// toolsPage 工具与 MCP 页模块。
type toolsPage struct{}

func (toolsPage) Key() string { return "tools" }

func (toolsPage) Rows(f *settingsForm) []rowDesc {
	rows := []rowDesc{}
	if f.tools == nil {
		return append(rows, rowDesc{kind: rowToolsEmpty, text: i18n.T("ui.common.unwired")})
	}
	// 页顶：呈现模式（tools.mode，实验性；保存后重启生效）。
	rows = append(rows, sec(i18n.T("ui.page.tools.section_mode")), rowDesc{kind: rowToolsMode})
	rows = append(rows, sec(i18n.T("ui.page.tools.section.computer")), rowDesc{kind: rowComputerOn})
	rows = append(rows, sec(i18n.T("ui.page.tools.section_builtin")), rowDesc{kind: rowToolsNote})
	// 内置工具按类折叠（v1.0.0）：清单三十余条逐行平铺把页面拖得过长——按类分组，
	// 组头带成员数，展开才铺成员行；执行类确认行跟随成员行。
	for _, g := range builtinGroups(f.toolsSnap.Builtins) {
		rows = append(rows, rowDesc{kind: rowBuiltinGroup, name: g.key,
			text: i18n.Tf("ui.page.tools.group_fmt", "label", i18n.T(g.labelKey), "n", len(g.idxs))})
		if !f.toolsFold[g.key] && !f.searchAll {
			continue // 缺省收起；toolsFold[g.key] = true 才铺成员
		}
		for _, idx := range g.idxs {
			rows = append(rows, rowDesc{kind: rowBuiltin, field: idx})
			if f.polConfirm == f.toolsSnap.Builtins[idx].Name {
				rows = append(rows, rowDesc{kind: rowToolsConfirm, field: idx})
			}
		}
	}
	rows = append(rows, sec(i18n.T("ui.page.tools.section_defer")),
		rowDesc{kind: rowDeferNote}, rowDesc{kind: rowDeferUnfold})
	// 工具目录（tools.ptc）：预算与恒列名单，两档呈现模式共用这一份目录。放在折叠
	// 规则之后——两者说的是同一件事（哪些工具占上下文），挨着才好一起调。
	rows = append(rows, sec(i18n.T("ui.page.tools.section_catalog")),
		rowDesc{kind: rowCatalogTokens}, rowDesc{kind: rowPinnedTools})
	rows = append(rows, sec(i18n.T("ui.page.tools.section_mcp")))
	for i := range f.toolsSnap.Plugins {
		rows = append(rows, rowDesc{kind: rowPlugin, field: i})
		p := f.toolsSnap.Plugins[i]
		if !p.Editable {
			continue // plugins 目录来源由磁盘文件定义，界面只读
		}
		rows = append(rows, rowDesc{kind: rowMCPTools, field: i})
		if f.mcpConfirm == p.Name {
			rows = append(rows, rowDesc{kind: rowMCPConfirm, name: p.Name})
		}
		if f.mcpOpen != p.Name && !f.searchAll {
			continue // 收起态只剩动作行；索引趟里全展开（D384）
		}
		rows = append(rows,
			rowDesc{kind: rowMCPTransport, name: p.Name},
			rowDesc{kind: rowMCPCommand, name: p.Name},
			rowDesc{kind: rowMCPArgs, name: p.Name},
			rowDesc{kind: rowMCPEnv, name: p.Name},
			rowDesc{kind: rowMCPURL, name: p.Name},
			rowDesc{kind: rowMCPHeaders, name: p.Name},
			rowDesc{kind: rowMCPRisk, name: p.Name},
			rowDesc{kind: rowMCPCaps, name: p.Name},
			rowDesc{kind: rowMCPSave, field: i},
		)
	}
	if len(f.toolsSnap.Plugins) == 0 {
		rows = append(rows, rowDesc{kind: rowToolsEmpty, text: i18n.T("ui.page.tools.no_plugins")})
	}
	if f.mcp != nil {
		rows = append(rows, sec(i18n.T("ui.page.mcp.section_add")), rowDesc{kind: rowMCPAdd})
	}
	if f.mcpStatus != "" {
		rows = append(rows, rowDesc{kind: rowMCPStatus})
	}
	// 目录级放宽（D282）：确认框里点「以后都允许」写进来的条目，只在某个目录内生效，
	// 不落在任何一行工具档位里——单独列出来，撤销出口也在这里。
	if len(f.toolsSnap.DirRules) > 0 {
		rows = append(rows, sec(i18n.T("ui.page.tools.section_dir")))
		for i := range f.toolsSnap.DirRules {
			rows = append(rows, rowDesc{kind: rowToolsDir, field: i})
		}
	}
	// 外部代理没有稳定的工具名（ACP 的 fs/terminal 回调），只能按整个来源设一条。
	rows = append(rows, sec(i18n.T("ui.page.tools.section_policy")),
		rowDesc{kind: rowToolsAgent}, rowDesc{kind: rowToolsSecret}, rowDesc{kind: rowToolsHard})
	// 模型辅助决策（decide，实验性）：全键表单，保存后重启生效。
	rows = append(rows, sec(i18n.T("ui.page.tools.section_decide")),
		rowDesc{kind: rowDecideNote},
		rowDesc{kind: rowDecideMode},
		rowDesc{kind: rowDecideBase},
		rowDesc{kind: rowDecideKey},
		rowDesc{kind: rowDecideModel},
		rowDesc{kind: rowDecideTimeout},
		rowDesc{kind: rowDecideWarmup},
		rowDesc{kind: rowDecideTaskChars},
		rowDesc{kind: rowDecideRisk},
		rowDesc{kind: rowDecideHuman},
		rowDesc{kind: rowDecideDeny},
		rowDesc{kind: rowDecideDenyAbove})
	if f.toolsStatus != "" {
		rows = append(rows, rowDesc{kind: rowToolsStatus})
	}
	return rows
}

// builtinGroup 一个内置工具分组：key 是折叠态的键（稳定、不随语言变），labelKey 是
// 组名的 i18n key，idxs 是成员在快照 Builtins 里的下标（保持快照顺序）。
type builtinGroup struct {
	key      string
	labelKey string
	idxs     []int
}

// builtinGroups 把内置工具按展示类归组（display-only 映射：组是界面词汇，不是内核
// 契约——内核只认工具名）。未收录前缀的工具落「交互与其他」，新内置工具加进清单
// 前先看落在哪组顺眼。
func builtinGroups(builtins []BuiltinToolState) []builtinGroup {
	order := []builtinGroup{
		{key: "files", labelKey: "ui.page.tools.group_files"},
		{key: "memory", labelKey: "ui.page.tools.group_memory"},
		{key: "jobs", labelKey: "ui.page.tools.group_jobs"},
		{key: "cmds", labelKey: "ui.page.tools.group_cmds"},
		{key: "net", labelKey: "ui.page.tools.group_net"},
		{key: "misc", labelKey: "ui.page.tools.group_misc"},
	}
	byKey := map[string]int{}
	for i, g := range order {
		byKey[g.key] = i
	}
	groupOf := func(name string) string {
		switch {
		case strings.HasPrefix(name, "file_"):
			return "files"
		case strings.HasPrefix(name, "memory_"):
			return "memory"
		case strings.HasPrefix(name, "job_"), strings.HasPrefix(name, "watch_"):
			return "jobs"
		case name == "think", name == "sleep":
			return "cmds"
		case name == "web_search", name == "web_fetch":
			return "net"
		}
		return "misc" // ask_user / delegate* / skill / context_compact / 未来新增
	}
	for i, b := range builtins {
		k := groupOf(b.Name)
		order[byKey[k]].idxs = append(order[byKey[k]].idxs, i)
	}
	out := order[:0]
	for _, g := range order {
		if len(g.idxs) > 0 {
			out = append(out, g)
		}
	}
	return out
}

func (toolsPage) Body(gtx layout.Context, th *material.Theme, f *settingsForm, rows []rowDesc, i int) (layout.Dimensions, bool) {
	r := rows[i]
	if r.kind == rowComputerOn {
		return f.computerRow(gtx, th), true
	}
	switch r.kind {
	case rowBuiltin:
		if r.field < 0 || r.field >= len(f.toolsSnap.Builtins) {
			return layout.Dimensions{}, true
		}
		return f.builtinToolRow(gtx, th, f.toolsSnap.Builtins[r.field]), true
	case rowToolsConfirm:
		if r.field < 0 || r.field >= len(f.toolsSnap.Builtins) {
			return layout.Dimensions{}, true
		}
		return f.policyConfirmRow(gtx, th, f.toolsSnap.Builtins[r.field].Name), true
	case rowToolsAgent:
		return f.agentPolicyRow(gtx, th), true
	case rowToolsSecret:
		return f.secretPolicyRow(gtx, th), true
	case rowToolsDir:
		if r.field < 0 || r.field >= len(f.toolsSnap.DirRules) {
			return layout.Dimensions{}, true
		}
		return f.dirRuleRow(gtx, th, f.toolsSnap.DirRules[r.field]), true
	case rowPlugin:
		if r.field < 0 || r.field >= len(f.toolsSnap.Plugins) {
			return layout.Dimensions{}, true
		}
		return f.pluginToolRow(gtx, th, f.toolsSnap.Plugins[r.field]), true
	case rowToolsNote:
		return f.policyNoteRow(gtx, th), true
	case rowToolsHard:
		l := material.Body2(th, i18n.T("ui.page.policy.hard_note"))
		l.Color = paperOf().text3
		return l.Layout(gtx), true
	case rowToolsEmpty:
		l := material.Body2(th, r.text)
		l.Color = paperOf().text3
		return l.Layout(gtx), true
	case rowToolsStatus:
		l := material.Body2(th, f.toolsStatus)
		if f.toolsErr {
			l.Color = paperOf().danger
		} else {
			l.Color = paperOf().text3
		}
		return l.Layout(gtx), true
	case rowToolsMode:
		return f.fieldRow(gtx, th, i18n.T("ui.page.tools.mode_label"), func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(selectBtn(th, &f.toolsMode)),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Left: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						l := material.Body2(th, i18n.T("ui.page.tools.mode_hint"))
						l.Color = paperOf().text3
						return l.Layout(gtx)
					})
				}),
			)
		}), true
	case rowCatalogTokens:
		return f.fieldRow(gtx, th, i18n.T("ui.page.tools.catalog_tokens"),
			editorBox(th, &f.catalogTokens, i18n.Tf("ui.page.tools.catalog_tokens_hint",
				"max", port.SettingsCatalogTokensMax))), true
	case rowPinnedTools:
		return f.fieldRow(gtx, th, i18n.T("ui.page.tools.pinned_label"),
			editorBox(th, &f.pinnedTools, i18n.T("ui.page.tools.pinned_hint"))), true
	case rowBuiltinGroup:
		btn := f.toolBtns["g:"+r.name]
		if btn == nil { // 防御：Rows 与 Events 共用同一 toolBtns，正常不会缺
			btn = new(widget.Clickable)
			f.toolBtns["g:"+r.name] = btn
		}
		return toolGroupRow(gtx, th, btn, r.text, f.toolsFold[r.name]), true
	case rowDeferNote:
		l := material.Body2(th, i18n.T("ui.page.tools.defer_note"))
		l.Color = paperOf().text3
		return l.Layout(gtx), true
	case rowDeferUnfold:
		return f.fieldRow(gtx, th, i18n.T("ui.page.tools.defer_label"),
			editorBoxH(th, &f.deferUnfold, i18n.T("ui.page.tools.defer_hint"), 90)), true
	default:
		if d, ok := f.mcpRow(gtx, th, r); ok {
			return d, true
		}
		if d, ok := f.decideRow(gtx, th, r.kind); ok {
			return d, true
		}
		return layout.Dimensions{}, false
	}
}

// decideRow decide 分组的行渲染（Body 的尾部开关兜底；funcsize 闸门：Body 不再长胖）。
func (f *settingsForm) decideRow(gtx layout.Context, th *material.Theme, k rowKind) (layout.Dimensions, bool) {
	switch k {
	case rowDecideNote:
		l := material.Body2(th, i18n.T("ui.page.tools.decide_note"))
		l.Color = paperOf().text3
		return l.Layout(gtx), true
	case rowDecideMode:
		return f.fieldRow(gtx, th, i18n.T("ui.page.tools.decide_mode_label"), func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(selectBtn(th, &f.decideMode)),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Left: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						l := material.Body2(th, i18n.T("ui.page.tools.decide_mode_hint"))
						l.Color = paperOf().text3
						return l.Layout(gtx)
					})
				}),
			)
		}), true
	case rowDecideBase:
		return f.fieldRow(gtx, th, i18n.T("ui.page.tools.decide_base_label"),
			editorBox(th, &f.decideBase, i18n.T("ui.page.tools.decide_base_hint"))), true
	case rowDecideKey:
		return f.fieldRow(gtx, th, i18n.T("ui.page.tools.decide_key_label"),
			editorBox(th, &f.decideKey, i18n.T("ui.page.tools.decide_key_hint"))), true
	case rowDecideModel:
		return f.fieldRow(gtx, th, i18n.T("ui.page.tools.decide_model_label"),
			f.editorPick(th, &f.decideModel, i18n.T("ui.page.tools.decide_model_hint"), "decide")), true
	case rowDecideTimeout:
		return f.fieldRow(gtx, th, i18n.T("ui.page.tools.decide_timeout_label"),
			editorBox(th, &f.decideTimeout, i18n.T("ui.page.tools.decide_timeout_hint"))), true
	case rowDecideWarmup:
		return f.fieldRow(gtx, th, i18n.T("ui.page.tools.decide_warmup_label"),
			capCheck(th, &f.decideWarmup, i18n.T("ui.page.tools.decide_warmup_hint"))), true
	case rowDecideTaskChars:
		return f.fieldRow(gtx, th, i18n.T("ui.page.tools.decide_taskchars_label"),
			editorBox(th, &f.decideTaskChars, i18n.T("ui.page.tools.decide_taskchars_hint"))), true
	case rowDecideRisk:
		return f.fieldRow(gtx, th, i18n.T("ui.page.tools.decide_risk_label"),
			editorBox(th, &f.decideRisk, i18n.T("ui.page.tools.decide_risk_hint"))), true
	case rowDecideHuman:
		return f.fieldRow(gtx, th, i18n.T("ui.page.tools.decide_human_label"),
			editorBox(th, &f.decideHuman, i18n.T("ui.page.tools.decide_human_hint"))), true
	case rowDecideDeny:
		return f.fieldRow(gtx, th, i18n.T("ui.page.tools.deny_enabled_label"),
			capCheck(th, &f.decideDeny, i18n.T("ui.page.tools.deny_enabled_hint"))), true
	case rowDecideDenyAbove:
		return f.fieldRow(gtx, th, i18n.T("ui.page.tools.deny_above_label"),
			editorBox(th, &f.decideDenyAbove, i18n.T("ui.page.tools.deny_above_hint"))), true
	}
	return layout.Dimensions{}, false
}

func (toolsPage) Events(gtx layout.Context, u *UI, f *settingsForm) {
	f.handleComputerArm(gtx)
	if f.tools == nil {
		return
	}
	// D143：动作分发（按钮只在工具页渲染；快照取上帧同步值）。
	for key, btn := range f.toolBtns {
		if !btn.Clicked(gtx) {
			continue
		}
		if strings.HasPrefix(key, "g:") { // 分组头：翻折叠态（界面状态，不落 config）
			if f.toolsFold == nil {
				f.toolsFold = map[string]bool{}
			}
			k := strings.TrimPrefix(key, "g:")
			f.toolsFold[k] = !f.toolsFold[k]
			continue
		}
		if strings.HasPrefix(key, "pol:") {
			f.dispatchPolicyConfirm(key)
			continue
		}
		u.dispatchToolAction(f, key)
	}
	// 呈现模式与 decide 模式两台选择器：弹层是全窗唯一模态，必须在页的 Events 里
	// 注册点击（与常规页 perm/uiLang 同一模式）。
	f.openPicker(gtx, i18n.T("ui.page.tools.mode_label"), &f.toolsMode)
	// decide 模型填裸名（它自带端点，不参与 provider 路由），候选只做参考。
	f.modelPickClicked(gtx, "decide", i18n.T("ui.page.tools.decide_model_label"), &f.decideModel, "", false)
	f.openPicker(gtx, i18n.T("ui.page.tools.decide_mode_label"), &f.decideMode)
	// MCP 区的选择器（每条展开的传输方式 / 风险档，以及新增区的传输方式）：模态全窗唯一，
	// 谁的按钮被点谁就得在这里注册。
	for _, p := range f.toolsSnap.Plugins {
		if p.Editable && f.mcpOpen == p.Name {
			fm := f.mcpFormFor(p.Name)
			f.openPicker(gtx, i18n.T("ui.page.mcp.transport_label"), &fm.transport)
			f.openPicker(gtx, i18n.T("ui.page.mcp.risk_label"), &fm.risk)
		}
	}
	if f.mcp != nil {
		f.openPicker(gtx, i18n.T("ui.page.mcp.transport_label"), &f.mcpAddT)
	}
	// 行内档位分段（D282）：点中即落值；执行类选「允许」先立确认态。
	for _, b := range f.toolsSnap.Builtins {
		if idx := f.polSegFor(b.Name).clicked(gtx); idx >= 0 {
			values, _ := policySegments(b.Policy)
			if idx < len(values) {
				f.chooseToolPolicy(b.Name, values[idx])
			}
		}
	}
	if idx := f.polSegFor("").clicked(gtx); idx >= 0 {
		values, _ := policySegments(f.toolsSnap.AgentPolicy)
		if idx < len(values) {
			f.applyAgentPolicy(values[idx])
		}
	}
	// 密钥引用虚拟键（SEC-6）：带引用的调用把这一位与工具位合取，撤销出口在这里。
	if idx := f.polSegFor(perm.SecretToolKey).clicked(gtx); idx >= 0 {
		values, _ := policySegments(f.toolsSnap.SecretPolicy)
		if idx < len(values) {
			f.applySecretPolicy(values[idx])
		}
	}
}

// FirstEditor decide 表单的首个编辑档（开窗聚焦；本页自此有编辑档）。
func (toolsPage) FirstEditor(f *settingsForm) *widget.Editor { return &f.decideBase }

// toolGroupRow 内置工具分组头：组名 + 成员数，点击展开/收起（▾ 展开态、▸ 收起态）。
func toolGroupRow(gtx layout.Context, th *material.Theme, btn *widget.Clickable, text string, open bool) layout.Dimensions {
	mark := "▸"
	if open {
		mark = "▾"
	}
	return material.Button(th, btn, mark+" "+text).Layout(gtx)
}

// policyNoteRow 内置工具区顶部的说明：默认跟随哪个档、执行类为什么要确认。
func (f *settingsForm) policyNoteRow(gtx layout.Context, th *material.Theme) layout.Dimensions {
	l := material.Body2(th, i18n.Tf("ui.page.policy.note", "level", f.toolsSnap.Level))
	l.Color = paperOf().text3
	return l.Layout(gtx)
}

// dirRuleRow 一条目录级放宽（D282）：[工具名 · 目录][撤销]。
//
// 这一行的存在本身就是提示——用户是在弹框里点的「以后都允许」，隔几天不会记得点过，
// 目录要写全（不缩写、不换成「该项目」之类），否则用户认不出这是哪个目录。
func (f *settingsForm) dirRuleRow(gtx layout.Context, th *material.Theme, rule DirRule) layout.Dimensions {
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						l := material.Body1(th, i18n.Tf("ui.page.tools.dir_rule", "tool", rule.Label))
						return l.Layout(gtx)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						l := material.Body2(th, rule.Dir)
						l.Color = tok().textDim
						return l.Layout(gtx)
					}),
				)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return f.toolActionButton(gtx, th, "d:"+rule.Tool+":"+rule.Dir,
				i18n.T("ui.page.tools.dir_revoke"))
		}),
	)
}

// agentPolicyRow 外部代理整来源一行：名字固定是「全部请求」。
func (f *settingsForm) agentPolicyRow(gtx layout.Context, th *material.Theme) layout.Dimensions {
	values, labels := policySegments(f.toolsSnap.AgentPolicy)
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			l := material.Body1(th, i18n.T("ui.page.policy.agent_label"))
			return l.Layout(gtx)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return f.polSegFor("").layout(gtx, th, labels, policyIndex(values, f.toolsSnap.AgentPolicy))
		}),
	)
}

// secretPolicyRow 密钥引用一行（SEC-6）：带 @@secret:NAME@@ 的工具调用把这一位与工具位
// 合取，所以它要能在界面上看见、撤得掉——用户点过「以后都允许」才写进来的。
func (f *settingsForm) secretPolicyRow(gtx layout.Context, th *material.Theme) layout.Dimensions {
	values, labels := policySegments(f.toolsSnap.SecretPolicy)
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return material.Body1(th, i18n.T("ui.page.policy.secret_label")).Layout(gtx)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					l := material.Body2(th, i18n.T("ui.page.policy.secret_hint"))
					l.Color = paperOf().text3
					return l.Layout(gtx)
				}),
			)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return f.polSegFor(perm.SecretToolKey).layout(gtx, th, labels,
				policyIndex(values, f.toolsSnap.SecretPolicy))
		}),
	)
}

// chooseToolPolicy 用户点了某一档：执行类选「允许」先立确认态，其余直接写。
func (f *settingsForm) chooseToolPolicy(name, mode string) {
	if mode == "allow" && f.polExec(name) {
		f.polConfirm = name
		return
	}
	if f.polConfirm == name {
		f.polConfirm = ""
	}
	f.applyToolPolicy(name, mode)
}

// dispatchPolicyConfirm 执行类确认/取消（key = "pol:yes" / "pol:no"）。
func (f *settingsForm) dispatchPolicyConfirm(key string) {
	name := f.polConfirm
	if name == "" {
		return
	}
	if key == "pol:yes" {
		f.polConfirm = ""
		f.applyToolPolicy(name, "allow")
		return
	}
	f.polConfirm = ""
}

// policyConfirmRow 执行类自动放行的行内确认：一句话说清代价 + 确认/取消。
//
// 文字与按钮分两行：窄窗（620dp）下「一句话 + 两个按钮」挤在一行会把句子折成三行，
// 按钮被顶到中间，读起来像两段错位的内容。
func (f *settingsForm) policyConfirmRow(gtx layout.Context, th *material.Theme, tool string) layout.Dimensions {
	pp := paperOf()
	yes, no := f.polConfirmButtons()
	return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				l := material.Body2(th, i18n.Tf("ui.page.policy.exec_confirm", "tool", tool))
				l.Color = pp.danger
				return l.Layout(gtx)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, layout.Spacer{}.Layout),
						layout.Rigid(paperButton(th, yes,
							i18n.T("ui.page.policy.confirm_ok"), paperBtnPrimary, true)),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Left: unit.Dp(8)}.Layout(gtx,
								paperButton(th, no,
									i18n.T("ui.page.policy.confirm_cancel"), paperBtnSecondary, true))
						}),
					)
				})
			}),
		)
	})
}
