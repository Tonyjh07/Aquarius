package boot

import (
	"context"
	"errors"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/adapter/httplink"
	"github.com/Tonyjh07/Aquarius/internal/app"
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// doSync 在目标会话自己的 goroutine 里执行一次会话侧动作并等它完成（与轮次串行）。
func (r *sessionRunner) doSync(ctx context.Context, fn func(context.Context) error) error {
	ch := make(chan error, 1)
	if !r.post(runnerOp{fn: func(c context.Context) {
		ch <- fn(c)
	}}) {
		return errors.New(i18n.T("ui.state.buf_full_line"))
	}
	select {
	case err := <-ch:
		return err
	case <-ctx.Done():
		return ctx.Err()
	case <-r.done:
		return errors.New("session runner stopped")
	}
}

// submitSession 把一条输入按会话投递。目标会话无活槽时先打开（从盘上载入），不改变焦点。
func (h *sessionHost) submitSession(ctx context.Context, id conversation.ID, in port.UserInput) error {
	if id == "" {
		return httplink.ErrSessionNotFound
	}
	r, err := h.open(ctx, id)
	if err != nil {
		if errors.Is(err, port.ErrConversationNotFound) {
			return httplink.ErrSessionNotFound
		}
		return err
	}
	in.Session = ""
	if !r.post(runnerOp{in: in}) {
		return httplink.ErrSessionBusy
	}
	return nil
}

// touchParticipant 在目标会话上登记一名参与者（活槽走 doSync 串行落盘，无活槽则载入
// 磁盘会话改元数据写回）。
func (h *sessionHost) touchParticipant(ctx context.Context, id conversation.ID, deviceID, name string) error {
	if deviceID == "" || id == "" {
		return nil
	}
	at := time.Now()
	if r := h.byID(id); r != nil {
		return r.doSync(ctx, func(ctx context.Context) error {
			return r.sess.RecordParticipant(ctx, deviceID, name, at)
		})
	}
	c, err := h.w.store.Load(ctx, id)
	if err != nil {
		if errors.Is(err, port.ErrConversationNotFound) {
			return httplink.ErrSessionNotFound
		}
		return err
	}
	app.TouchParticipant(c, deviceID, name, at)
	if err := h.w.store.Save(ctx, c); err != nil {
		return err
	}
	return nil
}

// detachRunner 把某会话的活槽从登记表摘下（删除会话前用）：若是焦点则清空焦点并发布
// 原子槽；返回被摘下的槽，调用方随后 retire。
func (h *sessionHost) detachRunner(id conversation.ID) *sessionRunner {
	h.mu.Lock()
	r := h.runners[id]
	if r == nil {
		h.mu.Unlock()
		return nil
	}
	delete(h.runners, id)
	if h.focus == r {
		h.focus = nil
		for _, other := range h.runners {
			h.focus = other
			break
		}
	}
	h.mu.Unlock()
	h.publishFocus()
	return r
}

// cancelSession 请求停止目标会话当前这一轮；返回是否确实有轮在跑。
func (h *sessionHost) cancelSession(ctx context.Context, id conversation.ID, client httplink.ClientRef) (bool, error) {
	r := h.byID(id)
	if r == nil {
		if _, err := h.w.store.Load(ctx, id); err != nil {
			if errors.Is(err, port.ErrConversationNotFound) {
				return false, httplink.ErrSessionNotFound
			}
			return false, err
		}
		return false, nil
	}
	was := r.busy()
	r.abort()
	return was, nil
}
