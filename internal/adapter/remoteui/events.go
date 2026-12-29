package remoteui

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/adapter/httplink"
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
	"github.com/Tonyjh07/Aquarius/internal/port/wire"
)

// handleEnvelope 处理一条下行 ev 帧（SSE 已拼好大帧）。
func (c *Client) handleEnvelope(ctx context.Context, data []byte) {
	var env wire.Envelope
	if err := json.Unmarshal(data, &env); err != nil {
		c.logf("remoteui: bad envelope: %v", err)
		return
	}
	c.opMu.Lock()
	defer c.opMu.Unlock()

	switch env.Type {
	case wire.TypeSessions:
		var sv httplink.SessionsView
		if json.Unmarshal(env.Payload, &sv) != nil {
			return
		}
		c.applySessionsLocked(sv)
		c.advanceSeq(env.Seq)
		c.checkCurrentGoneLocked(ctx, sv)
		c.updateInterrupt()
		return
	case wire.TypeSessionGone:
		var sd wire.SessionDeleted
		_ = json.Unmarshal(env.Payload, &sd)
		c.advanceSeq(env.Seq)
		if sd.Session != "" {
			c.handleGoneLocked(ctx, sd.Session)
		}
		return
	case wire.TypeConfirmAsk:
		c.advanceSeq(env.Seq)
		var req wire.ConfirmRequest
		if json.Unmarshal(env.Payload, &req) == nil {
			c.handleConfirmAsk(ctx, req)
		}
		return
	case wire.TypeConfirmDone:
		c.advanceSeq(env.Seq)
		var res wire.ConfirmResolved
		if json.Unmarshal(env.Payload, &res) == nil {
			c.handleConfirmResolvedLocked(res)
		}
		return
	case wire.TypeBye:
		return
	}

	cur := c.currentID()
	if env.Session != "" && env.Session != cur {
		c.advanceSeq(env.Seq)
		return
	}
	if env.Seq > 0 && env.Seq <= c.seqValue() {
		return
	}
	c.advanceSeq(env.Seq)
	c.applySessionEventLocked(conversation.ID(env.Session), env)
}

func (c *Client) seqValue() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.seq
}

func (c *Client) advanceSeq(seq int64) {
	if seq <= 0 {
		return
	}
	c.mu.Lock()
	if seq > c.seq {
		c.seq = seq
	}
	c.mu.Unlock()
}

// checkCurrentGoneLocked 会话列表里没有当前会话时按「已删除」刷新。
func (c *Client) checkCurrentGoneLocked(ctx context.Context, sv httplink.SessionsView) {
	cur := c.currentID()
	if cur == "" || !sv.Available {
		return
	}
	for _, it := range sv.Sessions {
		if it.ID == cur {
			return
		}
	}
	c.handleGoneLocked(ctx, cur)
}

func decodePayload[T any](env wire.Envelope) (T, bool) {
	var v T
	if json.Unmarshal(env.Payload, &v) != nil {
		return v, false
	}
	return v, true
}

func (c *Client) setSessionBusy(session conversation.ID, v bool) {
	c.mu.Lock()
	if v {
		c.busy[string(session)] = true
	} else {
		delete(c.busy, string(session))
	}
	c.mu.Unlock()
	c.updateInterrupt()
}

// applySessionEventLocked 把会话级事件解回前端事件喂给 uigui，并更新本地活动缓存。
func (c *Client) applySessionEventLocked(session conversation.ID, env wire.Envelope) {
	switch env.Type {
	case wire.TypeDelta:
		d, ok := decodePayload[wire.Delta](env)
		if !ok {
			return
		}
		c.setSessionBusy(session, true)
		c.emit(port.DeltaEvent{
			Session: session, MessageID: conversation.MessageID(d.MessageID),
			Delta: port.Delta{Text: d.Text, Reasoning: d.Reasoning}, Summary: d.Summary,
		})
	case wire.TypeToolCall:
		tc, ok := decodePayload[wire.ToolCall](env)
		if !ok {
			return
		}
		c.setSessionBusy(session, true)
		c.emit(port.ToolCallEvent{
			Session: session, MessageID: conversation.MessageID(tc.MessageID),
			Call: tool.Call{ID: tool.CallID(tc.MessageID), Name: tc.Name, Args: tc.Args},
		})
	case wire.TypeToolResult:
		tr, ok := decodePayload[wire.ToolResult](env)
		if !ok {
			return
		}
		c.setSessionBusy(session, true)
		c.emit(port.ToolResultEvent{Session: session, Result: tool.Result{
			CallID: tool.CallID(tr.CallID), OK: tr.OK, Output: tr.Output, Err: tr.Err,
		}})
	case wire.TypeInjectPart:
		inj, ok := decodePayload[wire.Inject](env)
		if !ok {
			return
		}
		c.emit(port.InjectPartEvent{
			Session: session, MessageID: conversation.MessageID(inj.MessageID),
			Part: toInjectPart(inj.InjectPart),
		})
	case wire.TypeCommitted:
		m, ok := decodePayload[wire.Message](env)
		if !ok {
			return
		}
		c.setSessionBusy(session, false)
		c.emitConversationMessage(session, m, false)
	case wire.TypeHistory:
		m, ok := decodePayload[wire.Message](env)
		if !ok {
			return
		}
		c.emitConversationMessage(session, m, true)
	case wire.TypeClear:
		c.mu.Lock()
		c.live = nil
		c.mu.Unlock()
		c.seen = map[string]bool{}
		c.emit(port.WithSession(port.ClearEvent{}, session))
	case wire.TypeError:
		e, ok := decodePayload[wire.Error](env)
		if !ok {
			return
		}
		c.setSessionBusy(session, false)
		c.emit(port.ErrorEvent{Session: session, Err: errors.New(e.Message)})
	case wire.TypeNotice:
		n, ok := decodePayload[wire.Notice](env)
		if !ok {
			return
		}
		c.emit(port.NoticeEvent{Session: session, Text: n.Text, Source: n.Source, Attention: n.Attention})
	case wire.TypeTextView:
		tv, ok := decodePayload[wire.TextView](env)
		if !ok {
			return
		}
		c.emit(port.TextViewEvent{Session: session, Title: tv.Title, Text: tv.Text})
	case wire.TypeOpenView:
		ov, ok := decodePayload[wire.OpenView](env)
		if !ok {
			return
		}
		c.emit(port.OpenViewEvent{Session: session, Plugin: ov.Plugin, ViewID: ov.ViewID})
	case wire.TypeCloseView:
		cv, ok := decodePayload[wire.CloseView](env)
		if !ok {
			return
		}
		c.emit(port.CloseViewEvent{Session: session, Plugin: cv.Plugin})
	case wire.TypeRefreshView:
		rv, ok := decodePayload[wire.RefreshView](env)
		if !ok {
			return
		}
		c.emit(port.RefreshViewEvent{Session: session, Plugin: rv.Plugin, ViewID: rv.ViewID})
	case wire.TypeEnv:
		c.applyEnvEventLocked(session, env)
	}
}

// applyEnvEventLocked 解环境变更事件（SRV4b）。
func (c *Client) applyEnvEventLocked(session conversation.ID, env wire.Envelope) {
	es, ok := decodePayload[wire.EnvState](env)
	if !ok {
		return
	}
	ev := port.EnvChangedEvent{Session: session, Chosen: es.Chosen}
	if es.Binding != nil {
		ev.Binding = port.EnvBinding{
			ID: es.Binding.ID, Name: es.Binding.Name, Platform: es.Binding.Platform,
			WorkDir: es.Binding.WorkDir, Online: es.Binding.Online,
		}
	}
	c.emit(ev)
}

func (c *Client) emitConversationMessage(session conversation.ID, wm wire.Message, history bool) {
	if wm.ID != "" {
		if c.seen[wm.ID] {
			return
		}
		c.seen[wm.ID] = true
	}
	msg := toConversationMessage(wm)
	if history {
		c.emit(port.HistoryEvent{Session: session, Message: msg})
	} else {
		c.emit(port.CommittedEvent{Session: session, Message: msg})
	}
}

func toInjectPart(p wire.InjectPart) conversation.InjectPart {
	out := conversation.InjectPart{Source: p.Source, Trust: conversation.InjectTrust(p.Trust)}
	for _, w := range p.Parts {
		out.Parts = append(out.Parts, toPart(w))
	}
	return out
}

func toPart(p wire.Part) conversation.Part {
	cp := conversation.Part{Kind: conversation.PartKind(p.Kind), Text: p.Text, Transcript: p.Transcript}
	if p.Kind == string(conversation.PartImage) || p.Kind == string(conversation.PartDoc) || p.Kind == string(conversation.PartAudio) {
		if p.Ref != "" {
			cp.Ref = &conversation.BlobRef{Hash: p.Ref, MIME: p.Kind, Name: p.Ref}
		}
	}
	if p.Tool != nil {
		tp := &conversation.ToolPart{Name: p.Tool.Name, Args: p.Tool.Args}
		if p.Tool.OK || p.Tool.Output != "" || p.Tool.Err != "" {
			tp.Result = &tool.Result{OK: p.Tool.OK, Output: p.Tool.Output, Err: p.Tool.Err}
		}
		cp.Kind = conversation.PartTool
		cp.Tool = tp
	}
	if p.Inject != nil {
		ip := toInjectPart(*p.Inject)
		cp.Kind = conversation.PartInject
		cp.Inject = &ip
	}
	return cp
}

// toConversationMessage 把线上渲染投影还原成前端消费的会话节点（只含展示所需分片）。
func toConversationMessage(wm wire.Message) conversation.Message {
	m := conversation.Message{
		ID:      conversation.MessageID(wm.ID),
		Role:    conversation.Role(wm.Role),
		Outcome: conversation.Outcome(wm.Outcome),
	}
	for _, p := range wm.Parts {
		m.Content = append(m.Content, toPart(p))
	}
	return m
}

// handleConfirmAsk 记录挂起确认并交给界面端弹窗；同一请求只弹一次。
func (c *Client) handleConfirmAsk(ctx context.Context, req wire.ConfirmRequest) {
	if c.front == nil || req.RequestID == "" {
		return
	}
	c.mu.Lock()
	if _, exists := c.pending[req.RequestID]; exists {
		c.mu.Unlock()
		return
	}
	c.pending[req.RequestID] = req
	c.mu.Unlock()

	base := c.ctx
	if base == nil {
		base = context.Background()
	}
	cctx, cancel := context.WithCancel(base)
	if req.Session != "" {
		cctx = port.WithSessionID(cctx, conversation.ID(req.Session))
	}
	c.mu.Lock()
	c.pendingCxl[req.RequestID] = cancel
	c.mu.Unlock()

	go func() {
		defer cancel()
		pReq := port.ConfirmRequest{
			Origin:     port.ConfirmOrigin(req.Origin),
			Tool:       req.Tool,
			Target:     req.Target,
			Prompt:     req.Prompt,
			CanPersist: req.CanPersist,
		}
		if req.Env != nil {
			pReq.Env = &port.EnvBinding{
				ID: req.Env.ID, Name: req.Env.Name, Platform: req.Env.Platform,
				WorkDir: req.Env.WorkDir, Online: req.Env.Online,
			}
		}
		ans, err := c.front.Confirm(cctx, pReq)
		if err != nil || cctx.Err() != nil {
			return // 被取消（他端已裁决 / 断线）：不回报
		}
		pctx, pcancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer pcancel()
		_, err = c.postJSON(pctx, "/confirm", map[string]any{
			"request_id": req.RequestID,
			"allow":      ans.Allow,
			"persist":    ans.Persist,
			"level":      ans.Level,
			"by":         c.ClientName(),
			"session":    req.Session,
		})
		c.mu.Lock()
		delete(c.pending, req.RequestID)
		delete(c.pendingCxl, req.RequestID)
		c.mu.Unlock()
		if err == nil {
			return
		}
		var he *httplink.HTTPError
		if errors.As(err, &he) && he.Status == http.StatusConflict {
			var out struct {
				By string `json:"by"`
			}
			_ = json.Unmarshal([]byte(he.Body), &out)
			if out.By != "" {
				c.say(i18n.Tf("remote.confirm_other", "by", out.By))
			} else {
				c.say(i18n.T("remote.confirm_gone"))
			}
			return
		}
		c.say(i18n.Tf("remote.err_request", "err", err.Error()))
	}()
}

// handleConfirmResolvedLocked 其他端（或本端）裁决后：撤掉本地确认窗并提示。
func (c *Client) handleConfirmResolvedLocked(res wire.ConfirmResolved) {
	c.mu.Lock()
	_, had := c.pending[res.RequestID]
	delete(c.pending, res.RequestID)
	cancel := c.pendingCxl[res.RequestID]
	delete(c.pendingCxl, res.RequestID)
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if !had {
		return
	}
	if res.Note == "turn stopped" {
		c.say(i18n.T("remote.confirm_stopped"))
		return
	}
	if res.ByID != "" && res.ByID == c.opts.ClientID {
		return // 本端的裁决，弹窗已经关了
	}
	by := strings.TrimSpace(res.By)
	if by == "" {
		c.say(i18n.T("remote.confirm_gone"))
		return
	}
	if res.Allow {
		c.say(i18n.Tf("remote.confirm_other_allow", "by", by))
	} else {
		c.say(i18n.Tf("remote.confirm_other_deny", "by", by))
	}
}
