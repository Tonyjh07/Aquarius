package boot

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/adapter/decorate"
	"github.com/Tonyjh07/Aquarius/internal/adapter/httplink"
	"github.com/Tonyjh07/Aquarius/internal/app"
	"github.com/Tonyjh07/Aquarius/internal/boot/logging"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
	"github.com/Tonyjh07/Aquarius/internal/port/wire"
)

// serverBackend 服务器角色对 httplink.Backend 的实现：把按会话的读写、管理与投递
// 落到 sessionHost / store，并记归属审计。
type serverBackend struct{ w *wiring }

var _ httplink.Backend = (*serverBackend)(nil)

func (b *serverBackend) host() *sessionHost {
	if h := b.w.sessHostPtr.Load(); h != nil {
		return h
	}
	return b.w.sessHost
}

func backendErr(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, port.ErrConversationNotFound) {
		return fmt.Errorf("%w: %v", httplink.ErrSessionNotFound, err)
	}
	return err
}

func participantsOf(c *conversation.Conversation) []httplink.ParticipantInfo {
	if c == nil || len(c.Participants) == 0 {
		return nil
	}
	out := make([]httplink.ParticipantInfo, 0, len(c.Participants))
	for _, p := range c.Participants {
		out = append(out, httplink.ParticipantInfo{
			DeviceID: p.DeviceID, Name: p.Name, FirstSeen: p.FirstSeen, LastSeen: p.LastSeen,
		})
	}
	return out
}

func (b *serverBackend) load(ctx context.Context, session conversation.ID) (*conversation.Conversation, error) {
	if session == "" {
		return nil, httplink.ErrSessionNotFound
	}
	c, err := b.w.store.Load(ctx, session)
	if err != nil {
		return nil, backendErr(err)
	}
	return c, nil
}

func (b *serverBackend) defaultSession(ctx context.Context) (conversation.ID, error) {
	if h := b.host(); h != nil {
		if id, _ := h.activities(); id != "" {
			return id, nil
		}
	}
	sums, err := b.w.store.List(ctx)
	if err != nil {
		return "", err
	}
	if len(sums) == 0 {
		return "", httplink.ErrSessionNotFound
	}
	return sums[0].ID, nil
}

func (b *serverBackend) Snapshot(ctx context.Context, session conversation.ID) (httplink.SnapshotData, error) {
	if session == "" {
		id, err := b.defaultSession(ctx)
		if err != nil {
			return httplink.SnapshotData{}, err
		}
		session = id
	}
	c, err := b.load(ctx, session)
	if err != nil {
		return httplink.SnapshotData{}, err
	}
	visible := app.VisibleMessages(c)
	msgs := make([]wire.Message, 0, len(visible))
	for _, m := range visible {
		msgs = append(msgs, wire.ProjectMessage(m))
	}
	start := 0
	if len(msgs) > 40 {
		start = len(msgs) - 40
	}
	msgs = msgs[start:]
	var before string
	hasMore := start > 0
	if hasMore && len(msgs) > 0 {
		before = msgs[0].ID
	}
	out := httplink.SnapshotData{
		Session:      session,
		Messages:     msgs,
		Before:       before,
		HasMore:      hasMore,
		Participants: participantsOf(c),
		Env:          b.envState(c, session),
	}
	if h := b.host(); h != nil {
		if r := h.byID(session); r != nil {
			out.Status = b.statusForRunner(r)
			out.Settings = settingsFromEffective(r.sess.EffectiveSettings())
			return out, nil
		}
	}
	out.Settings = settingsFromConv(c)
	out.Status = b.statusForConv(c)
	return out, nil
}

// envState 组装会话环境视图（SRV4b）：无环境子系统返回 nil（全量端本地模式快照不变）。
func (b *serverBackend) envState(c *conversation.Conversation, session conversation.ID) *wire.EnvState {
	if b.w.envHub == nil {
		return nil
	}
	st := &wire.EnvState{Chosen: c.EnvChosen}
	if h := b.host(); h != nil {
		if r := h.byID(session); r != nil {
			if bnd, ok := r.sess.EnvBindingSnapshot(); ok {
				st.Chosen = c.EnvChosen || bnd.ID != ""
				st.Binding = wire.EnvRefOf(liveEnvBinding(b.w.envHub, bnd))
			}
		}
	}
	if st.Binding == nil && c.EnvChosen && c.Environment != "" {
		st.Binding = wire.EnvRefOf(liveEnvBinding(b.w.envHub, port.EnvBinding{ID: c.Environment, Name: c.Environment}))
	}
	for _, info := range b.w.envHub.List() {
		st.Environments = append(st.Environments, wire.EnvInfo{
			ID: info.ID, Name: info.Name, Platform: info.Platform, WorkDir: info.WorkDir,
			PathStyle: info.PathStyle, Tools: info.Tools, Online: info.Online,
		})
	}
	return st
}

// liveEnvBinding 以环境目录的当前登记刷新绑定快照：会话里的原子镜像可能还留着在线状态，
// 运行端断开后快照不能继续显示「在线」。目录里查不到（服务器重启后尚未回连）按离线。
func liveEnvBinding(dir port.EnvDirectory, b port.EnvBinding) port.EnvBinding {
	if b.ID == "" || dir == nil {
		return b
	}
	info, ok := dir.Lookup(b.ID)
	if !ok {
		b.Online = false
		return b
	}
	b.Name, b.Platform, b.WorkDir = info.Name, info.Platform, info.WorkDir
	b.PathStyle, b.Online = info.PathStyle, info.Online
	return b
}

func (b *serverBackend) statusForRunner(r *sessionRunner) *httplink.StatusView {
	eff := r.sess.EffectiveSettings()
	facts := r.sess.Facts()
	return &httplink.StatusView{
		Model: r.agent.CurrentModel(), Level: eff.Permission.String(), Effort: r.agent.CurrentEffort(),
		Mode: r.sess.ModeTier(), Profile: b.w.profileName, Unattended: eff.Unattended,
		Title: facts.Title, ConvID: facts.ConvID,
		CtxTokens: facts.CtxTokens, CtxMax: facts.CtxMax, CtxExact: facts.CtxExact,
		SumIn: facts.SumIn, SumOut: facts.SumOut, LastIn: facts.LastIn, LastOut: facts.LastOut,
	}
}

func (b *serverBackend) statusForConv(c *conversation.Conversation) *httplink.StatusView {
	st := &httplink.StatusView{
		Profile: b.w.profileName, Title: c.Title, ConvID: string(c.ID),
		Model: c.Settings.Model, Level: c.Settings.Permission,
		Effort: c.Settings.Effort, Mode: c.Mode,
	}
	if c.Settings.Unattended != nil {
		st.Unattended = *c.Settings.Unattended
	}
	return st
}

func settingsFromEffective(e app.EffectiveSettings) *httplink.SessionSettings {
	var think *bool
	if e.Think != nil {
		v := *e.Think
		think = &v
	}
	return &httplink.SessionSettings{
		Model: e.Model, ModelFrom: string(e.ModelFrom),
		Think: think, ThinkFrom: string(e.ThinkFrom),
		Effort: e.Effort, EffortFrom: string(e.EffortFrom),
		Permission: e.Permission.String(), PermFrom: string(e.PermFrom),
		PermCeiling: e.PermCeiling.String(),
		Unattended:  e.Unattended, UnattFrom: string(e.UnattFrom),
		MaxCtxTokens: e.MaxCtxTokens, MaxCtxFrom: string(e.MaxCtxFrom),
		Threshold: e.Threshold, ThresholdFrom: string(e.ThresholdFrom),
		Preset: e.Preset, PresetFrom: string(e.PresetFrom),
	}
}

func settingsFromConv(c *conversation.Conversation) *httplink.SessionSettings {
	s := c.Settings
	out := &httplink.SessionSettings{}
	const from = "session"
	if s.Model != "" {
		out.Model, out.ModelFrom = s.Model, from
	}
	if s.Think != nil {
		v := *s.Think
		out.Think, out.ThinkFrom = &v, from
	}
	if s.Effort != "" {
		out.Effort, out.EffortFrom = s.Effort, from
	}
	if s.Permission != "" {
		out.Permission, out.PermFrom = s.Permission, from
	}
	if s.Unattended != nil {
		out.Unattended, out.UnattFrom = *s.Unattended, from
	}
	if s.MaxContextTokens > 0 {
		out.MaxCtxTokens, out.MaxCtxFrom = s.MaxContextTokens, from
	}
	if s.CompactThreshold > 0 {
		out.Threshold, out.ThresholdFrom = s.CompactThreshold, from
	}
	if s.Preset != "" {
		out.Preset, out.PresetFrom = s.Preset, from
	}
	return out
}

func (b *serverBackend) Sessions(ctx context.Context) ([]httplink.SessionInfo, bool, error) {
	if b.w.store == nil {
		return nil, false, nil
	}
	h := b.host()
	sums, err := b.w.store.List(ctx)
	if err != nil {
		return nil, true, err
	}
	busy := map[conversation.ID]bool{}
	if h != nil {
		for _, r := range h.snapshot() {
			busy[r.id] = r.busy()
		}
	}
	out := make([]httplink.SessionInfo, 0, len(sums))
	for _, sm := range sums {
		out = append(out, httplink.SessionInfo{
			ID: sm.ID, Title: sm.Title, UpdatedAt: sm.UpdatedAt, Messages: sm.MessageN,
			Busy: busy[sm.ID],
		})
	}
	return out, true, nil
}

func (b *serverBackend) Tree(ctx context.Context, session conversation.ID) (httplink.TreeData, error) {
	if h := b.host(); h != nil && session != "" {
		if r := h.byID(session); r != nil {
			out := httplink.TreeData{}
			if g, ok := r.sess.Graph(); ok {
				out.Graph, out.GraphOK = g, true
			}
			out.EditActive, out.EditCount = r.sess.TreeEditState()
			return out, nil
		}
	}
	if session == "" {
		id, err := b.defaultSession(ctx)
		if err != nil {
			return httplink.TreeData{}, err
		}
		session = id
	}
	c, err := b.load(ctx, session)
	if err != nil {
		return httplink.TreeData{}, err
	}
	out := httplink.TreeData{}
	if g, ok := app.GraphFor(c); ok {
		out.Graph, out.GraphOK = g, true
	}
	return out, nil
}

func (b *serverBackend) Node(ctx context.Context, session conversation.ID, id conversation.MessageID) (string, bool, error) {
	if h := b.host(); h != nil && session != "" {
		if r := h.byID(session); r != nil {
			text, ok := r.sess.NodeText(id)
			return text, ok, nil
		}
	}
	if session == "" {
		sid, err := b.defaultSession(ctx)
		if err != nil {
			return "", false, err
		}
		session = sid
	}
	c, err := b.load(ctx, session)
	if err != nil {
		return "", false, err
	}
	text, ok := app.NodeTextFor(c, id)
	return text, ok, nil
}

func (b *serverBackend) Messages(ctx context.Context, session conversation.ID, before conversation.MessageID, limit int) (httplink.MessagePage, error) {
	if limit <= 0 {
		limit = 30
	}
	if session == "" {
		return httplink.MessagePage{}, httplink.ErrSessionNotFound
	}
	c, err := b.load(ctx, session)
	if err != nil {
		return httplink.MessagePage{}, err
	}
	visible := app.VisibleMessages(c)
	end := len(visible)
	if before != "" {
		found := -1
		for i, m := range visible {
			if m.ID == before {
				found = i
				break
			}
		}
		if found < 0 {
			return httplink.MessagePage{}, nil
		}
		end = found
	}
	start := end - limit
	if start < 0 {
		start = 0
	}
	page := visible[start:end]
	wireMsgs := make([]wire.Message, 0, len(page))
	for _, m := range page {
		wireMsgs = append(wireMsgs, wire.ProjectMessage(m))
	}
	out := httplink.MessagePage{Messages: wireMsgs, HasMore: start > 0}
	if out.HasMore && len(wireMsgs) > 0 {
		out.Before = wireMsgs[0].ID
	}
	return out, nil
}

func (b *serverBackend) auditRef(client httplink.ClientRef) (actor, cid, cname string) {
	return auditActor, client.ID, client.Name
}

func (b *serverBackend) Submit(ctx context.Context, session conversation.ID, in port.UserInput, client httplink.ClientRef) error {
	h := b.host()
	if h == nil {
		return errors.New("boot: session host not ready")
	}
	if session == "" {
		return httplink.ErrSessionNotFound
	}
	// /switch 只留给本地全量端；远程端在本地切换订阅。
	if in.Command != nil && in.Command.Name == "switch" {
		return httplink.ErrBadRequest
	}
	if client.ID != "" {
		if err := h.touchParticipant(ctx, session, client.ID, client.Name); err != nil {
			return err
		}
	}
	in.Session = session
	if err := h.submitSession(ctx, session, in); err != nil {
		return err
	}
	action := "input"
	if in.Command != nil {
		action = "command"
	}
	actor, cid, cname := b.auditRef(client)
	b.w.audit.Turn(decorate.TurnAudit{
		SessionID: string(session), Actor: actor, Client: cid, ClientName: cname, Action: action, OK: true,
	})
	return nil
}

func (b *serverBackend) Cancel(ctx context.Context, session conversation.ID, client httplink.ClientRef) (bool, error) {
	h := b.host()
	if h == nil {
		return false, errors.New("boot: session host not ready")
	}
	stopped, err := h.cancelSession(ctx, session, client)
	actor, cid, cname := b.auditRef(client)
	b.w.audit.Turn(decorate.TurnAudit{
		SessionID: string(session), Actor: actor, Client: cid, ClientName: cname, Action: "stop", OK: err == nil,
		Err: errTextOf(err),
	})
	if err != nil {
		return false, err
	}
	if client.ID != "" {
		_ = h.touchParticipant(ctx, session, client.ID, client.Name)
	}
	return stopped, nil
}

func errTextOf(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func (b *serverBackend) Create(ctx context.Context, title string, client httplink.ClientRef) (conversation.ID, error) {
	h := b.host()
	if h == nil {
		return "", errors.New("boot: session host not ready")
	}
	c, err := app.NewConversation(app.NewConversationDeps{
		IDs:      h.parts.ids,
		Clock:    systemClock{},
		Persona:  h.parts.persona,
		Settings: b.w.defaultSettings(),
		Title:    title,
	})
	if err != nil {
		return "", err
	}
	now := time.Now()
	app.TouchParticipant(c, client.ID, client.Name, now)
	if err := b.w.store.Save(ctx, c); err != nil {
		return "", err
	}
	actor, cid, cname := b.auditRef(client)
	b.w.audit.SessionAction(string(c.ID), "create", actor, cid, cname, true, "")
	return c.ID, nil
}

func (b *serverBackend) Rename(ctx context.Context, session conversation.ID, title string, client httplink.ClientRef) error {
	h := b.host()
	if h == nil {
		return errors.New("boot: session host not ready")
	}
	h.openMu.Lock()
	defer h.openMu.Unlock()
	at := time.Now()
	if r := h.byID(session); r != nil {
		if err := r.doSync(ctx, func(ctx context.Context) error {
			if err := r.sess.SetTitle(ctx, title); err != nil {
				return err
			}
			return r.sess.RecordParticipant(ctx, client.ID, client.Name, at)
		}); err != nil {
			if errors.Is(err, port.ErrConversationNotFound) {
				return httplink.ErrSessionNotFound
			}
			return err
		}
	} else {
		c, err := b.load(ctx, session)
		if err != nil {
			return err
		}
		c.Title = title
		c.UpdatedAt = at
		app.TouchParticipant(c, client.ID, client.Name, at)
		if err := b.w.store.Save(ctx, c); err != nil {
			return err
		}
	}
	actor, cid, cname := b.auditRef(client)
	b.w.audit.SessionAction(string(session), "rename", actor, cid, cname, true, "")
	return nil
}

func (b *serverBackend) Delete(ctx context.Context, session conversation.ID, client httplink.ClientRef) (httplink.DeleteResult, error) {
	h := b.host()
	if h == nil {
		return httplink.DeleteResult{}, errors.New("boot: session host not ready")
	}
	h.openMu.Lock()
	defer h.openMu.Unlock()
	if r := h.byID(session); r != nil {
		if detached := h.detachRunner(session); detached != nil {
			detached.retire()
			if err := detached.sess.RemoveConversationFiles(ctx, session); err != nil {
				return httplink.DeleteResult{}, err
			}
		}
		actor, cid, cname := b.auditRef(client)
		b.w.audit.SessionAction(string(session), "delete", actor, cid, cname, true, "")
		return httplink.DeleteResult{Deleted: true}, nil
	}
	if _, err := b.w.store.Load(ctx, session); err != nil {
		if errors.Is(err, port.ErrConversationNotFound) {
			return httplink.DeleteResult{Gone: true}, nil
		}
		return httplink.DeleteResult{}, err
	}
	if b.w.jobWatch != nil {
		b.w.jobWatch.CancelSession(session)
	}
	if b.w.watcher != nil {
		b.w.watcher.CancelSession(session)
	}
	ts, hasTrash := b.w.store.(app.TrashStore)
	if hasTrash && b.w.trashDir != "" {
		if err := ts.MoveToTrash(ctx, b.w.trashDir, session); err != nil {
			return httplink.DeleteResult{}, err
		}
	} else if err := b.w.store.Remove(ctx, session); err != nil {
		if errors.Is(err, port.ErrConversationNotFound) {
			return httplink.DeleteResult{Gone: true}, nil
		}
		return httplink.DeleteResult{}, err
	}
	actor, cid, cname := b.auditRef(client)
	b.w.audit.SessionAction(string(session), "delete", actor, cid, cname, true, "")
	return httplink.DeleteResult{Deleted: true}, nil
}

func (b *serverBackend) NoteConfirm(ctx context.Context, session conversation.ID, tool string, allow bool, client httplink.ClientRef) error {
	if client.ID != "" && session != "" {
		if h := b.host(); h != nil {
			_ = h.touchParticipant(ctx, session, client.ID, client.Name)
		}
	}
	actor, cid, cname := b.auditRef(client)
	b.w.audit.Confirm(string(session), tool, allow, actor, cid, cname)
	return nil
}

func (b *serverBackend) LogTail(lines int) (string, error) {
	dir := logging.Dir(b.w.profileDir)
	files, err := logging.List(dir)
	if err != nil {
		return "", err
	}
	if len(files) == 0 {
		return "", nil
	}
	return logging.Tail(filepath.Join(dir, files[0].Name), lines)
}
