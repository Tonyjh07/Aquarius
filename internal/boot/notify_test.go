package boot

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// fakePresenter 记录事件的 Presenter 替身；可注入 Emit 错误。
type fakePresenter struct {
	events []port.Event
	err    error
}

func (f *fakePresenter) Emit(_ context.Context, ev port.Event) error {
	f.events = append(f.events, ev)
	return f.err
}

// fakeOutput 记录 Deliver 的输出器替身；可注入错误。
type fakeOutput struct {
	name string
	err  error
	got  []port.OutputRequest
}

func (f *fakeOutput) Name() string { return f.name }
func (f *fakeOutput) Deliver(_ context.Context, req port.OutputRequest) error {
	f.got = append(f.got, req)
	return f.err
}

// fakeNotifier 进程内通知替身（D415）：实现 port.Notifier，记录调用与原样的会话 ID。
type fakeNotifier struct {
	can   bool
	err   error
	calls []fakeNotifyCall
}

type fakeNotifyCall struct {
	title, body string
	session     conversation.ID
}

func (f *fakeNotifier) CanNotify() bool { return f.can }
func (f *fakeNotifier) Notify(title, body string, session conversation.ID) error {
	f.calls = append(f.calls, fakeNotifyCall{title: title, body: body, session: session})
	return f.err
}

// stubNotifier 换 desktopNotifierFrom，让 e2e 不依赖真界面；n 为返回的通知器（nil = 无能力）。
func stubNotifier(t *testing.T, n port.Notifier, calls *int) {
	t.Helper()
	old := desktopNotifierFrom
	desktopNotifierFrom = func(uiFrontend) port.Notifier {
		if calls != nil {
			*calls++
		}
		return n
	}
	t.Cleanup(func() { desktopNotifierFrom = old })
}

func assistantCommit(text string, outcome conversation.Outcome) port.CommittedEvent {
	return port.CommittedEvent{Message: conversation.Message{
		Role:    conversation.RoleAssistant,
		Outcome: outcome,
		Content: []conversation.Part{{Kind: conversation.PartText, Text: text}},
	}}
}

// TestOutputsPresenterDeliversOnCommitted 只对已完成的 assistant 提交扇出；
// 其余事件（增量/工具/错误终态）不 Deliver；内层 Emit 原样透传；请求带会话 ID。
func TestOutputsPresenterDeliversOnCommitted(t *testing.T) {
	t.Parallel()
	inner := &fakePresenter{}
	out := &fakeOutput{name: "notify"}
	p := &outputsPresenter{inner: inner, outs: []port.OutputAdapter{out}}
	ctx := context.Background()

	_ = p.Emit(ctx, port.DeltaEvent{})
	_ = p.Emit(ctx, port.ToolResultEvent{})
	_ = p.Emit(ctx, assistantCommit("被取消的", conversation.OutcomeCancelled))
	if len(out.got) != 0 {
		t.Fatalf("非目标事件不应 Deliver: %d", len(out.got))
	}
	ce := assistantCommit("回答", conversation.OutcomeDone)
	ce.Session = "C42"
	if err := p.Emit(ctx, ce); err != nil {
		t.Fatalf("emit: %v", err)
	}
	if len(out.got) != 1 {
		t.Fatalf("Deliver = %d, want 1", len(out.got))
	}
	if out.got[0].Session != "C42" {
		t.Fatalf("req.Session = %q, want C42（点击通知要回到会话）", out.got[0].Session)
	}
	if len(inner.events) != 4 {
		t.Fatalf("内层收到 %d 个事件, want 4", len(inner.events))
	}
	text := string(out.got[0].Message.Content[0].Text)
	if text != "回答" {
		t.Fatalf("交付文本 = %q", text)
	}
}

// TestOutputsPresenterSwallowsDeliverError Deliver 失败只记日志不打断（§5.7）；
// 内层 Emit 失败则原样上抛。
func TestOutputsPresenterSwallowsDeliverError(t *testing.T) {
	t.Parallel()
	inner := &fakePresenter{}
	var logged []error
	p := &outputsPresenter{
		inner: inner,
		outs:  []port.OutputAdapter{&fakeOutput{name: "notify", err: errors.New("无桌面")}},
		log:   func(err error) { logged = append(logged, err) },
	}
	ctx := context.Background()
	if err := p.Emit(ctx, assistantCommit("hi", conversation.OutcomeDone)); err != nil {
		t.Fatalf("Deliver 错误不应上抛: %v", err)
	}
	if len(logged) != 1 || !strings.Contains(logged[0].Error(), "notify") ||
		!strings.Contains(logged[0].Error(), "无桌面") {
		t.Fatalf("logged = %v", logged)
	}
	inner.err = errors.New("stdout 坏了")
	if err := p.Emit(ctx, assistantCommit("hi", conversation.OutcomeDone)); err == nil {
		t.Fatal("内层错误应上抛")
	}
}

// TestOutputsPresenterNoOutputs 无输出器时装饰器等价透传。
func TestOutputsPresenterNoOutputs(t *testing.T) {
	t.Parallel()
	inner := &fakePresenter{}
	p := &outputsPresenter{inner: inner, log: func(error) { t.Fatal("不应记日志") }}
	if err := p.Emit(context.Background(), assistantCommit("hi", conversation.OutcomeDone)); err != nil {
		t.Fatalf("emit: %v", err)
	}
	if len(inner.events) != 1 {
		t.Fatalf("inner events = %d", len(inner.events))
	}
}

// writeConfigNotify 写带 output.notify 开关的可运行配置。
func writeConfigNotify(t *testing.T, dir, baseURL, name string, notify bool) {
	t.Helper()
	cfg := fmt.Sprintf(`{
  "model": {"providers":[{"name":"openai-compatible","base_url":%q,"keys":[{"api_key":"secret:AQ_E2E_KEY"}],"models":[{"name":%q}]}],"name":%q},
  "ui": {"kind":"repl"},
  "output": {"notify": %t, "tts": false},
  "limits": {"max_turns": 8, "max_context_tokens": 64000, "tool_output_chars": 20000, "tool_timeout_sec": 60}
}`, baseURL, name, name, notify)
	writeProfileLayout(t, dir, cfg)
	t.Setenv("AQ_E2E_KEY", "test-key")
}

// TestRunNotifyWiring 通知输出器装配：output.notify=true 且界面提供进程内通知能力时，
// 已提交回答触发发送（带会话 ID，供点击回到该会话）；发送失败只记日志不打断；
// 键缺失不装配；界面/平台无能力时跳过并记一行警告。
func TestRunNotifyWiring(t *testing.T) {
	t.Run("提交回答触发发送并带会话 ID", func(t *testing.T) {
		srv, _ := scriptServer(t, []string{"通知这句"})
		dir := t.TempDir()
		writeConfigNotify(t, dir, srv.URL, "m", true)
		n := &fakeNotifier{can: true}
		stubNotifier(t, n, nil)

		var out, errBuf bytes.Buffer
		if code := run([]string{"-data", dir}, strings.NewReader("hi\n/quit\n"), &out, &errBuf); code != 0 {
			t.Fatalf("code = %d, stderr = %q", code, errBuf.String())
		}
		if len(n.calls) != 1 || n.calls[0].title != "Aquarius" || !strings.Contains(n.calls[0].body, "通知这句") {
			t.Fatalf("calls = %+v", n.calls)
		}
		if n.calls[0].session == "" {
			t.Fatal("通知请求应带会话 ID（点击气泡回到该会话）")
		}
		if !strings.Contains(out.String(), "通知这句") {
			t.Fatalf("回答仍应正常呈现: %q", out.String())
		}
	})

	t.Run("发送失败只记日志不打断", func(t *testing.T) {
		srv, _ := scriptServer(t, []string{"第二句"})
		dir := t.TempDir()
		writeConfigNotify(t, dir, srv.URL, "m", true)
		n := &fakeNotifier{can: true, err: errors.New("托盘图标不可用")}
		stubNotifier(t, n, nil)

		var out, errBuf bytes.Buffer
		if code := run([]string{"-data", dir}, strings.NewReader("hi\n/quit\n"), &out, &errBuf); code != 0 {
			t.Fatalf("发送失败不应影响退出码: %d, stderr = %q", code, errBuf.String())
		}
		// 日志整句 = 「回执投递失败：」+ 输出器名: 注入的错误文本（后者是测试替身的数据）。
		wantLog := i18n.Tf("log.ui.output_failed", "err",
			i18n.Tf("cmd.asm.err.output_deliver", "name", "notify")+": 托盘图标不可用")
		if !strings.Contains(errBuf.String(), wantLog) {
			t.Fatalf("stderr 缺输出器日志: %q", errBuf.String())
		}
		if !strings.Contains(out.String(), "第二句") {
			t.Fatalf("回答仍应正常呈现: %q", out.String())
		}
	})

	t.Run("键缺失不装配", func(t *testing.T) {
		srv, _ := scriptServer(t, []string{"无通知"})
		dir := t.TempDir()
		writeConfig(t, dir, srv.URL, "m") // 无 output 键 → 不装配
		calls := 0
		stubNotifier(t, &fakeNotifier{can: true}, &calls)

		var out, errBuf bytes.Buffer
		if code := run([]string{"-data", dir}, strings.NewReader("hi\n/quit\n"), &out, &errBuf); code != 0 {
			t.Fatalf("code = %d, stderr = %q", code, errBuf.String())
		}
		if calls != 0 {
			t.Fatalf("output.notify 关闭/缺失时不应取通知器（calls=%d）", calls)
		}
	})

	t.Run("界面无通知能力时跳过并记警告", func(t *testing.T) {
		srv, _ := scriptServer(t, []string{"still presented"})
		dir := t.TempDir()
		writeConfigNotify(t, dir, srv.URL, "m", true)
		n := &fakeNotifier{can: false}
		stubNotifier(t, n, nil)

		var out, errBuf bytes.Buffer
		if code := run([]string{"-data", dir}, strings.NewReader("hi\n/quit\n"), &out, &errBuf); code != 0 {
			t.Fatalf("code = %d, stderr = %q", code, errBuf.String())
		}
		if len(n.calls) != 0 {
			t.Fatalf("无能力时不应发送通知: %+v", n.calls)
		}
		if !strings.Contains(errBuf.String(), i18n.T("log.ui.notify_unavailable")) {
			t.Fatalf("stderr 缺跳过通知的警告: %q", errBuf.String())
		}
		if !strings.Contains(out.String(), "still presented") {
			t.Fatalf("回答仍应正常呈现: %q", out.String())
		}
	})
}
