package uigui

// settings_risk.go 设置窗的危险档确认（MODE-3）。
//
// 闸门放在**选择器点中那一项**的时刻，而不是「保存并应用」：确认问的是「你想把这个档
// 切过去吗」，用户在选档的那一刻心里有这件事；等到保存时才弹，问句会被读成「保存要
// 不要继续」，与其它字段的保存混在一起。
//
// 确认之后只是把值写进表单，落盘仍要按「保存并应用」——卡片确认的是意图，保存提交的
// 是这份表单。取消则保持原值，选择器不关，用户可以直接挑别的档。

// riskNeeded 这一项要不要先确认：只有权限字段的 full-access，且确实是从别的档切过去
// （本来就在这一档，再点一次不改任何东西）。
func (f *settingsForm) riskNeeded(c *selectField, i int) bool {
	if c != &f.perm || i < 0 || i >= len(c.values) {
		return false
	}
	return c.values[i] == "full-access" && c.value() != "full-access"
}

// askPermRisk 开卡；确认后写进表单并收起选择器。
func (f *settingsForm) askPermRisk(c *selectField, level string) {
	f.risk.ask(func(ok bool) {
		if !ok {
			return
		}
		c.setValue(level)
		f.closePicker()
	})
}

// comboPermNeeded：正在把权限档选成 always-ask，且表单里无人值守已勾上——叠加会让除
// think/sleep/ask_user 外的调用全部被拒，先过组合确认卡（D402）。
func (f *settingsForm) comboPermNeeded(c *selectField, i int) bool {
	if c != &f.perm || i < 0 || i >= len(c.values) {
		return false
	}
	return c.values[i] == "always-ask" && c.value() != "always-ask" && f.unattend.Value
}

// askComboPerm 组合确认：确认后写进表单并收起选择器，取消保持原档。
func (f *settingsForm) askComboPerm(c *selectField, level string) {
	f.risk.askWith(comboRisk(), func(ok bool) {
		if !ok {
			return
		}
		c.setValue(level)
		f.closePicker()
	})
}
