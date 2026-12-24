package boot

import (
	"context"
	"io"

	"github.com/Tonyjh07/Aquarius/internal/adapter/ctl"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// ctlTapPresenter 把每条 UI 事件投影进控制台流水，再原样交给内层呈现器。
type ctlTapPresenter struct {
	inner port.Presenter
	log   *ctl.EventLog
}

func (t *ctlTapPresenter) Emit(ctx context.Context, ev port.Event) error {
	if t.log != nil {
		t.log.Record(ev)
	}
	return t.inner.Emit(ctx, ev)
}

// wrapPresenterTap 在 presenter 链最内层（输出器与焦点门之间）记录事件。
func (w *wiring) wrapPresenterTap(inner port.Presenter) port.Presenter {
	if w.ctlEvents == nil {
		return inner
	}
	return &ctlTapPresenter{inner: inner, log: w.ctlEvents}
}

// ctlSayUI 只给 Say 加旁路记录：命令回执不走 presenter 链，控制台也要看得到。
type ctlSayUI struct {
	uiFrontend
	events *ctl.EventLog
}

func (c ctlSayUI) Say(text string) {
	if c.events != nil && text != "" {
		c.events.Record(port.NoticeEvent{Text: text})
	}
	c.uiFrontend.Say(text)
}

func (w *wiring) ensureCtlRuntime() {
	if w.ctlEvents == nil {
		w.ctlEvents = ctl.NewEventLog(0)
	}
	if w.ctlConfirms == nil {
		w.ctlConfirms = newConfirmBroker(w.ctlEvents)
	}
}

func (w *wiring) wrapCtlUI() {
	w.ensureCtlRuntime()
	if w.ui == nil {
		return
	}
	w.ui = ctlSayUI{uiFrontend: w.ui, events: w.ctlEvents}
}

func isCtlCmd(args []string) bool {
	return len(args) > 0 && args[0] == "ctl"
}

// runSubcommand 在 flag 解析与摘控制台之前分流不需要装配的子命令。
func runSubcommand(args []string, stdin io.Reader, stdout, stderr io.Writer) (int, bool) {
	if isReplayCmd(args) {
		return runReplay(args[1:], stdout, stderr), true
	}
	if isCtlCmd(args) {
		return ctl.Run(args[1:], stdin, stdout, stderr), true
	}
	if isBackupCmd(args) {
		return runBackupCLI(args[1:], stdin, stdout, stderr), true
	}
	return 0, false
}
