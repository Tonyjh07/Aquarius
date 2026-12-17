package uiapi

// 提示词预设（PRESET）管理面：设置窗「预设」页的类型契约。

// PresetView 一个预设的展示与可编辑值。
type PresetView struct {
	Name string
	// Builtin 当前生效定义仍是内置（只读，可写同名配置覆盖）。
	Builtin bool
	// Overridden 配置里有同名用户条目覆盖了内置定义。
	Overridden bool
	// UserName 配置里写的称呼；空 = 继承全局。
	UserName string
	// Persona 配置里的有序引用列表；空 = 用默认顶层引用。
	Persona []string
	// SavedModule 由「存为预设」生成、被本预设引用的模块名（没有则为空）。
	SavedModule string
}

// PresetsSnapshot 「预设」页的原子快照。
type PresetsSnapshot struct {
	Presets []PresetView
	// ModuleNames 可供 persona 引用的用户模块名（不含 @，按名排序）。
	ModuleNames []string
	// BuiltinRefs 内置只读模块的引用名（如 @default / @env / @host / @mode）。
	BuiltinRefs []string
	// GlobalUserName / GlobalPersona 全局称呼与默认引用，供占位说明与「继承全局」。
	GlobalUserName string
	GlobalPersona  []string
}

// PresetDeleteResult 删除预设后的结果：回落会话的标题列表（按标题排序）与是否露出内置定义。
type PresetDeleteResult struct {
	Affected        []string
	RestoredBuiltin bool
}

// PresetsAdmin 预设管理面（装配根实现；线程安全）。
type PresetsAdmin interface {
	Snapshot() PresetsSnapshot
	// Save 新建或覆盖一个用户预设。userName 空 = 继承全局；persona 空 = 默认引用。
	// 内置名可被同名条目整条覆盖。
	Save(name, userName string, persona []string) error
	// Delete 删除一个用户预设或内置覆盖；仍绑定该预设的会话回落「跟随全局」。
	// 纯内置项（没有同名覆盖）删除报错。
	Delete(name string) (PresetDeleteResult, error)
}
