//go:build !nogui

package boot

// remoteui_connect.go 界面端连接解析与管理面：本地 ui_connect.json 存服务器地址与设备名
// （令牌不落盘），启动时无 -connect 且无保存连接则打开「连接到服务器」窗；运行期的
// 断开/重连/更换服务器经设置窗「关于」页的 ConnectionAdmin 落到这里。

import (
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/Tonyjh07/Aquarius/internal/adapter/remoteui"
	"github.com/Tonyjh07/Aquarius/internal/adapter/uigui"
	"github.com/Tonyjh07/Aquarius/internal/boot/logging"
	"github.com/Tonyjh07/Aquarius/internal/port/uiapi"
	"github.com/Tonyjh07/Aquarius/internal/port/wire"
)

// connectWindowRunner 启动期连接窗宿主：默认 = uigui.RunConnectWindow（真窗）；测试换假
// 实现（与 setupWindowRunner 同一套约定，不得在测试里真开窗）。
var connectWindowRunner = uigui.RunConnectWindow

// uiConnectTarget 界面端本次运行要连的服务器、访问令牌与设备名（令牌只在内存里）。
type uiConnectTarget struct {
	URL   string
	Token string
	Name  string
}

// resolveUIConnect 决定界面端连哪台服务器：
//  1. -connect（可带 -name）显式指定，优先于保存的连接；
//  2. profile 下 ui_connect.json 保存的连接（-name 可覆盖本次设备名）；
//  3. 都没有或文件不可用时打开「连接到服务器」窗，提交后把地址与设备名写回 ui_connect.json。
//
// 令牌每处都不落盘：-token > 环境变量 AQUARIUS_TOKEN；连接窗里填的令牌只用于本次运行。
// canceled=true 表示用户关掉了连接窗（调用方安静退出）。
func (w *wiring) resolveUIConnect() (target uiConnectTarget, canceled bool, err error) {
	token := strings.TrimSpace(w.token)
	if token == "" {
		token = strings.TrimSpace(os.Getenv("AQUARIUS_TOKEN"))
	}
	if raw := strings.TrimSpace(w.connect); raw != "" {
		norm, err := wire.NormalizeBaseURL(raw)
		if err != nil {
			return uiConnectTarget{}, false, err
		}
		return uiConnectTarget{URL: norm, Token: token, Name: strings.TrimSpace(w.devName)}, false, nil
	}
	path := filepath.Join(w.profileDir, remoteui.ConnectFileName)
	saved, found, loadErr := remoteui.LoadConnect(path)
	if loadErr != nil {
		w.note(logging.LevelWarn, logging.UI, "log.ui.remote_bad_connect", "log.act.skip", "err", loadErr)
	}
	if found {
		name := strings.TrimSpace(w.devName)
		if name == "" {
			name = saved.Name
		}
		return uiConnectTarget{URL: saved.URL, Token: token, Name: name}, false, nil
	}
	theme, preset := "", ""
	if w.cfg != nil {
		theme, preset = w.cfg.UI.Theme, w.cfg.UI.ThemePreset
	}
	out, err := connectWindowRunner(uiapi.ConnectRequest{
		Theme:       theme,
		ThemePreset: preset,
		Name:        strings.TrimSpace(w.devName),
		Token:       token,
		Check:       wire.NormalizeBaseURL,
	})
	if err != nil {
		return uiConnectTarget{}, false, err
	}
	if !out.OK {
		return uiConnectTarget{}, true, nil
	}
	norm, err := wire.NormalizeBaseURL(out.URL)
	if err != nil {
		return uiConnectTarget{}, false, err
	}
	name := strings.TrimSpace(out.Name)
	if err := remoteui.SaveConnect(path, remoteui.ConnectConfig{URL: norm, Name: name}); err != nil {
		return uiConnectTarget{}, false, err
	}
	return uiConnectTarget{URL: norm, Token: strings.TrimSpace(out.Token), Name: name}, false, nil
}

// remoteConnAdmin 界面端连接管理面（设置窗「关于」页的远程连接区）。
type remoteConnAdmin struct {
	w            *wiring
	rc           *remoteui.Client
	clientID     string
	identityPath string
	connectPath  string

	mu    sync.Mutex
	token string
}

var _ uiapi.ConnectionAdmin = (*remoteConnAdmin)(nil)

// newRemoteConnAdmin 建连接管理面；token 是本次运行当前持有的访问令牌（不写磁盘）。
func newRemoteConnAdmin(w *wiring, rc *remoteui.Client, clientID, identityPath, connectPath, token string) *remoteConnAdmin {
	return &remoteConnAdmin{
		w: w, rc: rc, clientID: clientID, identityPath: identityPath, connectPath: connectPath, token: token,
	}
}

// Snapshot 当前连接状态。
func (a *remoteConnAdmin) Snapshot() uiapi.ConnectionSnapshot {
	url, name, connected, paused, tokenSet, errText := a.rc.ConnState()
	return uiapi.ConnectionSnapshot{
		URL: url, Name: name, ClientID: a.clientID,
		Connected: connected, Paused: paused, TokenSet: tokenSet, LastError: errText,
	}
}

// Reconnect 恢复并立即重连。
func (a *remoteConnAdmin) Reconnect() { a.rc.Reconnect() }

// SetPaused 手动断开 / 恢复。
func (a *remoteConnAdmin) SetPaused(paused bool) {
	a.rc.SetPaused(paused)
	if paused {
		a.w.note(logging.LevelInfo, logging.UI, "log.ui.remote_paused", "log.act.skip")
		return
	}
	a.w.note(logging.LevelInfo, logging.UI, "log.ui.remote_resumed", "log.act.start")
}

// SetServer 切换服务器与设备名：写回 ui_connect.json（地址与设备名）、更新身份文件里的
// 设备名，然后切端点并立即重连。token 为空时：同址沿用当前令牌，换址改读环境变量
// AQUARIUS_TOKEN（令牌永不写盘）。
func (a *remoteConnAdmin) SetServer(url, name, token string) error {
	norm, err := wire.NormalizeBaseURL(url)
	if err != nil {
		return err
	}
	a.mu.Lock()
	newToken := strings.TrimSpace(token)
	if newToken == "" {
		if norm == a.rc.BaseURL() {
			newToken = a.token
		} else {
			newToken = strings.TrimSpace(os.Getenv("AQUARIUS_TOKEN"))
		}
	}
	a.mu.Unlock()
	newName := strings.TrimSpace(name)
	if newName == "" {
		newName = a.rc.ClientName()
	}
	if err := remoteui.SaveConnect(a.connectPath, remoteui.ConnectConfig{URL: norm, Name: newName}); err != nil {
		return err
	}
	ident, err := remoteui.EnsureIdentity(a.identityPath, newName, "")
	if err != nil {
		return err
	}
	a.mu.Lock()
	a.token = newToken
	a.mu.Unlock()
	a.rc.SetName(ident.Name)
	if err := a.rc.Switch(norm, newToken); err != nil {
		return err
	}
	a.w.note(logging.LevelInfo, logging.UI, "log.ui.remote_switched", "log.act.start", "url", norm)
	return nil
}
