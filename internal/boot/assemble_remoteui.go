//go:build !nogui

package boot

// 远程界面端装配（SRV3b）：本机只留窗口、主题偏好、运行日志与设备身份，
// 不装配本地会话存储、模型、插件、任务、审计；一切会话数据经 remoteui 与服务器同步。

import (
	"context"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/adapter/remoteui"
	"github.com/Tonyjh07/Aquarius/internal/adapter/uigui"
	"github.com/Tonyjh07/Aquarius/internal/boot/logging"
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// runRemoteUI 跑界面端：连 -connect 指定的服务器直到窗口关闭或进程收到中断。
func (w *wiring) runRemoteUI(ctx context.Context) int {
	if strings.TrimSpace(w.connect) == "" {
		return w.abort("%s", i18n.T("cmd.boot.err.connect_required"))
	}
	identity, err := remoteui.EnsureIdentity(
		filepath.Join(w.profileDir, "ui_identity.json"), w.devName, runtime.GOOS)
	if err != nil {
		return w.abort("%v", err)
	}
	rc, err := remoteui.New(remoteui.Options{
		BaseURL:  w.connect,
		Token:    w.token,
		ClientID: identity.ClientID,
		Name:     identity.Name,
		Platform: identity.Platform,
		Log: func(format string, args ...any) {
			w.noteText(logging.LevelInfo, logging.UI, "log.ui.remote_event", "log.act.skip",
				fmt.Sprintf(format, args...))
		},
	})
	if err != nil {
		return w.abort("%v", err)
	}
	ui := uigui.New(uigui.Options{
		Log:         w.logFrom,
		StartupMark: w.markStartup,
		Status:      rc.Status,
		Activity: func() uigui.ActivitySnapshot {
			focus, acts := rc.Activity()
			snap := uigui.ActivitySnapshot{Focus: focus}
			for _, a := range acts {
				snap.Sessions = append(snap.Sessions, uigui.SessionActivity{
					ID: a.ID, Busy: a.Busy, Done: a.Done, Pending: a.Pending,
				})
			}
			return snap
		},
		Settings:     rc.Settings,
		Tree:         rc.Tree(),
		Lister:       remoteLister{c: rc},
		PosFile:      filepath.Join(w.profileDir, "gui_pos.json"),
		Hotkey:       w.cfg.UI.Hotkey,
		Placeholder:  w.cfg.UI.InputPlaceholder,
		Keys:         w.keys,
		Theme:        w.cfg.UI.Theme,
		ThemePreset:  w.cfg.UI.ThemePreset,
		Scale:        w.cfg.UI.Scale,
		FontSize:     w.cfg.UI.FontSize,
		WindowWidth:  w.cfg.UI.WindowWidth,
		WindowHeight: w.cfg.UI.WindowHeight,
		Version:      w.version,
	})
	rc.Bind(ui)
	w.note(logging.LevelInfo, logging.UI, "log.ui.remote_started", "log.act.start",
		"url", w.connect, "name", identity.Name, "id", identity.ClientID)
	rc.Start(ctx)
	select {
	case <-ctx.Done():
	case <-rc.Done():
	}
	_ = ui.Close()
	rc.Close()
	w.note(logging.LevelInfo, logging.UI, "log.ui.remote_stopped", "log.act.exit")
	return 0
}

// remoteLister 把远程会话列表适配给历史窗左栏。
type remoteLister struct{ c *remoteui.Client }

func (l remoteLister) List() []port.SessionSummary { return l.c.SessionsList() }
