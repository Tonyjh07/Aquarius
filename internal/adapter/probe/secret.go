package probe

import (
	"context"

	"github.com/Tonyjh07/Aquarius/internal/domain/secretref"
)

// resolveCommand 把命令行的密钥引用换成真值，返回交给 shell 的副本与环境变量。
//
// 替换点放在这里（SEC-5）而不是 watch_start：WatchSpec.Target 全程只存占位符，
// 所以 watch_list、命中报告与重启后的对账都只见名字。每次取样都重新解析，密钥
// 轮换后下一次取样就用新值——观察器可能跑几小时，缓存到声明那一刻等于让轮换失效。
//
// 只处理 kind=command：文件与 HTTP 的 target 不是 shell 行，写在那里的 @@ 序列
// 只是普通文本，不该被当成引用。
func (p *Prober) resolveCommand(ctx context.Context, command string) (string, map[string]string, error) {
	if !secretref.HasRef(command) {
		// 没有引用就逐字节保持原样，也不读库（绝大多数取样走这条路）。
		return command, nil, nil
	}
	r, err := secretref.ResolveLine(ctx, command, secretref.PlatformStyle(), p.getter())
	if err != nil {
		return "", nil, err // 已点名到具体密钥与原因，整条取样失败
	}
	return r.Text, r.Env, nil
}

// getter 模型侧取值。nil 库 = 取值一律失败（引用报「用不了」，其余取样照常）。
func (p *Prober) getter() secretref.Getter {
	if p.Secrets == nil {
		return nil
	}
	return p.Secrets.GetForModel
}
