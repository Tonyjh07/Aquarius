package boot

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/adapter/ctl"
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// confirmBroker 控制台与前端共用的确认中转：一次确认只有一个答案，谁先答谁生效。
// 前端照常弹窗，控制台能列 pending 并批准/拒绝；两边同时答时后到的拿到已解决错误。
type confirmBroker struct {
	mu      sync.Mutex
	next    int
	pending map[string]*pendingConfirm
	events  *ctl.EventLog
}

type confirmReply struct {
	allow   bool
	persist bool
}

type pendingConfirm struct {
	mu       sync.Mutex
	info     ctl.Pending
	reply    chan confirmReply
	answered bool
	answer   port.ConfirmAnswer
}

func newConfirmBroker(events *ctl.EventLog) *confirmBroker {
	return &confirmBroker{pending: map[string]*pendingConfirm{}, events: events}
}

// Confirm 是共享确认入口：登记成 pending、让前端照常展示，并等待任一方作答。
func (b *confirmBroker) Confirm(ctx context.Context, req port.ConfirmRequest,
	show func(context.Context, port.ConfirmRequest) (port.ConfirmAnswer, error)) (port.ConfirmAnswer, error) {
	session, _ := port.SessionIDFrom(ctx)
	b.mu.Lock()
	b.next++
	id := fmt.Sprintf("c%d", b.next)
	p := &pendingConfirm{
		info: ctl.Pending{
			ID: id, Session: string(session), Tool: req.Tool, Target: req.Target,
			Prompt: req.Prompt, CanPersist: req.CanPersist, CreatedAt: time.Now(),
		},
		reply: make(chan confirmReply, 1),
	}
	b.pending[id] = p
	b.mu.Unlock()
	if b.events != nil {
		b.events.Append("confirm_ask", string(session), "", req.Tool, "", req.Prompt)
	}

	childCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	uiCh := make(chan uiConfirmResult, 1)
	if show != nil {
		go func() {
			ans, err := show(childCtx, req)
			uiCh <- uiConfirmResult{ans: ans, err: err}
		}()
	}

	select {
	case rep := <-p.reply:
		cancel() // 控制台已答：同时收起前端那条确认
		persist := rep.allow && rep.persist && req.CanPersist
		return port.ConfirmAnswer{Allow: rep.allow, Persist: persist}, nil
	case r := <-uiCh:
		if r.err != nil {
			b.cancelPending(id)
			return port.ConfirmAnswer{}, r.err
		}
		if b.uiAnswer(id, r.ans) {
			return r.ans, nil
		}
		p.mu.Lock()
		ans := p.answer
		p.mu.Unlock()
		return ans, nil
	case <-ctx.Done():
		b.cancelPending(id)
		return port.ConfirmAnswer{}, ctx.Err()
	}
}

type uiConfirmResult struct {
	ans port.ConfirmAnswer
	err error
}

// Pending 挂起中的确认清单（按创建顺序）。
func (b *confirmBroker) Pending() []ctl.Pending {
	b.mu.Lock()
	out := make([]ctl.Pending, 0, len(b.pending))
	for _, p := range b.pending {
		out = append(out, p.info)
	}
	b.mu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].ID < out[j].ID
		}
		return out[i].CreatedAt.Before(out[j].CreatedAt)
	})
	return out
}

// Count 挂起数量（概览用）。
func (b *confirmBroker) Count() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.pending)
}

// PendingBySession 每个会话当前挂起的确认数（只计有会话归属的条目）。
func (b *confirmBroker) PendingBySession() map[conversation.ID]int {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := map[conversation.ID]int{}
	for _, p := range b.pending {
		if p.info.Session == "" {
			continue
		}
		out[conversation.ID(p.info.Session)]++
	}
	return out
}

// Resolve 从控制台回答一条挂起确认。
func (b *confirmBroker) Resolve(id string, allow, persist bool, _ string) error {
	b.mu.Lock()
	p := b.pending[id]
	if p == nil {
		b.mu.Unlock()
		return errors.New(i18n.Tf("cmd.ctl.err.no_pending", "id", id))
	}
	if allow && persist && !p.info.CanPersist {
		b.mu.Unlock()
		return errors.New(i18n.Tf("cmd.ctl.err.no_persist", "id", id))
	}
	delete(b.pending, id)
	b.mu.Unlock()

	p.mu.Lock()
	if p.answered {
		p.mu.Unlock()
		return errors.New(i18n.Tf("cmd.ctl.err.no_pending", "id", id))
	}
	p.answered = true
	persist = allow && persist && p.info.CanPersist
	ans := port.ConfirmAnswer{Allow: allow, Persist: persist}
	p.answer = ans
	p.mu.Unlock()
	select {
	case p.reply <- confirmReply{allow: allow, persist: persist}:
	default:
	}
	b.appendDone(p.info, allow)
	return nil
}

// uiAnswer 前端先答时撤下 pending；已被控制台答过则返回 false。
func (b *confirmBroker) uiAnswer(id string, ans port.ConfirmAnswer) bool {
	b.mu.Lock()
	p := b.pending[id]
	if p == nil {
		b.mu.Unlock()
		return false
	}
	delete(b.pending, id)
	b.mu.Unlock()
	p.mu.Lock()
	if p.answered {
		p.mu.Unlock()
		return false
	}
	p.answered = true
	p.answer = ans
	p.mu.Unlock()
	b.appendDone(p.info, ans.Allow)
	return true
}

// cancelPending 轮次取消时撤下还没答的确认。
func (b *confirmBroker) cancelPending(id string) {
	b.mu.Lock()
	p := b.pending[id]
	if p == nil {
		b.mu.Unlock()
		return
	}
	delete(b.pending, id)
	b.mu.Unlock()
	p.mu.Lock()
	if p.answered {
		p.mu.Unlock()
		return
	}
	p.answered = true
	p.mu.Unlock()
	if b.events != nil {
		b.events.Append("confirm_done", p.info.Session, "", p.info.Tool, "cancelled", "")
	}
}

func (b *confirmBroker) appendDone(p ctl.Pending, allow bool) {
	if b.events == nil {
		return
	}
	status := "deny"
	if allow {
		status = "allow"
	}
	b.events.Append("confirm_done", p.Session, "", p.Tool, status, "")
}

// ctlFrontend 只改 Confirm：其余面原样委托给真实前端，让控制台与界面共用同一次确认。
type ctlFrontend struct {
	uiFrontend
	broker *confirmBroker
}

func (c ctlFrontend) Confirm(ctx context.Context, req port.ConfirmRequest) (port.ConfirmAnswer, error) {
	return c.broker.Confirm(ctx, req, c.uiFrontend.Confirm)
}

func (w *wiring) toolUI() uiFrontend {
	if w.ctlConfirms == nil {
		return w.ui
	}
	return ctlFrontend{uiFrontend: w.ui, broker: w.ctlConfirms}
}
