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
