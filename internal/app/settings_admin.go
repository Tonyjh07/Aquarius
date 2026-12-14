package app

import (
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/domain/perm"
)

// 命令面用到的四个具名端口（P2-4）：原先都是 SessionDeps 上的匿名回调，调用点
// 只有一两处，但每个都带着「nil 时这条命令报什么错」的隐含契约。收成接口后，
// 判断变成 `if s.x == nil` 一处、实现由装配根一次性提供，而不是散在每条命令里。

// PermissionSettings 权限面的**部署级**写回：改的是 config 里 `permissions` 那一段，
// 影响的是「之后新建的会话继承什么」。
//
// 会话级的那一半不在这个接口上：档位与无人值守都是会话设置的一项，生效值由 Session
// 自己留着（applyResolved → s.eff，读取见 LevelNow / UnattendedNow）。接口留着是因为
// 它是「权限面已接线」的标志（两个命令在没接线时报错），也留了部署那一层的落点。
type PermissionSettings interface {
	// PersistUnattended 把开关写回 config（新的部署默认值）。
	PersistUnattended(on bool) error
	// PersistLevel 把权限等级写回 config（新的部署默认档）。
	PersistLevel(level perm.Level) error
}

// SessionAudit 会话级设置的留痕（CFGSC）：kind=session，一行一个字段。
//
// 为什么不复用 config 的写回路径记这一笔：那条路径记的是「部署级配置被改了」，而这里
// 记的是「某个会话的档位被调宽了」——事后要回答的问题不同，能查到的字段也不同。
// 值只有档位、模型名、阈值这类设置项，不含消息内容、不含凭证。
type SessionAudit interface {
	SessionSetting(sessionID, field, oldValue, newValue, actor, client string)
}

// WatcherCanceller 撤销某会话的后台任务观察者（D262）：**删除会话与关停**时调用。
// 切换会话不再撤销——报告按归属异地送达，不随焦点丢弃（D261）。未接线时跳过
// （测试或未接轮询器的装配）。
type WatcherCanceller interface {
	CancelSession(id conversation.ID)
}

// MemoryOpener 用系统编辑器打开记忆文档（D24）：返回实际打开的路径。
// 未接线时 `/memory` 报「未配置记忆编辑器」。
type MemoryOpener interface {
	Open(name string) (string, error)
}
