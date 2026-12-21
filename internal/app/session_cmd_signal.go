package app

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// session_cmd_signal.go /signal 命令：看本会话的信号订阅与最近的全局流水/死信记录。
// 配额与自主轮两段属主动性（AUTO），到那时接在这里；1.8 先给订阅、流水与 dead letter。

// signalDefaultLimit /signal 默认展示的最近条数。
const signalDefaultLimit = 20

// execSignal 实现 /signal [limit]：订阅清单 + 最近流水 + dead letter。
func (s *Session) execSignal(ctx context.Context, args []string) (string, error) {
	if s.signalLog == nil {
		return "", errors.New(i18n.T("cmd.signal.err.not_connected"))
	}
	limit := signalDefaultLimit
	if len(args) > 0 && strings.TrimSpace(args[0]) != "" {
		n, err := strconv.Atoi(strings.TrimSpace(args[0]))
		if err != nil || n <= 0 || n > 200 {
			return "", errors.New(i18n.T("cmd.signal.err.limit"))
		}
		limit = n
	}
	var b strings.Builder
	var live, observe []string
	for _, sub := range s.SignalSubscriptions() {
		if sub.Observe {
			observe = append(observe, sub.Topic)
		} else {
			live = append(live, sub.Topic)
		}
	}
	if len(live) == 0 && len(observe) == 0 {
		b.WriteString(i18n.T("session.signal.subs_none"))
	} else {
		b.WriteString(i18n.Tf("session.signal.subs", "topics", strings.Join(append(append([]string(nil), live...), observe...), ", ")))
		if len(observe) > 0 {
			b.WriteByte('\n')
			b.WriteString(i18n.Tf("session.signal.observe", "topics", strings.Join(observe, ", ")))
		}
	}
	recs, err := s.signalLog.History(ctx, port.SignalQuery{Limit: limit})
	if err != nil {
		return "", fmt.Errorf("%s: %w", i18n.T("cmd.signal.err.history"), err)
	}
	if len(recs) == 0 {
		b.WriteString("\n")
		b.WriteString(i18n.T("session.signal.empty"))
	} else {
		b.WriteString("\n")
		b.WriteString(i18n.Tf("session.signal.records", "n", len(recs)))
		for _, r := range recs {
			b.WriteByte('\n')
			state := i18n.Tf("session.signal.record_delivered", "delivered", r.Delivered, "hits", r.Hits)
			if r.Observe {
				state = i18n.T("session.signal.record_observe")
			}
			b.WriteString(i18n.Tf("session.signal.record",
				"at", r.At.Format("01-02 15:04:05"), "topic", r.Topic, "source", r.Source,
				"state", state, "text", r.Text))
		}
	}
	dls, derr := s.signalLog.DeadLetters(ctx, 5)
	if derr == nil && len(dls) > 0 {
		b.WriteString("\n")
		b.WriteString(i18n.Tf("session.signal.dead", "n", len(dls)))
		for _, dl := range dls {
			b.WriteByte('\n')
			b.WriteString(i18n.Tf("session.signal.deadline",
				"at", dl.At.Format("01-02 15:04:05"), "topic", dl.Topic, "source", dl.Source,
				"err", dl.Error, "text", dl.Text))
		}
	}
	return b.String(), nil
}
