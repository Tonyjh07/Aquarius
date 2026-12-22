package boot

import (
	"context"
	"fmt"
	"slices"
	"sync"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// outputsPresenter 输出扇出装饰器（D28/D14）：包住实际 UI，Emit 透传后对
// 已提交的 assistant 回答逐个调 OutputAdapter.Deliver——失败只记日志、不打断
// 主流程（§5.7/§7.2）。app 与 UI 适配器均不感知输出器。
// outs 可运行期增删（插件输出器按名挂载，D356）：Deliver 在前端 goroutine、
// 启停在设置窗 goroutine，互斥保护。
type outputsPresenter struct {
	inner port.Presenter
	mu    sync.Mutex
	outs  []port.OutputAdapter
	log   func(error) // 记日志（nil = 丢弃）
}

func (p *outputsPresenter) Emit(ctx context.Context, ev port.Event) error {
	if err := p.inner.Emit(ctx, ev); err != nil {
		return err
	}
	p.mu.Lock()
	outs := p.outs
	p.mu.Unlock()
	if len(outs) == 0 {
		return nil
	}
	ce, ok := ev.(port.CommittedEvent)
	if !ok || ce.Message.Role != conversation.RoleAssistant || ce.Message.Outcome != conversation.OutcomeDone {
		return nil
	}
	// 带上会话 ID：通知按它让「点击回到该会话」（D415）。
	req := port.OutputRequest{Session: ce.Session, Message: ce.Message, Parts: ce.Message.Content}
	for _, out := range outs {
		if err := out.Deliver(ctx, req); err != nil && p.log != nil {
			p.log(fmt.Errorf("%s: %w", i18n.Tf("cmd.asm.err.output_deliver", "name", out.Name()), err))
		}
	}
	return nil
}

// AddOutput 挂一个输出器（重复名先摘后挂）。
func (p *outputsPresenter) AddOutput(out port.OutputAdapter) {
	p.RemoveOutput(out.Name())
	p.mu.Lock()
	defer p.mu.Unlock()
	p.outs = append(p.outs, out)
}

// RemoveOutput 按名摘除；返回是否摘到了。
func (p *outputsPresenter) RemoveOutput(name string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i, out := range p.outs {
		if out.Name() == name {
			p.outs = slices.Delete(p.outs, i, i+1)
			return true
		}
	}
	return false
}

// desktopNotifierFrom 从当前界面取进程内系统通知能力（D415）：只有实现 port.Notifier
// 且当前平台支持的前端才挂通知输出器；测试可替换本函数注入假通知器（避免 e2e 真弹气泡）。
var desktopNotifierFrom = func(ui uiFrontend) port.Notifier {
	n, _ := ui.(port.Notifier)
	return n
}
