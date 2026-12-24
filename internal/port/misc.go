package port

import (
	"context"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
)

// Clock 时间源（测试可注入固定时钟）。
type Clock interface {
	Now() time.Time
}

// IDGen 标识生成器（ULID）；测试可注入确定性实现。
type IDGen interface {
	ConversationID() conversation.ID
	MessageID() conversation.MessageID
	CallID() tool.CallID
}

// Secrets 按名取用密钥；返回值不进会话树、不进上下文、不落日志（§9）。
type Secrets interface {
	Get(ctx context.Context, name string) (string, error)
}

// ModelSecrets 宿主给模型的密钥读写面（SEC-1/D380）：与 Secrets 分家——那条是
// 「库 → 环境变量 → 插件」三级回落，拿它给模型用等于绕过「模型可用」位。
type ModelSecrets interface {
	// GetForModel 只回「存在且开放给模型」的值；不存在与未开放报同一句错，
	// 不回落环境变量。
	GetForModel(ctx context.Context, name string) (string, error)
	// UsableNames 开放给模型的条目名（不含值）。
	UsableNames(ctx context.Context) ([]string, error)
}

// SecretAdmin 模型侧的密钥写面（SEC-7）：只有 secret_put / secret_forget 需要。
//
// 与 ModelSecrets 分家的理由：读面用于替换（job_run / watch_start），
// 写面只在密钥工具里用；窄接口让只读实现（测试替身、插件侧）不必补空方法。
type SecretAdmin interface {
	// PutByModel 新建一条模型自建密钥。只接受 `m/` 前缀，同名即拒（不静默改值）。
	PutByModel(ctx context.Context, name, value string) error
	// ForgetByModel 删除一条模型自建密钥。只接受 `m/` 前缀——模型不能删用户的条目。
	ForgetByModel(ctx context.Context, name string) error
}

// SecretAudit 密钥操作审计（SEC-7）：kind=secret 一行，只有名字与来源，没有值。
type SecretAudit interface {
	Secret(name, source string, ok bool, errMsg string)
}

// PluginSecretAudit 插件密钥命名空间的写删审计（PLGSEC）：只记插件、键名、动作与字节数，
// 不记值；读取不审计。
type PluginSecretAudit interface {
	PluginSecret(plugin, key, action string, bytes int, ok bool, errMsg string)
}
