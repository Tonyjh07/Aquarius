package boot

import (
	"github.com/Tonyjh07/Aquarius/internal/adapter/ctl"
	"github.com/Tonyjh07/Aquarius/internal/boot/logging"
)

// startCtlServer 起本地控制台 socket；失败只记日志，不影响会话主流程。
func (w *wiring) startCtlServer() {
	if w.ctlServer != nil || w.ctlEvents == nil || w.sessHost == nil {
		return
	}
	instance := w.profileName
	if instance == "" {
		instance = ctl.DefaultInstance
	}
	srv, err := ctl.Listen(instance, &ctlBackend{w: w})
	if err != nil {
		w.note(logging.LevelWarn, logging.Ctl, "log.ctl.unavailable",
			"log.act.continue", "err", err)
		return
	}
	w.ctlServer = srv
	w.note(logging.LevelInfo, logging.Ctl, "log.ctl.listening",
		"log.act.start", "instance", instance, "socket", srv.Path())
}

func (w *wiring) closeCtlServer() {
	if w.ctlServer == nil {
		return
	}
	_ = w.ctlServer.Close()
	w.ctlServer = nil
}
