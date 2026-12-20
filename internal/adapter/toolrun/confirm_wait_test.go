package toolrun

// confirm_wait_test.go SRV4b：确认等待边界钩子（落盘/清标记）、确认请求带环境标注。

import (
	"context"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/domain/perm"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

type waitRecConf struct {
	before, after   int
	beforeAtConfirm int
	req             port.ConfirmRequest
	answer          port.ConfirmAnswer
	err             error
}

func (w *waitRecConf) BeforeConfirm(context.Context) { w.before++ }
func (w *waitRecConf) AfterConfirm(context.Context)  { w.after++ }

func (w *waitRecConf) Confirm(_ context.Context, req port.ConfirmRequest) (port.ConfirmAnswer, error) {
	w.beforeAtConfirm = w.before
	w.req = req
	return w.answer, w.err
}

// TestConfirmWaitHookAndEnvMetric 等待前调 Before、返回后调 After；请求带 ctx 绑定环境。
func TestConfirmWaitHookAndEnvMetric(t *testing.T) {
	conf := &waitRecConf{answer: port.ConfirmAnswer{Allow: true}}
	r := New(Options{
		Tools:     []port.Tool{fileTool("fw", mustAbs(t, "a.txt"), perm.OpWrite, tool.Confirm, "ok")},
		Confirmer: conf, Level: levelFn(perm.AlwaysAsk), SandboxPath: mustAbs(t, "sbx"),
	})
	ctx := port.WithSessionID(context.Background(), "sess-1")
	ctx = port.WithEnvBinding(ctx, port.EnvBinding{ID: "env-1", Name: "box", Platform: "windows", Online: true})
	ctx = port.WithConfirmWait(ctx, conf)
	res, err := r.Execute(ctx, c("fw", `{}`))
	if err != nil || !res.OK {
		t.Fatalf("execute: res=%+v err=%v", res, err)
	}
	if conf.before != 1 || conf.after != 1 || conf.beforeAtConfirm != 1 {
		t.Fatalf("hook counts before=%d atConfirm=%d after=%d", conf.before, conf.beforeAtConfirm, conf.after)
	}
	if conf.req.Env == nil || conf.req.Env.ID != "env-1" || conf.req.Env.Name != "box" || !conf.req.Env.Online {
		t.Fatalf("confirm request env = %+v", conf.req.Env)
	}
}

// TestConfirmWaitHookRunsOnError 确认器报错/取消也清标记（不能留下假「等待中」）。
func TestConfirmWaitHookRunsOnError(t *testing.T) {
	conf := &waitRecConf{err: context.Canceled}
	r := New(Options{
		Tools:     []port.Tool{fileTool("fw", mustAbs(t, "a.txt"), perm.OpWrite, tool.Confirm, "ok")},
		Confirmer: conf, Level: levelFn(perm.AlwaysAsk), SandboxPath: mustAbs(t, "sbx"),
	})
	ctx := port.WithConfirmWait(context.Background(), conf)
	if _, err := r.Execute(ctx, c("fw", `{}`)); err == nil {
		t.Fatal("expected cancel error")
	}
	if conf.before != 1 || conf.after != 1 {
		t.Fatalf("hook counts on error before=%d after=%d", conf.before, conf.after)
	}
	if conf.req.Env != nil {
		t.Fatalf("no binding: request env = %+v, want nil", conf.req.Env)
	}
}
