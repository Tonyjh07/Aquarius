package toolbuiltin

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// signalHistoryTool 查信号流水（BUS）：只读全局流水，不读会话树、不触发投递。
// 仅在配置了 signals 段时声明（默认工具表与模型面不变）。
type signalHistoryTool struct{ hist port.SignalHistory }

func (t *signalHistoryTool) Spec() tool.Spec {
	return tool.Spec{
		Name: "signal_history",
		Description: "Look up the recent signal history: signals that arrived for subscribed topics such as job.done, " +
			"job.failed, watch.match and delegate.done. The system prompt only lists subscribed topics, never events. " +
			"Results are process-wide and newest first; filter by exact topic, recent minutes, or a substring of the summary.",
		Schema: jsonSchema(`{
			"type": "object",
			"properties": {
				"topic": {"type": "string", "description": "exact topic to filter by (optional)"},
				"since_minutes": {"type": "integer", "minimum": 1, "maximum": 43200, "description": "only signals from the last N minutes (default: last 7 days)"},
				"query": {"type": "string", "description": "case-insensitive substring of the summary, source or topic (optional)"},
				"limit": {"type": "integer", "minimum": 1, "maximum": 200, "description": "maximum entries, newest first (default 20)"}
			}
		}`),
		Risk: tool.Safe,
	}
}

func (t *signalHistoryTool) Execute(ctx context.Context, call tool.Call) (tool.Result, error) {
	if err := ctx.Err(); err != nil {
		return tool.Result{}, err
	}
	if t.hist == nil {
		return tool.Result{}, fmt.Errorf("signal_history: signals are not enabled in this build")
	}
	var a struct {
		Topic        string `json:"topic"`
		SinceMinutes int    `json:"since_minutes"`
		Query        string `json:"query"`
		Limit        int    `json:"limit"`
	}
	if len(call.Args) > 0 {
		if err := json.Unmarshal(call.Args, &a); err != nil {
			return tool.Result{}, fmt.Errorf("signal_history: invalid arguments: %w", err)
		}
	}
	const maxLimit = 200
	if a.SinceMinutes < 0 || a.SinceMinutes > 30*24*60 {
		return tool.Result{}, fmt.Errorf("signal_history: since_minutes must be 1-%d", 30*24*60)
	}
	// 文案/schema 承诺缺省 20 条：不传（0）时显式落 20，不能把 0 透给流水层取成 200。
	if a.Limit == 0 {
		a.Limit = 20
	}
	if a.Limit < 1 || a.Limit > maxLimit {
		return tool.Result{}, fmt.Errorf("signal_history: limit must be 1-%d", maxLimit)
	}
	q := port.SignalQuery{
		Topic: strings.TrimSpace(a.Topic),
		Text:  strings.TrimSpace(a.Query),
		Limit: a.Limit,
	}
	if a.SinceMinutes > 0 {
		q.Since = time.Now().Add(-time.Duration(a.SinceMinutes) * time.Minute)
	}
	recs, err := t.hist.History(ctx, q)
	if err != nil {
		return tool.Result{}, err
	}
	if len(recs) == 0 {
		return tool.Result{OK: true, Output: "(no signals)"}, nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Recent signals (newest first, %d):\n", len(recs))
	for _, r := range recs {
		state := fmt.Sprintf("delivered %d/%d", r.Delivered, r.Hits)
		if r.Observe {
			state = "observe only"
		}
		fmt.Fprintf(&b, "- %s %s", r.At.Format(time.RFC3339), r.Topic)
		if r.Source != "" {
			fmt.Fprintf(&b, " [%s]", r.Source)
		}
		fmt.Fprintf(&b, " %s", state)
		if r.Truncated {
			b.WriteString(" truncated")
		}
		if r.Text != "" {
			fmt.Fprintf(&b, ": %s", r.Text)
		}
		b.WriteByte('\n')
	}
	return tool.Result{OK: true, Output: strings.TrimRight(b.String(), "\n")}, nil
}
