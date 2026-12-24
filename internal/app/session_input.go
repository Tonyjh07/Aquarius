package app

import (
	"context"
	"strings"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

// session_input.go 用户输入改写链（PLGIN input 通道）：提交前同步调用已启用插件，
// 链式串联、总预算 3 秒；失败/超时/返回空文本 = 该步不改（按原文继续）。
// 改写结果就是落树与发给模型的同一份文本。

// inputRewriteBudget 整条改写链的总预算（§16.1.1）。
const inputRewriteBudget = 3 * time.Second

// InputAudit 输入改写的审计面（kind=plugin / hook=input）；只记长度不记正文。
type InputAudit interface {
	PluginInput(plugin, session string, oldLen, newLen int, ok bool, errMsg string)
}

// rewriteUserInput 依次跑输入改写链：返回最终文本与实际改动过它的插件名。
func (s *Session) rewriteUserInput(ctx context.Context, text string) (string, []string) {
	if s.inbound == nil {
		return text, nil
	}
	chain := s.inbound.Inputs()
	if len(chain) == 0 {
		return text, nil
	}
	cur := text
	deadline, cancel := context.WithTimeout(ctx, inputRewriteBudget)
	defer cancel()
	var applied []string
	for _, t := range chain {
		if t.Fn == nil || deadline.Err() != nil {
			break
		}
		out, err := callTransform(deadline, t.Fn, cur)
		if err != nil {
			if s.log != nil {
				s.log(port.LogWarn, "plugin", "log.plugin.input_failed", "log.act.keep_original",
					"plugin", t.Plugin, "err", err.Error())
			}
			continue
		}
		if strings.TrimSpace(out) == "" || out == cur {
			continue
		}
		if s.inputAudit != nil {
			s.inputAudit.PluginInput(t.Plugin, string(s.LiveID()), len(cur), len(out), true, "")
		}
		if s.log != nil {
			s.log(port.LogInfo, "plugin", "log.plugin.input_rewritten", "log.act.changed",
				"plugin", t.Plugin, "old_bytes", len(cur), "new_bytes", len(out))
		}
		cur = out
		applied = append(applied, t.Plugin)
	}
	return cur, applied
}

// callTransform 在总预算内调用一步改写：插件不认 ctx 也不能堵住用户发送——到点即
// 放弃等待并把该步按「未改」处理（后台 goroutine 的迟到结果被丢弃）。
func callTransform(ctx context.Context, fn port.InboundInput, text string) (string, error) {
	type result struct {
		text string
		err  error
	}
	ch := make(chan result, 1)
	go func() {
		out, err := fn.TransformInput(ctx, text, nil)
		ch <- result{text: out, err: err}
	}()
	select {
	case r := <-ch:
		return r.text, r.err
	case <-ctx.Done():
		return text, ctx.Err()
	}
}
