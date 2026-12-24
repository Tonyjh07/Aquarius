package pluginapi

import (
	"context"
	"io"
)

// host.go Host：插件可用的全部内核服务（plugin-guide.md §5）。
//
// 刻意少给：每个方法都是内核要长期背的兼容债。首发八项，往后只加独立接口
// （插件对 Host 句柄做 type assertion），不扩本接口——扩了会破坏所有实现方。
//
// 兼容承诺：改本接口的方法集会破坏宿主与全部 Tier-1 插件的编译。
type Host interface {
	// Logger 运行日志出口（内核一处写出，D276）。插件不自开日志文件。
	Logger() Logger
	// Secrets 按名解析 secret:<name>；只解析、不存储，明文不落到插件自己的落盘面。
	Secrets() SecretResolver
	// Blobs 内容寻址附件库：与内核共享去重语义，插件拿不到裸文件路径。
	Blobs() BlobStore
	// DataDir 插件私有持久目录（随 profile，跨重启存活）。库、索引、游标、迁移快照
	// 这类必须活过本次运行的东西放这里；内核不清理、不读内容、不做备份——换布局、
	// 搬库、删库都是插件自己的事（D341）。空串 = 宿主没给持久目录，插件应退化为不留存。
	DataDir() string
	// WorkDir 插件私有临时目录（随 profile，关机清理）。同一实例内稳定。放中间产物、
	// 解包目录这类丢了能再算的东西；要活过重启的放 DataDir，别指望这里（D341）。
	WorkDir() string
	// Locale 内核当前界面语言（"zh" / "en"），词表与 Manifest.Locales 相同。
	// 插件按它挑自己那份文案；本插件没带这个语种就退回自己的缺省。整次运行内不变
	// （D275），所以是值不是访问器。空串 = 宿主没给，同样按缺省处理。
	Locale() string
	// Confirm 走内核确认链：权限矩阵、审计与无人值守语义都罩在这里。
	// 需要用户确认的动作必须走这里，插件自造确认 UI 不算数（§9 规则 4）。
	//
	// ctx 与供给面方法同一个：取消时确认链一并收工（插件不必自己拼超时）。传 nil 会被
	// 宿主当 background——但那是调用方的错，别依赖。
	Confirm(ctx context.Context, req ConfirmRequest) (ConfirmAnswer, error)
	// Notify 用户通知出口（系统通知）。消息流内的轻量提示见 NoticePoster。
	Notify(level, text string)
}

// NoticePoster Host 的可选扩展：把轻量提示放进消息流，而不是弹系统通知。
// 用法是对 Host 句柄做 type assertion —— 宿主没实现时插件退回 Notify 的语义。
// 兼容承诺：改本接口会破坏已实现它的宿主与断言使用它的插件。
type NoticePoster interface {
	PostNotice(level, text string)
}

// ContextNoticePoster Host 的可选扩展：带会话 ctx 的消息流内联提示（旧 NoticePoster
// 保留，无会话上下文）。宿主从 ctx 读会话身份（SessionFrom）：有会话投该会话，无会话
// 按插件级提示投全局；来源由宿主标注为 plugin:<name>。宿主未接线时静默。
// 兼容承诺：改本接口会破坏已实现它的宿主与断言使用它的插件。
type ContextNoticePoster interface {
	PostNoticeContext(ctx context.Context, level, text string)
}

// ViewRefresher Host 的可选扩展：插件后台状态变化时请求宿主重新拉取已打开的本插件
// 面板帧。viewID 是本插件声明的视图 ID；窗口未开或视图未知忽略；多次请求合并到下一帧。
// 跨插件不生效（请求只归属本插件的视图）。
// 兼容承诺：改本接口会破坏已实现它的宿主与断言使用它的插件。
type ViewRefresher interface {
	RefreshView(viewID string)
}

// LogLevel 日志档位（与内核四档一致）。取值词表冻结，新增只追加常量。
// 兼容承诺：改取值会破坏宿主的日志落盘解析与既有插件的过滤逻辑。
type LogLevel string

const (
	LogDebug LogLevel = "debug"
	LogInfo  LogLevel = "info"
	LogWarn  LogLevel = "warn"
	LogError LogLevel = "error"
)

// Logger 插件日志出口。五段里的「上下文」由宿主填成 plugin:<name>，插件改不了——
// 日志按来源归组靠这一格，插件自填会毁掉归组。
//
// event（发生了什么）与 act（当场怎么处置）由插件自写句子：插件文案不进内核文案表
// （§6 纪律 2），宿主只负责落盘格式。kv 是「名, 值」成对，名用固定英文标识。
//
// 兼容承诺：改方法签名会破坏宿主实现与全部调用日志的插件。
type Logger interface {
	Log(level LogLevel, event, act string, kv ...any)
}

// SecretResolver 按名解析密钥。名字来自配置里的 secret:<name> 引用；解析失败要
// 返回错误，不要返回空串兼作失败（空串可能是合法的密钥值）。
//
// 兼容承诺：改方法签名会破坏宿主的密钥实现与凭证插件。
type SecretResolver interface {
	Resolve(ctx context.Context, name string) (string, error)
}

// SecretStore Host 的可选扩展：插件按自己的命名空间读写删少量私有凭据（如 OAuth 令牌、
// 临时会话）。命名空间由宿主按插件身份绑定，插件不能选择或越过。键名限
// [A-Za-z0-9._-]{1,64}；单值 ≤16KiB，每插件至多 64 条；找不到返回错误而不是空串。
// 与 Host.Secrets / SecretProvider 是两条路径：这里读写不到内核密钥与其他插件，也没有
// 环境变量回落；内核的 secret:<name> 引用同样不读本命名空间。写入与删除由宿主记审计，
// 只记键名与字节数，不记值。宿主没接密钥库时断言可能落空或调用返回不可用错误。
//
// 兼容承诺：改本接口会破坏已实现它的宿主与断言使用它的插件。
type SecretStore interface {
	// Get 取本插件命名空间下 key 的值；不存在或 store 不可用返回错误。
	Get(ctx context.Context, key string) (string, error)
	// Put 写入或覆盖本插件命名空间下的一条值；空值与超限拒绝。
	Put(ctx context.Context, key, value string) error
	// Delete 删除本插件命名空间下的一条值；不存在返回错误。
	Delete(ctx context.Context, key string) error
}

// BlobStore 内容寻址附件库。同一份字节只存一份；插件得到的是 BlobRef，不是路径。
//
// 没有 GC：清扫的 keep 集来自会话树，插件交上来的 keep 会把别人引用的字节删掉
// （§3.1 映射表）。插件只管写自己产出的字节。
//
// 兼容承诺：改方法集或参数会破坏产图、产音频与读附件的插件。
type BlobStore interface {
	// Put 存一段字节，返回内容寻址引用；同内容重复 Put 得到同一个引用。
	Put(ctx context.Context, r io.Reader, mime, name string) (BlobRef, error)
	// Get 取回字节，调用方负责 Close。
	Get(ctx context.Context, ref BlobRef) (io.ReadCloser, error)
	// Stat 判断引用是否还在库里（不存在返回 false，不是错误）。
	Stat(ctx context.Context, ref BlobRef) (bool, error)
}
