package port

import (
	"context"
	"sync/atomic"
)

// plugin_inbound.go 插件入站面的消费侧契约（PLGIN）：app 只认这些中性形状，
// 具体插件实例由装配根的适配器按启用序投影过来（pluginapi 类型不越过本边界）。
//
// 三条既定口径（D420）：来源由宿主盖章（不在此出现）；内容 Trust 按条声明；
// Trigger 由调用方覆盖。这些类型只负责「把插件贡献交给 app」。

// InboundAttachment 附件概要：改写面只看名字、类型与大小，不给字节。
type InboundAttachment struct {
	Name string
	MIME string
	Size int64
}

// InboundPromptSection 一段静态 system 贡献（插件声明 title + 正文）。
type InboundPromptSection struct {
	Title string
	Text  string
}

// InboundPromptNote 一条每请求尾注：Trust 决定投影是否套数据围栏。
type InboundPromptNote struct {
	Text  string
	Trust TrustLevel
}

// InboundPromptInfo 装配时给贡献者的最小上下文。
type InboundPromptInfo struct {
	Request  int
	Tools    bool
	LastUser string
}

// InboundInput 一个输入改写器（插件实现经适配器转来）。
type InboundInput interface {
	TransformInput(ctx context.Context, text string, atts []InboundAttachment) (string, error)
}

// NamedInboundInput 带插件名的改写器：器顺序即链序，名字用于审计与溯源。
type NamedInboundInput struct {
	Plugin string
	Fn     InboundInput
}

// InboundPrompt 一个提示词贡献者。
type InboundPrompt interface {
	PromptSections(ctx context.Context) []InboundPromptSection
	PromptNotes(ctx context.Context, info InboundPromptInfo) []InboundPromptNote
}

// NamedInboundPrompt 带插件名的提示词贡献者（按拓扑序 + 启用序）。
type NamedInboundPrompt struct {
	Plugin string
	Fn     InboundPrompt
}

// PluginInbound 装配根给 app 的插件入站视图：每次调用现查当前启用的插件，
// 启停与静音（config `plugins.<name>.inbound_muted`）即时生效。
type PluginInbound interface {
	// Inputs 按硬依赖拓扑序 + 启用序给出已启用、未静音 input 通道的改写器。
	Inputs() []NamedInboundInput
	// Prompts 按同序给出已启用、未静音 prompt 通道的贡献者。
	Prompts() []NamedInboundPrompt
	// MutedPrompts 被逐插件静音关掉 prompt 通道的插件名（/context 展示用）。
	MutedPrompts() []string
}

// ---------- 轮次作用域（插件注入每轮配额用） ----------

type turnScopeKey struct{}

// turnScope 一次 Agent.Run 的轮次计数：工具调用 ctx 派生自 Run 的 ctx，插件注入回调
// 借此知道「当前是第几轮」，按轮计每插件 ≤8 条配额。
type turnScope struct{ n atomic.Int64 }

// WithTurnScope 在 ctx 上挂一个轮次作用域（Agent.Run 起点调一次）。
func WithTurnScope(ctx context.Context) context.Context {
	if _, ok := ctx.Value(turnScopeKey{}).(*turnScope); ok {
		return ctx
	}
	return context.WithValue(ctx, turnScopeKey{}, &turnScope{})
}

// AdvanceTurn 进入下一轮（从 1 开始）。
func AdvanceTurn(ctx context.Context) {
	if ts, ok := ctx.Value(turnScopeKey{}).(*turnScope); ok {
		ts.n.Add(1)
	}
}

// TurnOf 当前轮次（1 起）；没有作用域时 ok=false（外部/后台调用只受分钟配额）。
func TurnOf(ctx context.Context) (int, bool) {
	ts, ok := ctx.Value(turnScopeKey{}).(*turnScope)
	if !ok {
		return 0, false
	}
	n := int(ts.n.Load())
	if n <= 0 {
		return 0, false
	}
	return n, true
}
