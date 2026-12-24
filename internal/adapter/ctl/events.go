package ctl

import (
	"context"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// 事件流水的容量与正文截断长度：控制台只看发生了什么，不还原整篇回答。
const (
	DefaultEventCap = 2000
	eventTextRunes  = 400
)

// EventLog 控制台事件环形缓冲 + 长轮询唤醒。流式增量不记录。
type EventLog struct {
	mu     sync.Mutex
	seq    uint64
	cap    int
	events []Event
	missed uint64
	notify chan struct{}
}

// NewEventLog 建一份事件流水；cap <= 0 时用 DefaultEventCap。
func NewEventLog(cap int) *EventLog {
	if cap <= 0 {
		cap = DefaultEventCap
	}
	return &EventLog{cap: cap, notify: make(chan struct{})}
}

// Cursor 当前最新事件序号。
func (l *EventLog) Cursor() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.seq
}

// Append 追加一条结构化事件并唤醒等待者。
func (l *EventLog) Append(kind, session, role, tool, status, text string) Event {
	l.mu.Lock()
	l.seq++
	ev := Event{
		Seq: l.seq, Time: time.Now(), Kind: kind,
		Session: session, Role: role, Tool: tool, Status: status,
		Text: truncateRunes(text, eventTextRunes),
	}
	l.events = append(l.events, ev)
	if len(l.events) > l.cap {
		drop := len(l.events) - l.cap
		l.events = append([]Event(nil), l.events[drop:]...)
		l.missed += uint64(drop)
	}
	close(l.notify)
	l.notify = make(chan struct{})
	l.mu.Unlock()
	return ev
}

// Record 把一条 UI 事件投影成控制台流水条目；流式增量直接忽略。
func (l *EventLog) Record(ev port.Event) {
	session := string(port.SessionOf(ev))
	switch e := ev.(type) {
	case port.DeltaEvent, *port.DeltaEvent:
		return
	case port.CommittedEvent:
		l.Append("committed", session, string(e.Message.Role), "", "", messageText(e.Message))
	case *port.CommittedEvent:
		l.Append("committed", session, string(e.Message.Role), "", "", messageText(e.Message))
	case port.ToolCallEvent:
		l.Append("tool_call", session, "", e.Call.Name, "", string(e.Call.Args))
	case *port.ToolCallEvent:
		l.Append("tool_call", session, "", e.Call.Name, "", string(e.Call.Args))
	case port.ToolResultEvent:
		status := "ok"
		text := e.Result.Output
		if !e.Result.OK {
			status = "error"
			text = e.Result.Err
		}
		l.Append("tool_result", session, "", "", status, text)
	case *port.ToolResultEvent:
		status := "ok"
		text := e.Result.Output
		if !e.Result.OK {
			status = "error"
			text = e.Result.Err
		}
		l.Append("tool_result", session, "", "", status, text)
	case port.InjectPartEvent:
		l.Append("inject_part", session, string(conversation.RoleAssistant), "", "", injectPartText(e.Part))
	case *port.InjectPartEvent:
		l.Append("inject_part", session, string(conversation.RoleAssistant), "", "", injectPartText(e.Part))
	case port.NoticeEvent:
		l.Append("notice", session, "", "", "", e.Text)
	case *port.NoticeEvent:
		l.Append("notice", session, "", "", "", e.Text)
	case port.ErrorEvent:
		l.Append("error", session, "", "", "", errText(e.Err))
	case *port.ErrorEvent:
		l.Append("error", session, "", "", "", errText(e.Err))
	case port.HistoryEvent:
		l.Append("history", session, string(e.Message.Role), "", "", messageText(e.Message))
	case *port.HistoryEvent:
		l.Append("history", session, string(e.Message.Role), "", "", messageText(e.Message))
	case port.ClearEvent:
		l.Append("clear", session, "", "", "", "")
	case *port.ClearEvent:
		l.Append("clear", session, "", "", "", "")
	case port.TextViewEvent:
		l.Append("text_view", session, "", "", "", e.Title)
	case *port.TextViewEvent:
		l.Append("text_view", session, "", "", "", e.Title)
	case port.OpenViewEvent:
		l.Append("view_open", session, "", e.Plugin+"/"+e.ViewID, "", "")
	case *port.OpenViewEvent:
		l.Append("view_open", session, "", e.Plugin+"/"+e.ViewID, "", "")
	case port.CloseViewEvent:
		l.Append("view_close", session, "", e.Plugin, "", "")
	case *port.CloseViewEvent:
		l.Append("view_close", session, "", e.Plugin, "", "")
	case port.RefreshViewEvent:
		l.Append("view_refresh", session, "", e.Plugin+"/"+e.ViewID, "", "")
	case *port.RefreshViewEvent:
		l.Append("view_refresh", session, "", e.Plugin+"/"+e.ViewID, "", "")
	}
}

// Since 拉取游标之后的事件；没有新事件且 wait > 0 时阻塞到新事件、超时或 ctx 取消。
// 游标为 0 表示从仍保留的最早一条开始；被挤掉的事件以 Gap 回报数量。
func (l *EventLog) Since(ctx context.Context, since uint64, wait time.Duration) EventsResult {
	deadline := time.NewTimer(wait)
	defer deadline.Stop()
	if wait <= 0 {
		deadline.Stop()
	}
	for {
		l.mu.Lock()
		if since > l.seq {
			since = l.seq
		}
		var first uint64
		if len(l.events) > 0 {
			first = l.events[0].Seq
		}
		var gap uint64
		start := since
		if since > 0 && first > 0 && since < first-1 {
			gap = (first - 1) - since
			start = first - 1
		}
		var out []Event
		for _, ev := range l.events {
			if ev.Seq > start {
				out = append(out, ev)
			}
		}
		cursor := l.seq
		if len(out) > 0 {
			cursor = out[len(out)-1].Seq
		}
		ch := l.notify
		l.mu.Unlock()
		if len(out) > 0 || wait <= 0 || ctx.Err() != nil {
			return EventsResult{Cursor: cursor, Events: out, Gap: gap}
		}
		select {
		case <-ctx.Done():
			return EventsResult{Cursor: cursor}
		case <-deadline.C:
			return EventsResult{Cursor: cursor}
		case <-ch:
		}
	}
}

// injectPartText 轮内注入分片的控制台预览：来源 + 可读载荷文本。
func injectPartText(p conversation.InjectPart) string {
	var parts []string
	for _, inner := range p.Parts {
		switch inner.Kind {
		case conversation.PartText, conversation.PartDoc:
			if s := strings.TrimSpace(inner.Text); s != "" {
				parts = append(parts, s)
			}
		case conversation.PartAudio:
			if s := strings.TrimSpace(inner.Transcript); s != "" {
				parts = append(parts, s)
			}
		}
	}
	if len(parts) == 0 {
		return p.Source
	}
	return p.Source + ": " + strings.Join(parts, "\n")
}

// messageText 把消息的文本分片拼成一段供控制台预览的正文。
func messageText(m conversation.Message) string {
	var parts []string
	for _, p := range m.Content {
		if p.Kind == conversation.PartText && strings.TrimSpace(p.Text) != "" {
			parts = append(parts, p.Text)
		}
	}
	if len(parts) == 0 {
		return string(m.Outcome)
	}
	return strings.Join(parts, "\n")
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func truncateRunes(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	return string(r[:max]) + i18n.T("cmd.ctl.ellipsis")
}
