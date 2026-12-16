package conversation

// settings.go 会话级设置（CFGSC）：跟着会话走的那一小撮配置。
//
// 为什么不是「配置的稀疏覆盖」：稀疏覆盖要实时读 profile，等于改一次全局默认就静默改掉
// 所有在跑的会话——多会话下这正是用户要避免的事。所以建会话时把 profile 的那几项物化拷
// 进来，之后独立演化；空值仍然表示「跟随默认」，用户在会话内把某一项改回默认时用它。
//
// 字段的取舍只有一条：**一个字节都不进上下文**。改它们不掉前缀缓存、不用换分支、下一轮
// 立即生效。人格与 prompt 组合不在这里——那要走 persona 节点，节点本身就是事实；
// Preset 只记「本会话绑的是哪个提示词预设」，切换预设的真实动作是修订 persona 节点。
//
// 与 Mode 的分工：Mode 是工作档位（a/b/c），它进上下文末尾那行，且有自己的命令与落盘路径；
// 这里装的是模型名与推理参数、上下文与压缩阈值、放行与确认策略。

// Settings 会话级设置。零值 = 全部跟随 profile（老会话没有 `settings` 块就是这个零值）。
type Settings struct {
	// Model 本会话使用的模型（`provider/model` 或裸模型名）。空 = 跟随 profile。
	Model string
	// Think 原生思考开关的会话值。nil = 跟随 profile（profile 侧 nil 也合法：
	// 「键缺失 = 展示为开但不发 enable_thinking」）。
	Think *bool
	// Effort 推理档位（minimal/low/medium/high）；空 = 跟随 profile。
	Effort string
	// Permission 权限档（read-only/strict/permissive/full-access）；空 = 跟随 profile。
	// 生效值仍受部署级上限约束（`permissions.max`），见 app 侧的裁决。
	Permission string
	// Unattended 无人值守的会话值。nil = 跟随 profile——布尔没有第二态可用，
	// 所以用指针区分「显式关」与「没改过」。
	Unattended *bool
	// MaxContextTokens 本会话的上下文上限；0 = 跟随 profile。只能收紧，不能放宽
	// （部署上限是成本闸，会话不越权），见 app 的 effectiveBudget。
	MaxContextTokens int
	// CompactThreshold 自动压缩触发比例（×MaxContextTokens）；0 = 跟随 profile。
	CompactThreshold float64
	// Preset 本会话绑定的提示词预设名（PRESET）。空 = 跟随全局。它只记绑定，
	// 预设展开出的文本在 persona 首节点里（切换预设走修订 persona 节点那条路）。
	Preset string
}

// Empty 全部跟随默认（老会话，以及建会话时 profile 那边本来就没配）。
func (s Settings) Empty() bool {
	return s.Model == "" && s.Think == nil && s.Effort == "" && s.Permission == "" &&
		s.Unattended == nil && s.MaxContextTokens == 0 && s.CompactThreshold == 0 && s.Preset == ""
}

// Equal 逐字段等值（指针按值比，不按地址）：判断「这次提交有没有真的改动」用。
// 不能用 == 直接比：Think/Unattended 是指针，两份内容相同的设置指针不同。
func (s Settings) Equal(o Settings) bool {
	return s.Model == o.Model && boolEqual(s.Think, o.Think) && s.Effort == o.Effort &&
		s.Permission == o.Permission && boolEqual(s.Unattended, o.Unattended) &&
		s.MaxContextTokens == o.MaxContextTokens && s.CompactThreshold == o.CompactThreshold &&
		s.Preset == o.Preset
}

// boolEqual 三态布尔等值（nil 只与 nil 相等）。
func boolEqual(a, b *bool) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// Clone 深拷贝（两个布尔是指针，入树与出快照都要断开共享）。
func (s Settings) Clone() Settings {
	out := s
	if s.Think != nil {
		v := *s.Think
		out.Think = &v
	}
	if s.Unattended != nil {
		v := *s.Unattended
		out.Unattended = &v
	}
	return out
}
