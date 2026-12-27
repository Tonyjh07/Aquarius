package boot

import (
	"context"
	"errors"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/adapter/ctl"
	"github.com/Tonyjh07/Aquarius/internal/adapter/uicommon"
	"github.com/Tonyjh07/Aquarius/internal/app"
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// ctlBackend 把控制面协议接到装配根已有的会话、确认与事件链路上。
type ctlBackend struct {
	w *wiring
}

var _ ctl.Backend = (*ctlBackend)(nil)

func (b *ctlBackend) Status(ctx context.Context) (ctl.Status, error) {
	w := b.w
	st := ctl.Status{
		Version: versionOrDev(w.version),
		Role:    w.role.roleName(),
		Profile: w.profileName,
		Level:   w.focusLevel().String(),
	}
	if w.ctlEvents != nil {
		st.Cursor = w.ctlEvents.Cursor()
	}
	if w.ctlConfirms != nil {
		st.Pending = w.ctlConfirms.Count()
	}
	if w.ctlServer != nil {
		st.Socket = w.ctlServer.Path()
	}
	if w.store != nil {
		if sums, err := w.store.List(ctx); err == nil {
			st.Sessions = len(sums)
		}
	}
	if a := w.agentPtr.Load(); a != nil {
		st.Model = a.CurrentModel()
	}
	if r := w.sessHost.focusRunner(); r != nil {
		st.Session = string(r.sess.LiveID())
		st.Busy = r.busy()
		st.Title = r.sess.Facts().Title
	}
	return st, nil
}

func (b *ctlBackend) Sessions(ctx context.Context) (ctl.SessionsResult, error) {
	w := b.w
	sums, err := w.store.List(ctx)
	if err != nil {
		return ctl.SessionsResult{}, err
	}
	focus := w.sessHost.focusRunner()
	current := ""
	busy := map[conversation.ID]bool{}
	if focus != nil {
		current = string(focus.sess.LiveID())
	}
	for _, r := range w.sessHost.snapshot() {
		if r.busy() {
			busy[r.sess.LiveID()] = true
		}
	}
	out := ctl.SessionsResult{Current: current, Sessions: make([]ctl.SessionInfo, 0, len(sums))}
	for _, sm := range sums {
		out.Sessions = append(out.Sessions, ctl.SessionInfo{
			ID: string(sm.ID), Title: sm.Title, Messages: sm.MessageN,
			UpdatedAt: sm.UpdatedAt, Current: string(sm.ID) == current, Busy: busy[sm.ID],
		})
	}
	return out, nil
}

func (b *ctlBackend) Session(ctx context.Context, idText string) (ctl.SessionResult, error) {
	w := b.w
	cur := ""
	if r := w.sessHost.focusRunner(); r != nil {
		cur = string(r.sess.LiveID())
	}
	idText = strings.TrimSpace(idText)
	var id conversation.ID
	if idText == "" {
		if cur == "" {
			return ctl.SessionResult{}, errors.New(i18n.T("mode.err.no_session"))
		}
		id = conversation.ID(cur)
	} else {
		resolved, err := app.ResolveConversationID(ctx, w.store, conversation.ID(cur), idText)
		if err != nil {
			return ctl.SessionResult{}, err
		}
		id = resolved
	}
	sums, err := w.store.List(ctx)
	if err != nil {
		return ctl.SessionResult{}, err
	}
	var out ctl.SessionResult
	found := false
	for _, sm := range sums {
		if sm.ID == id {
			out.SessionInfo = ctl.SessionInfo{
				ID: string(sm.ID), Title: sm.Title, Messages: sm.MessageN, UpdatedAt: sm.UpdatedAt,
				Current: string(sm.ID) == cur,
			}
			found = true
			break
		}
	}
	if !found {
		return ctl.SessionResult{}, errors.New(i18n.Tf("cmd.ctl.err.session_not_found", "id", idText))
	}
	if out.Current {
		out.Model = w.focusModel()
		out.Level = w.focusLevel().String()
		if s := w.sessPtr.Load(); s != nil {
			facts := s.Facts()
			out.ContextTokens, out.ContextMax = facts.CtxTokens, facts.CtxMax
			out.Title = facts.Title
		}
		if r, _ := b.runnerFor(string(id)); r != nil {
			out.Busy = r.busy()
		}
	}
	return out, nil
}

func (b *ctlBackend) Pending(context.Context) (ctl.PendingResult, error) {
	items := []ctl.Pending{}
	if b.w.ctlConfirms != nil {
		items = b.w.ctlConfirms.Pending()
	}
	return ctl.PendingResult{Pending: items}, nil
}

func (b *ctlBackend) Confirm(_ context.Context, id string, persist bool) error {
	return b.w.ctlConfirms.Resolve(id, true, persist, "")
}

func (b *ctlBackend) Deny(_ context.Context, id, reason string) error {
	return b.w.ctlConfirms.Resolve(id, false, false, reason)
}

func (b *ctlBackend) Send(ctx context.Context, text string) (ctl.SendResult, error) {
	return b.enqueue(ctx, uicommon.ParseInput(text))
}

func (b *ctlBackend) Goal(ctx context.Context, text string) (ctl.SendResult, error) {
	return b.namedCommand(ctx, "goal", text)
}

func (b *ctlBackend) Agent(ctx context.Context, text string) (ctl.SendResult, error) {
	return b.namedCommand(ctx, "agent", text)
}

// Task 主动任务管理动词组：把协议参数折成 /task 子命令参数，复用任务服务的解析与输出。
func (b *ctlBackend) Task(ctx context.Context, a ctl.Args) (string, error) {
	sub := strings.ToLower(strings.TrimSpace(a.Sub))
	if sub == "" {
		return "", errors.New(i18n.T("usage.task"))
	}
	args := []string{sub}
	if id := strings.TrimSpace(a.ID); id != "" {
		args = append(args, id)
	}
	if a.DryRun {
		args = append(args, "--dry-run")
	}
	if s := strings.TrimSpace(a.Session); s != "" {
		args = append(args, "--session", s)
	}
	if a.Limit > 0 {
		args = append(args, "--limit", strconv.Itoa(a.Limit))
	}
	return (taskAdminProxy{w: b.w}).Exec(ctx, args)
}

func (b *ctlBackend) namedCommand(ctx context.Context, name, text string) (ctl.SendResult, error) {
	r := b.w.sessHost.focusRunner()
	if r == nil {
		return ctl.SendResult{}, errors.New(i18n.T("mode.err.no_session"))
	}
	found := false
	for _, c := range r.sess.Commands() {
		for _, n := range c.Names {
			if n == name {
				found = true
				break
			}
		}
		if found {
			break
		}
	}
	if !found {
		return ctl.SendResult{}, errors.New(i18n.Tf("cmd.ctl.err.unsupported_cmd", "cmd", "/"+name))
	}
	return b.enqueue(ctx, uicommon.ParseInput("/"+name+" "+text))
}

func (b *ctlBackend) enqueue(ctx context.Context, in port.UserInput) (ctl.SendResult, error) {
	w := b.w
	r := w.sessHost.focusRunner()
	if r == nil {
		return ctl.SendResult{}, errors.New(i18n.T("mode.err.no_session"))
	}
	ahead := len(r.in)
	if r.busy() {
		ahead++
	}
	if err := w.sessHost.route(ctx, in); err != nil {
		return ctl.SendResult{}, err
	}
	return ctl.SendResult{Delivered: true, Queued: ahead + 1, Session: string(r.sess.LiveID())}, nil
}

func (b *ctlBackend) Cancel(_ context.Context, id string) (ctl.CancelResult, error) {
	r, err := b.runnerFor(id)
	if err != nil {
		return ctl.CancelResult{}, err
	}
	was := r.busy()
	r.abort()
	if was {
		b.w.silence()
	}
	return ctl.CancelResult{Session: string(r.sess.LiveID()), Cancelled: was}, nil
}

// runnerFor 按全 id 或唯一前缀找活槽；空 id 取焦点槽。
func (b *ctlBackend) runnerFor(id string) (*sessionRunner, error) {
	h := b.w.sessHost
	id = strings.TrimSpace(id)
	if id == "" {
		r := h.focusRunner()
		if r == nil {
			return nil, errors.New(i18n.T("mode.err.no_session"))
		}
		return r, nil
	}
	if r := h.byID(conversation.ID(id)); r != nil {
		return r, nil
	}
	var hit *sessionRunner
	for _, r := range h.snapshot() {
		if strings.HasPrefix(string(r.sess.LiveID()), id) {
			if hit != nil {
				return nil, errors.New(i18n.Tf("cmd.ctl.err.session_ambiguous", "id", id))
			}
			hit = r
		}
	}
	if hit == nil {
		return nil, errors.New(i18n.Tf("cmd.ctl.err.session_not_found", "id", id))
	}
	return hit, nil
}

func (b *ctlBackend) Reload(ctx context.Context) (ctl.ReloadResult, error) {
	w := b.w
	admin := pluginAdminAll{
		mcp: hostAdmin{h: w.host, auditPath: filepath.Join(w.profileDir, "audit.log")},
		t1:  tierOneAdmin{w: w},
	}
	msg, err := admin.Reload(ctx)
	if err != nil {
		return ctl.ReloadResult{}, err
	}
	return ctl.ReloadResult{Message: msg}, nil
}

func (b *ctlBackend) Stop(context.Context) (ctl.StopResult, error) {
	b.w.sessHost.quit()
	return ctl.StopResult{Stopping: true}, nil
}

func (b *ctlBackend) Events(ctx context.Context, since uint64, wait time.Duration) (ctl.EventsResult, error) {
	if b.w.ctlEvents == nil {
		return ctl.EventsResult{}, nil
	}
	return b.w.ctlEvents.Since(ctx, since, wait), nil
}

func (b *ctlBackend) Quota(context.Context) (ctl.QuotaResult, error) {
	s := b.w.sessPtr.Load()
	if s == nil {
		return ctl.QuotaResult{}, errors.New(i18n.T("mode.err.no_session"))
	}
	f := s.Facts()
	return ctl.QuotaResult{
		ContextTokens: f.CtxTokens, ContextMax: f.CtxMax, Exact: f.CtxExact,
		SumIn: f.SumIn, SumOut: f.SumOut, LastIn: f.LastIn, LastOut: f.LastOut,
	}, nil
}

func (b *ctlBackend) Env(context.Context) (ctl.EnvResult, error) {
	w := b.w
	out := ctl.EnvResult{
		Version: versionOrDev(w.version), GOOS: runtime.GOOS, GOARCH: runtime.GOARCH,
		Profile: w.profileName, DataDir: w.profileDir,
	}
	if w.ctlServer != nil {
		out.Socket = w.ctlServer.Path()
	}
	return out, nil
}

func (w *wiring) focusModel() string {
	if a := w.agentPtr.Load(); a != nil {
		return a.CurrentModel()
	}
	return ""
}

func versionOrDev(v string) string {
	if strings.TrimSpace(v) == "" {
		return "dev"
	}
	return v
}
