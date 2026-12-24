package boot

// pluginnotice.go 插件作者面的通知与面板重绘接线（PLGDX，设计 §16.2）。
//
// 系统通知走现有进程内通知口（D415，output.notify 同时是总开关）；消息流内联提示
// 进入现有 NoticeEvent 管线，带 ctx 的版本按 ctx 内的会话身份投递，来源固定
// plugin:<name>；面板重绘只请求宿主对指定视图重拉一帧，不碰别的插件。

import (
	"context"
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/adapter/uicommon"
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// pluginNotify 实现 Host.Notify：未启 output.notify 或前端无进程内通知能力时
// w.notifier 为 nil，静默丢弃（插件 Host.Notify 没有错误返回）。正文压成单行摘要并
// 剔除控制序列，与内置通知输出器同口径；会话位留空（旧接口没有 ctx），点击通知只
// 呼出窗口。
func (w *wiring) pluginNotify(title, body string) error {
	n := w.notifier
	if n == nil {
		return nil
	}
	text := collapseNoticeLine(body)
	if text == "" {
		return nil
	}
	return n.Notify(collapseNoticeLine(title), text, "")
}

// collapseNoticeLine 单行摘要：先把空白压成空格，再剥离控制序列（与内置通知输出器同口径）。
func collapseNoticeLine(s string) string {
	return uicommon.SanitizeControl(strings.Join(strings.Fields(s), " "), uicommon.DropLayout)
}

// pluginNotice 实现 NoticePoster / ContextNoticePoster：消息流内联提示。会话取 ctx 里
// 的宿主会话身份（有则盖到事件上，无则按插件级提示走全局事件）；来源标成
// plugin:<name>，呈现时在文案前标明插件归属。
func (w *wiring) pluginNotice(ctx context.Context, name, level, text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ev := port.NoticeEvent{
		Text:   i18n.Tf("ui.notice.plugin", "name", name, "text", text),
		Source: "plugin:" + name,
	}
	if id, ok := port.SessionIDFrom(ctx); ok && id != "" {
		ev.Session = id
	}
	if w.presenter != nil {
		_ = w.presenter.Emit(ctx, ev)
	}
}

// pluginRefresh 实现 ViewRefresher：只把请求发给前端界面；具体是否开着对应
// (plugin, viewID) 面板、是否合并到下一帧由前端判断。视图未知或窗口未开即 no-op。
func (w *wiring) pluginRefresh(name, viewID string) {
	if viewID == "" || w.ui == nil {
		return
	}
	_ = w.ui.Emit(context.Background(), port.RefreshViewEvent{Plugin: name, ViewID: viewID})
}
