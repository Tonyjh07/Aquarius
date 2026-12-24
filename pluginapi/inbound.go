package pluginapi

import "context"

// inbound.go 插件入站四通道（PLGIN）：输入改写、提示词贡献、注入与发信号。
//
// 三条分工照 D420（§5.4）：Source 由宿主按插件身份盖章、入参里没有；内容的 Trust 由
// 生产者按条声明（缺省 external）；Trigger 可选覆盖（插件来源缺省 false）。
// 兼容承诺：本文件只增不改；改字段语义或签名要开 v2。

// Trust 内容类别：决定这条内容在模型眼里是宿主事实还是外部数据（D170 投影）。
// 零值按 external 处理——忘声明时被当成数据，而不是反过来。
// 兼容承诺：改取值会破坏投影与插件声明的转换。
type Trust string

const (
	// TrustExternal 外部内容（缺省）：投影为 user 并套数据围栏。
	TrustExternal Trust = "external"
	// TrustHost 宿主事实：按宿主事实投影，不套围栏。
	TrustHost Trust = "host"
)

// Delivery 注入投递档位（INJECT）：空 = 按来源默认。
// 兼容承诺：改取值会破坏注入队列的转换。
type Delivery string

const (
	// DeliveryQueue 轮末落节点。
	DeliveryQueue Delivery = "queue"
	// DeliverySteer 下一次模型请求边界插入当前轮。
	DeliverySteer Delivery = "steer"
)

// InputTransformer 用户输入改写面（Provides 声明 "input"）。同步、提交前：
// 只拿到这一条文本与附件概要，不给会话历史与助手输出。
// 兼容承诺：改方法签名会破坏实现该面的插件与宿主调用点。
type InputTransformer interface {
	// Transform 返回改写后的草稿；返回原样 = 不改，返回空文本或错误 = 该步不改。
	Transform(ctx context.Context, in InputDraft) (InputDraft, error)
}

// InputDraft 一条待提交的用户输入草稿（文本 + 附件概要，不给字节）。
// 兼容承诺：改字段会破坏输入改写插件与宿主的转换。
type InputDraft struct {
	Text  string
	Parts []InputAttachment
}

// InputAttachment 附件概要：只看名字、类型与大小。
// 兼容承诺：改字段会破坏输入改写插件的转换。
type InputAttachment struct {
	Name string
	MIME string
	Size int64
}

// PromptContributor 提示词贡献面（Provides 声明 "prompt"），装配请求时同步调用。
// 兼容承诺：改方法集会破坏实现该面的插件与装配点。
type PromptContributor interface {
	// Sections 静态 system 段：并入前缀区、排在 persona 之后，不套围栏。
	Sections(ctx context.Context) []PromptSection
	// Notes 每请求临时尾注：排在缓存断点之后，按条声明 Trust（缺省 external）。
	Notes(ctx context.Context, info PromptInfo) []PromptNote
}

// PromptSection 一段静态 system 贡献：每个请求重算，内容变化会顶掉缓存前缀。
// 兼容承诺：改字段会破坏提示词贡献插件与装配点。
type PromptSection struct {
	Title string
	Text  string
}

// PromptNote 一条每请求尾注（不落树、不进水位）。
// 兼容承诺：改字段会破坏提示词贡献插件与装配点。
type PromptNote struct {
	Text  string
	Trust Trust
}

// PromptInfo 装配时给贡献者的最小上下文：当前是第几次请求、这轮是否带工具、
// 最近一条用户输入。不给历史与助手输出。
// 兼容承诺：改字段会破坏提示词贡献插件与装配点。
type PromptInfo struct {
	Request  int
	Tools    bool
	LastUser string
}

// Injector 注入消息扩展（Host 可选扩展，Manifest.Inbound 声明 "inject"）。
// 兼容承诺：改方法签名会破坏断言使用与宿主实现。
type Injector interface {
	Inject(ctx context.Context, in Injection) error
}

// Injection 一条插件注入。Source 由宿主盖章为 plugin:<name>；Trust 与 Trigger 按条声明。
// Session 2.0 起用于按会话名定向，1.8 留空并取 ctx 里的会话。
// 兼容承诺：改字段会破坏注入插件与宿主转换。
type Injection struct {
	Text     string
	Delivery Delivery
	Trust    Trust
	Trigger  *bool
	Session  string
}

// SignalEmitter 发信号扩展（Host 可选扩展，Manifest.Inbound 声明 "signal"）。
// 兼容承诺：改方法签名会破坏断言使用与宿主实现。
type SignalEmitter interface {
	Emit(ctx context.Context, sig Signal) error
}

// Signal 一条插件信号：Topic 必须在 plugin.<name>.<topic> 命名空间内。
// 兼容承诺：改字段会破坏发信号插件与宿主转换。
type Signal struct {
	Topic   string
	Payload string
	Trust   Trust
	Trigger *bool
}
