package decorate

// 事件寻址装饰器（多会话）：给每条事件盖上会话 ID，并只把焦点会话的内容放进界面。
//
// 为什么在装配根做而不是进内核：会话本身不知道自己「在界面上排第几」，它只知道自己的
// 树；寻址是两个会话共用一个界面才有的概念，属于装配关系。内核因此一行不用改。
//
// 两条装饰器的顺序是硬要求，串反了后果不是性能而是功能：
//
//	scoped（每会话一份） → outputs（通知，全过） → focusGate（只放焦点） → 界面
//
//   - scoped 必须在最内层（离会话最近）：ID 是它盖的，外面的 focusGate 才读得到；
//   - outputs 必须在 focusGate 外侧：后台会话跑完也要发系统通知与语音，那是「这个会话
//     办完了」的事实，不该因为用户当时看的是另一个会话而被吞掉；
//   - focusGate 贴着界面：它挡的正是「转写区里混进别人家的增量」。

import (
	"context"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// Scoped 给经手的事件盖上 id() 现取的会话 ID。
//
// id 是函数不是值：会话的当前 ID 会随切会话变，构造期固定就会把后来的事件全盖成旧 ID。
// 空值原样下传——装配根在会话就绪之前也会发通知，那些不属于任何会话。
func Scoped(next port.Presenter, id func() conversation.ID) port.Presenter {
	return &scopedPresenter{next: next, id: id}
}

type scopedPresenter struct {
	next port.Presenter
	id   func() conversation.ID
}

func (p *scopedPresenter) Emit(ctx context.Context, ev port.Event) error {
	return p.next.Emit(ctx, port.WithSession(ev, p.id()))
}

// FocusGate 只放行焦点会话的事件（非焦点会话的增量不进转写区）。
//
// 放行的两类：事件不带会话 ID（启动提示、插件级通知），以及焦点会话自己的事件。焦点为
// 空（会话尚未就绪、或正处在切换的空档）时一律放行——那道门是为了「别串流」，不是为了
// 在启动期把界面锁成白的。
func FocusGate(next port.Presenter, focus func() conversation.ID) port.Presenter {
	return &focusPresenter{next: next, focus: focus}
}

type focusPresenter struct {
	next  port.Presenter
	focus func() conversation.ID
}

func (p *focusPresenter) Emit(ctx context.Context, ev port.Event) error {
	if id := port.SessionOf(ev); id != "" {
		if cur := p.focus(); cur != "" && id != cur {
			return nil
		}
	}
	return p.next.Emit(ctx, ev)
}
