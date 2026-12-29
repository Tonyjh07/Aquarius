package uigui

// settings_page_providers.go 「模型服务」页（D162 页面注册表；D176 规则一）：provider
// 管理——协议 / 端点 / 密钥池 / 模型能力表。这一页回答「怎么连」，与「模型」页的
// 「用哪个」分开：两件事各自有明确的问题，混在一页就是 N 家 × 10 行的一堵墙。
//
// 形态（D176 规则二）：每家一张折叠卡片，收起态一行摘要、展开才露出全部字段；同一
// 时刻只展开一张。展开区含三块：端点/协议等基本字段、密钥池（多把，值只写不回显）、
// 模型能力表（每行 name + 三能力勾选 + 上下文窗口 + 「探测能力」）。
//
// 数据面：密钥池与模型能力表的写回走 ProviderManager.Apply（全量）；「探测能力」走
// ProviderManager.Probe（与 `/model probe` 同一条写回逻辑，D174）。

import (
	"image"
	"strconv"
	"strings"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

// providersPage 模型服务页模块。
type providersPage struct{}

func (providersPage) Key() string { return "providers" }

func (providersPage) Rows(f *settingsForm) []rowDesc {
	rows := []rowDesc{sec(i18n.T("ui.page.providers.section.list"))}
	for i := range f.provs {
		rows = append(rows, rowDesc{kind: rowProvSummary, prov: i})
		// 同一时刻只展开一张（D176 规则二）；索引趟例外——收起态下搜不到卡里的字段。
		if f.provOpen != i && !f.searchAll {
			continue
		}
		pf := f.provs[i]
		rows = append(rows,
			rowDesc{kind: rowProvName, prov: i},
			rowDesc{kind: rowProvKind, prov: i},
			rowDesc{kind: rowProvBase, prov: i},
			rowDesc{kind: rowProvTok, prov: i},
			rowDesc{kind: rowProvUnsup, prov: i},
			rowDesc{kind: rowProvHead, prov: i, text: i18n.T("ui.page.providers.head.keys")},
		)
		for k := range pf.keyForms {
			rows = append(rows, rowDesc{kind: rowProvKey, prov: i, field: k})
		}
		rows = append(rows, rowDesc{kind: rowProvKeyAdd, prov: i},
			rowDesc{kind: rowProvModels, prov: i},
		)
		start, end := pf.modelPageBounds()
		for m := start; m < end; m++ {
			rows = append(rows, rowDesc{kind: rowProvModel, prov: i, field: m})
		}
		if pf.modelPageCount() > 1 {
			rows = append(rows, rowDesc{kind: rowProvModelPager, prov: i})
		}
		rows = append(rows, rowDesc{kind: rowProvModelAdd, prov: i}, rowDesc{kind: rowProvBtns, prov: i})
	}
	return append(rows, rowDesc{kind: rowProvAdd}, rowDesc{kind: rowProvApply})
}

// OnEnter 首次切到本页时自动拉一轮各家服务端模型清单（D181）：结果并入模型列表（新增行
// 默认未启用），随「应用 provider 变更」写入磁盘。每窗只拉一次——来回切页不该反复打网络。
func (providersPage) OnEnter(u *UI, f *settingsForm) {
	if f.provFetched || f.readOnly || u.opts.ProviderMgr == nil {
		return
	}
	f.provFetched = true
	for _, pf := range f.provs {
		switch {
		case pf.fetchNote != "": // 已有结果（例如刚被「获取模型」拉过）：不重复请求
			continue
		case strings.TrimSpace(pf.baseURL.Text()) == "": // 没填端点的卡片问不出东西
			continue
		}
		u.runFetchModels(f, pf, true)
	}
}

func (providersPage) Body(gtx layout.Context, th *material.Theme, f *settingsForm, rows []rowDesc, i int) (layout.Dimensions, bool) {
	r := rows[i]
	switch r.kind {
	case rowProvSummary:
		return f.providerSummaryRow(gtx, th, r.prov), true
	case rowProvName:
		pf := f.provs[r.prov]
		return f.fieldRow(gtx, th, i18n.T("ui.page.providers.name_label"),
			editorBox(th, &pf.name, i18n.T("ui.page.providers.name_hint"))), true
	case rowProvKind:
		pf := f.provs[r.prov]
		return f.fieldRow(gtx, th, i18n.T("ui.page.providers.kind_label"), func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(selectBtn(th, &pf.kind)),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Left: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						l := material.Label(th, paperNoteSp(th), kindHint(pf.kind.value()))
						l.Color = paperOf().text3
						return l.Layout(gtx)
					})
				}),
			)
		}), true
	case rowProvBase:
		pf := f.provs[r.prov]
		return f.fieldRow(gtx, th, i18n.T("ui.page.providers.base_label"),
			editorBox(th, &pf.baseURL, i18n.T("ui.page.providers.base_hint"))), true
	case rowProvModels:
		return f.providerModelsHead(gtx, th, r.prov), true
	case rowProvTok:
		pf := f.provs[r.prov]
		return f.fieldRow(gtx, th, "Tokenizer",
			editorBox(th, &pf.tokenizer, i18n.T("ui.page.providers.tokenizer_hint"))), true
	case rowProvUnsup:
		pf := f.provs[r.prov]
		return f.fieldRow(gtx, th, i18n.T("ui.page.providers.unsupported_label"),
			editorBox(th, &pf.unsupported, i18n.T("ui.page.providers.unsupported_hint"))), true
	case rowProvHead:
		return provHeadRow(gtx, th, r.text), true
	case rowProvKey:
		return f.providerKeyRow(gtx, th, r.prov, r.field), true
	case rowProvKeyAdd:
		pf := f.provs[r.prov]
		return paperButton(th, &pf.keyAdd, i18n.T("ui.page.providers.key_add"), paperBtnSecondary, true)(gtx), true
	case rowProvModel:
		return f.providerModelRow(gtx, th, r.prov, r.field), true
	case rowProvModelPager:
		return f.providerModelPager(gtx, th, r.prov), true
	case rowProvModelAdd:
		pf := f.provs[r.prov]
		return paperButton(th, &pf.modelAdd, i18n.T("ui.page.providers.model_add"), paperBtnSecondary, true)(gtx), true
	case rowProvBtns:
		return f.providerButtonsRow(gtx, th, r.prov), true
	case rowProvAdd:
		return f.providerAddRow(gtx, th), true
	case rowProvApply:
		return f.providerApplyRow(gtx, th), true
	}
	return layout.Dimensions{}, false
}

// provPickKey provider 卡片里第 prov 家第 idx 个模型行的「选」按钮 key。
func provPickKey(prov, idx int) string { return "prov:" + strconv.Itoa(prov) + ":" + strconv.Itoa(idx) }

func (providersPage) Events(gtx layout.Context, u *UI, f *settingsForm) {
	for f.provAdd.Clicked(gtx) {
		f.addProviderForm()
	}
	for f.provApply.Clicked(gtx) {
		u.applyProviderChanges(f)
	}
	for i, pf := range f.provs {
		for pf.toggle.Clicked(gtx) {
			if f.provOpen == i {
				f.provOpen = -1 // 再点一次收起
			} else {
				f.provOpen = i // 展开本张即收起其它（只展开一张）
			}
		}
		f.openPicker(gtx, i18n.T("ui.page.providers.kind_label"), &pf.kind)
		for pf.test.Clicked(gtx) {
			u.runProviderTest(f, pf)
		}
		for pf.modelsBtn.Clicked(gtx) {
			u.runFetchModels(f, pf, false)
		}
		for pf.modelPagePrev.Clicked(gtx) {
			if pf.modelPage > 0 {
				pf.modelPage--
			}
		}
		for pf.modelPageNext.Clicked(gtx) {
			if pf.modelPage < pf.modelPageCount()-1 {
				pf.modelPage++
			}
		}
		for pf.keyAdd.Clicked(gtx) {
			pf.keyForms = append(pf.keyForms, newProviderKeyForm(ProviderKeySnapshot{}))
		}
		for k, kf := range pf.keyForms {
			for kf.del.Clicked(gtx) {
				if len(pf.keyForms) > 1 { // 至少留一把（providers 不可为空，同一套规则）
					pf.keyForms = append(pf.keyForms[:k], pf.keyForms[k+1:]...)
				}
			}
		}
		for pf.modelAdd.Clicked(gtx) {
			pf.modelForms = append(pf.modelForms, newModelRow("", pf.kind.value(), true))
			pf.modelPage = pf.modelPageCount() - 1 // 新行在末页：跳过去，免得以为没加上
		}
		for m, mf := range pf.modelForms {
			// 模型名的候选限定在这一家（D383）：这一行声明的就是「这家的某个模型」。
			f.modelPickClicked(gtx, provPickKey(i, m), i18n.T("ui.page.providers.model_name_hint"),
				&mf.name, pf.name.Text(), false)
			for mf.probe.Clicked(gtx) {
				u.runProbeModel(f, pf, mf)
			}
			for mf.del.Clicked(gtx) {
				if len(pf.modelForms) > 1 { // 至少留一行（models 不可为空，启动校验同一套规则）
					pf.modelForms = append(pf.modelForms[:m], pf.modelForms[m+1:]...)
					pf.modelPage = min(pf.modelPage, pf.modelPageCount()-1) // 删到末页空 = 退一页
				}
			}
		}
		for pf.setPrimary.Clicked(gtx) {
			f.primaryIdx = i
		}
		for pf.del.Clicked(gtx) {
			f.removeProvider(i)
		}
	}
}

func (providersPage) FirstEditor(f *settingsForm) *widget.Editor {
	if f.provOpen < 0 || f.provOpen >= len(f.provs) {
		return nil // 全收起：无编辑档可聚焦（展开哪张才聚焦哪张）
	}
	return &f.provs[f.provOpen].name
}

// removeProvider 删除一个 provider（至少保留一条）+ 展开态/主下标跟随重算。
func (f *settingsForm) removeProvider(i int) {
	if i < 0 || i >= len(f.provs) || len(f.provs) <= 1 {
		return
	}
	f.provs = append(f.provs[:i], f.provs[i+1:]...)
	switch {
	case f.primaryIdx == i:
		f.primaryIdx = 0
	case f.primaryIdx > i:
		f.primaryIdx--
	}
	switch {
	case f.provOpen == i:
		f.provOpen = -1
	case f.provOpen > i:
		f.provOpen--
	}
}

// kindHint 协议档的一句话说明（帮助用户理解该选哪个）。
func kindHint(kind string) string {
	switch kind {
	case "openai-responses":
		return i18n.T("ui.page.providers.hint.kind.openai_responses")
	case "anthropic":
		return i18n.T("ui.page.providers.hint.kind.anthropic")
	default:
		return i18n.T("ui.page.providers.hint.kind.openai")
	}
}

// providerSummaryRow 折叠卡片收起态（D176 规则二）：整行可点（点击展开/收起），
// 左侧一个 caret（▸ 收起 / ▾ 展开），右侧一行摘要（名字 · 协议 · N 个模型 · M 把钥匙 · 是否主）。
func (f *settingsForm) providerSummaryRow(gtx layout.Context, th *material.Theme, i int) layout.Dimensions {
	pf := f.provs[i]
	caret := "▸"
	if f.provOpen == i {
		caret = "▾"
	}
	return pf.toggle.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X // 整行可点
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				l := material.Label(th, paperBodySp(th), caret)
				l.Color = paperOf().text2
				return l.Layout(gtx)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					l := material.Label(th, paperBodySp(th), pf.providerSummary(f.primaryIdx == i))
					l.Color = paperOf().text
					return l.Layout(gtx)
				})
			}),
		)
	})
}

// provHeadRow 展开区里的小标题行（密钥池 / 模型能力表）：比分区标题轻，作块内分隔。
func provHeadRow(gtx layout.Context, th *material.Theme, text string) layout.Dimensions {
	l := material.Label(th, paperBodySp(th), text)
	l.Font.Weight = font.Bold
	l.Color = paperOf().text2
	return l.Layout(gtx)
}

// providerKeyRow 密钥池单行（D173）：展示名 + 值（只写不回显，掩码）+ 删除。
// 值档恒空（D35）——占位提示说明语义：留空 = 保持、secret: 前缀 = 照写引用、否则明文入库。
func (f *settingsForm) providerKeyRow(gtx layout.Context, th *material.Theme, prov, idx int) layout.Dimensions {
	kf := f.provs[prov].keyForms[idx]
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, editorBox(th, &kf.value, i18n.T("ui.page.providers.key_value_hint"))),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, editorBox(th, &kf.label, i18n.T("ui.page.providers.key_label_hint")))
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Left: unit.Dp(8)}.Layout(gtx,
						paperButton(th, &kf.del, i18n.T("ui.common.delete"), paperBtnDanger, len(f.provs[prov].keyForms) > 1))
				}),
			)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				l := material.Label(th, paperMicroSp(th), keySlotNote(kf))
				l.Color = paperOf().text3
				return l.Layout(gtx)
			})
		}),
	)
}

// keySlotNote 单槽的读侧状态说明（不回显值）：已入库的引用只露 `secret:<名>`；
// 明文引用只标「明文」；空引用标「回落缺省引用」。
func keySlotNote(kf *providerKeyForm) string {
	switch {
	case kf.snap.Saved:
		return i18n.Tf("ui.page.providers.keyslot.saved", "ref", kf.snap.Ref)
	case kf.snap.Plain:
		return i18n.T("ui.page.providers.keyslot.plain")
	default:
		return i18n.T("ui.page.providers.keyslot.empty")
	}
}

// providerModelsHead 「模型列表」块头（D181）：左侧标题 + 一段「共 N 个 · 已启用 M 个」的
// 轻量事实，右侧「获取模型」按钮；下面一行是本卡片自己的拉取反馈（成功/失败都只落在这里，
// 不占全局状态行）。
func (f *settingsForm) providerModelsHead(gtx layout.Context, th *material.Theme, i int) layout.Dimensions {
	pf := f.provs[i]
	total, on := len(pf.modelForms), 0
	for _, mf := range pf.modelForms {
		if mf.enabled.Value {
			on++
		}
	}
	count := i18n.Tf("ui.page.providers.models_count", "total", total, "on", on)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					// 标题用 Rigid：右侧按钮才拿得到自己的自然宽度（D181 修「按钮被挤扁」）。
					return provHeadRow(gtx, th, i18n.T("ui.page.providers.models_head"))
				}),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Left: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						l := material.Label(th, paperMicroSp(th), count)
						l.Color = paperOf().text3
						return l.Layout(gtx)
					})
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return paperButton(th, &pf.modelsBtn, i18n.T("ui.page.providers.models_fetch"), paperBtnSecondary, true)(gtx)
				}),
			)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			l := material.Label(th, paperMicroSp(th), i18n.T("ui.page.providers.models_price_note"))
			l.Color = paperOf().text3
			return layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(2)}.Layout(gtx, l.Layout)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if pf.fetchNote == "" {
				return layout.Dimensions{}
			}
			return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				l := material.Label(th, paperMicroSp(th), pf.fetchNote)
				col := paperOf().text3
				if pf.fetchErr {
					col = paperOf().danger
				}
				l.Color = col
				return l.Layout(gtx)
			})
		}),
	)
}

// providerModelPager 模型列表分页条（D181）：只在一页装不下时出现。
func (f *settingsForm) providerModelPager(gtx layout.Context, th *material.Theme, i int) layout.Dimensions {
	pf := f.provs[i]
	pages := pf.modelPageCount()
	page := pf.modelPage + 1
	if page > pages {
		page = pages
	}
	hint := i18n.Tf("ui.page.providers.pager_hint", "page", page, "pages", pages)
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return paperButton(th, &pf.modelPagePrev, i18n.T("ui.page.providers.pager_prev"), paperBtnSecondary, pf.modelPage > 0)(gtx)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				l := material.Label(th, paperMicroSp(th), hint)
				l.Color = paperOf().text3
				return l.Layout(gtx)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return paperButton(th, &pf.modelPageNext, i18n.T("ui.page.providers.pager_next"), paperBtnSecondary, pf.modelPage < pages-1)(gtx)
		}),
	)
}

// modelPageCount 模型列表页数（至少 1 页）。
func (pf *providerForm) modelPageCount() int {
	if len(pf.modelForms) <= 0 {
		return 1
	}
	return (len(pf.modelForms) + provModelPageSize - 1) / provModelPageSize
}

// modelPageBounds 当前页的行下标区间（越界夹回；行计划与渲染共用一处规则）。
func (pf *providerForm) modelPageBounds() (start, end int) {
	pages := pf.modelPageCount()
	if pf.modelPage >= pages {
		pf.modelPage = pages - 1
	}
	if pf.modelPage < 0 {
		pf.modelPage = 0
	}
	start = pf.modelPage * provModelPageSize
	end = min(start+provModelPageSize, len(pf.modelForms))
	return start, end
}

// modelCapCell 数字格：上方常驻小标签、下方输入框。填了值之后占位文案会消失，标签仍在。
func modelCapCell(th *material.Theme, key string, w layout.Widget) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				l := material.Label(th, paperMicroSp(th), i18n.T(key))
				l.Color = paperOf().text3
				return l.Layout(gtx)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(2)}.Layout(gtx, w)
			}),
		)
	}
}

// modelPadTop 非数字控件（勾选 / 名字 / 删除）补上标签行的高度，与输入框底边对齐。
func modelPadTop(w layout.Widget) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Top: unit.Dp(16)}.Layout(gtx, w)
	}
}

// modelPriceLine 模型行的币种与缓存三档单价一行（D392）：留空缓存格 = 沿用输入价，
// 填 0 = 免费；币种留空 = USD。
func modelPriceLine(th *material.Theme, mf *providerModelForm) layout.Widget {
	cell := func(capKey, hintKey string, ed *widget.Editor) layout.FlexChild {
		return layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, modelCapCell(th, capKey,
				editorBox(th, ed, i18n.T(hintKey))))
		})
	}
	return func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			cell("ui.page.providers.model_currency_cap", "ui.page.providers.model_currency_hint", &mf.currency),
			cell("ui.page.providers.model_cache_read_cap", "ui.page.providers.model_cache_read_hint", &mf.costCacheRead),
			cell("ui.page.providers.model_cache_write_cap", "ui.page.providers.model_cache_write_hint", &mf.costCacheWrite),
			cell("ui.page.providers.model_cache_write1h_cap", "ui.page.providers.model_cache_write1h_hint", &mf.costCacheWrite1h),
		)
	}
}

// providerModelRow 模型列表单行（D173；D181 改版；D392）：启用勾选 + 名字 + 上下文窗口 +
// 输入/输出单价 + 删除；第二行币种与缓存三档单价；第三行三个能力勾选 + 「探测能力」；
// 再一行探测反馈（有才显示）。数字格上方常驻小标签——填了值之后占位文案会消失，没有
// 标签就分不清那一格是窗口、输入价还是缓存写价。能力位的声明形态不写注脚（勾选本身
// 就是声明，解释留在文档里）。
func (f *settingsForm) providerModelRow(gtx layout.Context, th *material.Theme, prov, idx int) layout.Dimensions {
	mf := f.provs[prov].modelForms[idx]
	kids := []layout.FlexChild{
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return modelPadTop(func(gtx layout.Context) layout.Dimensions {
						return capCheck(th, &mf.enabled, i18n.T("ui.common.enable"))(gtx)
					})(gtx)
				}),
				// 名字与「选…」共用一份弹性宽度：按钮挑的就是这一栏的名字，紧挨着才读得
				// 通；单独再占一份宽度会把右边三列挤窄。
				layout.Flexed(2, func(gtx layout.Context) layout.Dimensions {
					return modelPadTop(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Left: unit.Dp(10)}.Layout(gtx,
							f.editorPick(th, &mf.name, i18n.T("ui.page.providers.model_name_hint"), provPickKey(prov, idx)))
					})(gtx)
				}),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, modelCapCell(th, "ui.page.providers.model_ctx_cap",
						editorBox(th, &mf.contextWin, i18n.T("ui.page.providers.model_ctx_hint"))))
				}),
				// 单价（D205，每百万 token）：与厂商报价同规则，留空 = 未声明、不折算费用。
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, modelCapCell(th, "ui.page.providers.model_cost_in_cap",
						editorBox(th, &mf.costIn, i18n.T("ui.page.providers.model_cost_in_hint"))))
				}),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, modelCapCell(th, "ui.page.providers.model_cost_out_cap",
						editorBox(th, &mf.costOut, i18n.T("ui.page.providers.model_cost_out_hint"))))
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return modelPadTop(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Left: unit.Dp(8)}.Layout(gtx,
							paperButton(th, &mf.del, i18n.T("ui.common.delete"), paperBtnDanger, len(f.provs[prov].modelForms) > 1))
					})(gtx)
				}),
			)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(6)}.Layout(gtx, modelPriceLine(th, mf))
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(capCheck(th, &mf.capsTools, capLabels()[0])),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Left: unit.Dp(10)}.Layout(gtx, capCheck(th, &mf.capsReason, capLabels()[1]))
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Left: unit.Dp(10)}.Layout(gtx, capCheck(th, &mf.capsVision, capLabels()[2]))
					}),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return layout.Dimensions{} }),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return paperButton(th, &mf.probe, i18n.T("ui.page.providers.probe"), paperBtnSecondary, true)(gtx)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if !mf.probeBusy {
							return layout.Dimensions{}
						}
						return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return probeSpinner(gtx, th)
						})
					}),
				)
			})
		}),
	}
	if mf.probeStatus != "" {
		kids = append(kids, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				l := material.Label(th, paperMicroSp(th), mf.probeStatus)
				col := paperOf().text3
				if mf.probeErr {
					col = paperOf().danger
				}
				l.Color = col
				return l.Layout(gtx)
			})
		}))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, kids...)
}

// capCheck 能力位勾选（点击即 touched = 把声明固化成显式；渲染时经 Bool 自身消费）。
func capCheck(th *material.Theme, b *widget.Bool, label string) layout.Widget {
	return paperCheckBox(th, b, label)
}

// probeSpinner 「探测能力」按钮右侧的在途转圈：直径 = 一个正文行高，颜色取次级文字。
// material.Loader 自己按帧时间推进并唤帧（op.InvalidateCmd），探测结束由 probeBusy
// 翻回 false 收掉——不必自己做 ticker，也不依赖别的动画在跑。
func probeSpinner(gtx layout.Context, th *material.Theme) layout.Dimensions {
	d := gtx.Dp(unit.Dp(16))
	gtx.Constraints.Min, gtx.Constraints.Max = image.Pt(d, d), image.Pt(d, d)
	l := material.Loader(th)
	l.Color = paperOf().text3
	return l.Layout(gtx)
}

// providerButtonsRow 单个 provider 的动作按钮：连通测试 / 设为主 / 删除（D110②）。
func (f *settingsForm) providerButtonsRow(gtx layout.Context, th *material.Theme, i int) layout.Dimensions {
	pf := f.provs[i]
	btn := func(c *widget.Clickable, label string) layout.Widget {
		return paperButton(th, c, label, paperBtnSecondary, true)
	}
	primary := i18n.T("ui.page.providers.set_primary")
	if f.primaryIdx == i {
		primary = i18n.T("ui.page.providers.primary_badge")
	}
	// 主 provider 的「★ 主」用强调色文字标识当前主，不铺整块实心底——一行里两块
	// 实心按钮会互相抢视线；不可删的那条（providers 不可为空）呈禁用态。
	mark := paperBtnSecondary
	if f.primaryIdx == i {
		mark = paperBtnPrimary
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(btn(&pf.test, i18n.T("ui.page.providers.test"))),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, paperButton(th, &pf.setPrimary, primary, mark, true))
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, paperButton(th, &pf.del, i18n.T("ui.common.delete"), paperBtnDanger, len(f.provs) > 1))
		}),
	)
}

// providerAddRow 新增 provider 入口（编辑区尾部；Apply 校验名字等必填项）。
func (f *settingsForm) providerAddRow(gtx layout.Context, th *material.Theme) layout.Dimensions {
	return paperButton(th, &f.provAdd, i18n.T("ui.page.providers.prov_add"), paperBtnSecondary, true)(gtx)
}

// providerApplyRow provider 区应用按钮 + 反馈文案（成功绿/错误红 = 转写区语义色）。
func (f *settingsForm) providerApplyRow(gtx layout.Context, th *material.Theme) layout.Dimensions {
	return layout.Flex{Alignment: layout.Baseline, Spacing: layout.SpaceStart}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return paperButton(th, &f.provApply, i18n.T("ui.page.providers.apply"), paperBtnPrimary, true)(gtx)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				text := f.provStatus
				col := paperOf().text2
				switch {
				case text == "":
					text, col = i18n.T("ui.page.providers.apply_note"), paperOf().text3
				case f.provErr:
					col = paperOf().danger
				}
				l := material.Label(th, paperNoteSp(th), text)
				l.Color = col
				return l.Layout(gtx)
			})
		}),
	)
}
