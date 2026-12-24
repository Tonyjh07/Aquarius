package plugingo

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/port"
	v1 "github.com/Tonyjh07/Aquarius/pluginapi"
)

// plgdx_test.go 插件作者面补齐（PLGDX）适配层测试：通知/重绘扩展转发、模型错误分类映射、
// 设置页密码字段种类保留。

func TestHostNoticeContextAndRefreshExtensions(t *testing.T) {
	var notifyTitle, notifyBody string
	var noticeLevel, noticeText, noticeSession string
	noticeCalled := false
	var refreshed []string

	h := NewHost(HostOptions{
		Plugin: "demo",
		Notify: func(title, body string) error {
			notifyTitle, notifyBody = title, body
			return nil
		},
		Notice: func(ctx context.Context, level, text string) {
			noticeLevel, noticeText = level, text
			noticeSession, _ = v1.SessionFrom(ctx)
			noticeCalled = true
		},
		Refresh: func(viewID string) { refreshed = append(refreshed, viewID) },
	})
	if _, ok := h.(v1.NoticePoster); !ok {
		t.Fatal("给了 Notice 应命中 NoticePoster")
	}
	cn, ok := h.(v1.ContextNoticePoster)
	if !ok {
		t.Fatal("给了 Notice 应命中 ContextNoticePoster")
	}
	vr, ok := h.(v1.ViewRefresher)
	if !ok {
		t.Fatal("给了 Refresh 应命中 ViewRefresher")
	}

	h.Notify("warn", "job done")
	if notifyTitle != "Aquarius · warn" || notifyBody != "job done" {
		t.Fatalf("Notify 转发 = %q / %q", notifyTitle, notifyBody)
	}
	h.(v1.NoticePoster).PostNotice("info", "legacy note")
	if !noticeCalled || noticeLevel != "info" || noticeText != "legacy note" || noticeSession != "" {
		t.Fatalf("PostNotice 转发 = %q %q session=%q", noticeLevel, noticeText, noticeSession)
	}
	cn.PostNoticeContext(v1.WithSession(context.Background(), "s-7"), "error", "context note")
	if noticeLevel != "error" || noticeText != "context note" || noticeSession != "s-7" {
		t.Fatalf("PostNoticeContext 转发 = %q %q session=%q", noticeLevel, noticeText, noticeSession)
	}
	vr.RefreshView("main")
	if len(refreshed) != 1 || refreshed[0] != "main" {
		t.Fatalf("RefreshView 转发 = %v", refreshed)
	}

	plain := NewHost(HostOptions{Plugin: "p"})
	if _, ok := plain.(v1.ContextNoticePoster); ok {
		t.Fatal("未接 Notice 时不该命中 ContextNoticePoster")
	}
	if _, ok := plain.(v1.ViewRefresher); ok {
		t.Fatal("未接 Refresh 时不该命中 ViewRefresher")
	}
}

// errLLM 模型面错误替身：Generate / Models / Recv 分别返回配置的错误。
type errLLM struct {
	genErr  error
	models  error
	recvErr error
}

func (e *errLLM) Generate(context.Context, v1.GenerateRequest) (v1.Stream, error) {
	if e.genErr != nil {
		return nil, e.genErr
	}
	return errStream{err: e.recvErr}, nil
}

func (e *errLLM) Models(context.Context) ([]v1.ModelInfo, error) {
	return nil, e.models
}

type errStream struct{ err error }

func (s errStream) Recv() (v1.Delta, error) { return v1.Delta{}, s.err }
func (s errStream) Close() error            { return nil }

func TestModelErrorClassification(t *testing.T) {
	// 限流：进密钥池与重试层（同时命中 ErrQuota / ErrTransient），带 RetryAfter。
	l := NewLLM(&errLLM{genErr: fmt.Errorf("wrap: %w", &v1.ModelError{
		Kind: v1.ModelErrorRateLimit, Message: "too many requests", RetryAfter: 7 * time.Second,
	})})
	_, err := l.Generate(context.Background(), port.GenerateRequest{})
	if !errors.Is(err, port.ErrQuota) || !errors.Is(err, port.ErrTransient) {
		t.Fatalf("429 应同时命中 ErrQuota/ErrTransient：%v", err)
	}
	if port.QuotaAfter(err) != 7*time.Second || !strings.Contains(err.Error(), "too many requests") {
		t.Fatalf("配额错误携带不对：%v after=%v", err, port.QuotaAfter(err))
	}

	// 瞬时错误：命中 ErrTransient，不命中 ErrQuota。
	l2 := NewLLM(&errLLM{genErr: &v1.ModelError{Kind: v1.ModelErrorTransient, Message: "502"}})
	_, err = l2.Generate(context.Background(), port.GenerateRequest{})
	if !errors.Is(err, port.ErrTransient) || errors.Is(err, port.ErrQuota) || !strings.Contains(err.Error(), "502") {
		t.Fatalf("瞬时错误分类不对：%v", err)
	}

	// 请求无效 / 上下文溢出：不重试、不换钥匙，消息保留。
	for _, kind := range []v1.ModelErrorKind{v1.ModelErrorInvalidRequest, v1.ModelErrorContextOverflow} {
		err = mapModelError(&v1.ModelError{Kind: kind, Message: "bad request"})
		if errors.Is(err, port.ErrTransient) || errors.Is(err, port.ErrQuota) {
			t.Fatalf("%s 不该可重试：%v", kind, err)
		}
		if err == nil || !strings.Contains(err.Error(), "bad request") {
			t.Fatalf("%s 消息丢了：%v", kind, err)
		}
	}

	// 普通错误原样返回；空错保持 nil；空 Message 回退类别名。
	plain := errors.New("boom")
	if mapModelError(plain) != plain || mapModelError(nil) != nil {
		t.Fatal("普通错误与 nil 不该被改写")
	}
	if got := (&v1.ModelError{Kind: v1.ModelErrorRateLimit}).Error(); got != "rate_limit" {
		t.Fatalf("空 Message 应回退类别名：%q", got)
	}

	// 流式 Recv 的错误同样映射；io.EOF 原样交给内核判正常结束。
	l3 := NewLLM(&errLLM{recvErr: &v1.ModelError{Kind: v1.ModelErrorTransient, Message: "reset"}})
	s, err := l3.Generate(context.Background(), port.GenerateRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Recv(); !errors.Is(err, port.ErrTransient) || !strings.Contains(err.Error(), "reset") {
		t.Fatalf("Recv 瞬时错误没映射：%v", err)
	}
	l4 := NewLLM(&errLLM{recvErr: io.EOF})
	s4, _ := l4.Generate(context.Background(), port.GenerateRequest{})
	if _, err := s4.Recv(); !errors.Is(err, io.EOF) {
		t.Fatalf("Recv 的 io.EOF 应原样：%v", err)
	}
	// Models 也走同一映射。
	l5 := NewLLM(&errLLM{models: &v1.ModelError{Kind: v1.ModelErrorRateLimit, Message: "slow"}})
	if _, err := l5.Models(context.Background()); !errors.Is(err, port.ErrQuota) {
		t.Fatalf("Models 错误没映射：%v", err)
	}
}

type passwordSettings struct{}

func (passwordSettings) Sections() []v1.SettingsSection {
	return []v1.SettingsSection{{ID: "auth", Title: "鉴权", Rows: []v1.SettingsRow{
		{Key: "token", Label: "令牌", Kind: v1.FieldPassword},
	}}}
}
func (passwordSettings) ApplySettings(context.Context, v1.SettingsPatch) error { return nil }

func TestSettingsPasswordKindPreserved(t *testing.T) {
	secs := NewSettings("demo", passwordSettings{}).Sections()
	if len(secs) != 1 || len(secs[0].Rows) != 1 {
		t.Fatalf("分区/行不对：%+v", secs)
	}
	if secs[0].Rows[0].Kind != port.PluginFieldPassword {
		t.Fatalf("密码种类应保留，得到 %q", secs[0].Rows[0].Kind)
	}
}
