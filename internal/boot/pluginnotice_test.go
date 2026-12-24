package boot

import (
	"context"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
	v1 "github.com/Tonyjh07/Aquarius/pluginapi"
)

// pluginNoticeUI 只记录 Emit 的前端替身（其余 uiFrontend 方法由嵌入接口占位）。
type pluginNoticeUI struct {
	uiFrontend
	events []port.Event
}

func (u *pluginNoticeUI) Emit(_ context.Context, ev port.Event) error {
	u.events = append(u.events, ev)
	return nil
}

// TestPluginHostNotifyNoticeRefresh PLGDX 接线：Host.Notify 走进程内通知口（output.notify
// 关时静默）、Host 包出带/不带 ctx 的 NoticePoster 与 ViewRefresher、来源标 plugin:<name>。
func TestPluginHostNotifyNoticeRefresh(t *testing.T) {
	i18n.Use(i18n.SelectionZh)
	defer i18n.Use(i18n.SelectionZh)

	fp := &fakePresenter{}
	w := &wiring{
		profileDir: t.TempDir(),
		lang:       i18n.LangZh,
		presenter:  &outputsPresenter{inner: fp},
	}
	notifier := &fakeNotifier{can: true}
	w.notifier = notifier
	h := w.pluginHostFor(nil)(v1.Manifest{Name: "demo"})

	// 系统通知：走进程内通知口，正文压单行并剔除控制字符；旧接口没有会话上下文。
	h.Notify("warn", "line1\nline2\x07")
	if len(notifier.calls) != 1 {
		t.Fatalf("Notify 调用次数 = %d, want 1", len(notifier.calls))
	}
	c := notifier.calls[0]
	if !strings.Contains(c.title, "warn") || c.body != "line1 line2" || c.session != "" {
		t.Fatalf("通知内容 = %q / %q session=%q", c.title, c.body, c.session)
	}
	// 关掉 output.notify（w.notifier 为 nil）后插件通知静默，不报错不记录。
	w.notifier = nil
	h.Notify("warn", "关掉后不该发出")
	if len(notifier.calls) != 1 {
		t.Fatalf("通知关闭后仍发送了：%d", len(notifier.calls))
	}

	// 消息流内联提示：旧签名无会话；带 ctx 的版本取会话身份；来源固定 plugin:<name>。
	np, ok := h.(v1.NoticePoster)
	if !ok {
		t.Fatal("Host 应实现 NoticePoster")
	}
	np.PostNotice("info", "legacy note")
	cn, ok := h.(v1.ContextNoticePoster)
	if !ok {
		t.Fatal("Host 应实现 ContextNoticePoster")
	}
	ctx := port.WithSessionID(context.Background(), "s-9")
	cn.PostNoticeContext(ctx, "info", "context note")
	if len(fp.events) != 2 {
		t.Fatalf("提示事件数 = %d, want 2：%+v", len(fp.events), fp.events)
	}
	n0, ok := fp.events[0].(port.NoticeEvent)
	if !ok || n0.Source != "plugin:demo" || n0.Session != "" || !strings.Contains(n0.Text, "legacy note") {
		t.Fatalf("旧提示事件 = %+v", fp.events[0])
	}
	n1, ok := fp.events[1].(port.NoticeEvent)
	if !ok || n1.Source != "plugin:demo" || n1.Session != "s-9" || !strings.Contains(n1.Text, "context note") {
		t.Fatalf("带会话提示事件 = %+v", fp.events[1])
	}
	if !strings.Contains(n1.Text, "demo") {
		t.Fatalf("提示文案应带插件归属：%q", n1.Text)
	}
	// 空文本不发。
	cn.PostNoticeContext(ctx, "info", "   ")
	if len(fp.events) != 2 {
		t.Fatalf("空提示不应发事件：%+v", fp.events)
	}

	// 面板重绘：只把 (plugin, viewID) 交给前端，由前端判断窗口是否开着。
	ui := &pluginNoticeUI{}
	w.ui = ui
	vr, ok := h.(v1.ViewRefresher)
	if !ok {
		t.Fatal("Host 应实现 ViewRefresher")
	}
	vr.RefreshView("main")
	vr.RefreshView("")
	if len(ui.events) != 1 {
		t.Fatalf("重绘事件数 = %d, want 1：%+v", len(ui.events), ui.events)
	}
	rv, ok := ui.events[0].(port.RefreshViewEvent)
	if !ok || rv.Plugin != "demo" || rv.ViewID != "main" {
		t.Fatalf("重绘事件 = %+v", ui.events[0])
	}
}
