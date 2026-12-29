package remoteui

// control.go 客户端运行期的连接控制：手动断开/恢复、立即重连、切换服务器与设备名。
// 设置窗「关于」页的远程连接区经装配根管理面调到这里；所有方法可由任意 goroutine 调用。

import (
	"context"
	"errors"
	"fmt"

	"github.com/Tonyjh07/Aquarius/internal/adapter/httplink"
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
	"github.com/Tonyjh07/Aquarius/internal/port/wire"
)

// BaseURL 当前连接的服务器根地址。
func (c *Client) BaseURL() string { return c.api.BaseURL() }

// TokenSet 当前是否带访问令牌。
func (c *Client) TokenSet() bool { return c.api.TokenSet() }

// ClientName 当前设备名（上行握手与确认归属使用）。
func (c *Client) ClientName() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.name
}

// SetName 更新设备名（下一次上行请求与握手里生效，不强制断开）。
func (c *Client) SetName(name string) {
	c.mu.Lock()
	c.name = name
	c.mu.Unlock()
}

// Paused 是否处于手动断开状态。
func (c *Client) Paused() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.paused
}

// LastError 最近一次连接失败的原因（连上后清空）。
func (c *Client) LastError() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lastErr
}

// SetPaused 手动断开（paused=true）或恢复连接。断开时正在跑的连接立即中止且不再重试；
// 恢复后立刻重连。
func (c *Client) SetPaused(paused bool) {
	c.mu.Lock()
	if c.paused == paused {
		c.mu.Unlock()
		return
	}
	c.paused = paused
	var cancelConn context.CancelFunc
	if paused {
		cancelConn = c.connCancel
	}
	c.mu.Unlock()
	if cancelConn != nil {
		cancelConn()
	}
	c.kick()
}

// Reconnect 恢复连接并立即重试（清掉退避等待）：在连状态下会断开当前连接重新握手。
func (c *Client) Reconnect() {
	c.mu.Lock()
	c.paused = false
	c.lastErr = nil
	cancelConn := c.connCancel
	c.mu.Unlock()
	if cancelConn != nil {
		cancelConn()
	}
	c.kick()
}

// Switch 切换到新的服务器地址与令牌：更新端点、清空旧服务器的视图与缓存，立即重连。
// 地址按界面端连接规则校验与规范化。
func (c *Client) Switch(baseURL, token string) error {
	norm, err := wire.NormalizeBaseURL(baseURL)
	if err != nil {
		return err
	}
	// 先停下当前连接：取消在途请求，再重置协议状态（持 opMu 防与在下行事件处理并发打架）。
	c.mu.Lock()
	cancelConn := c.connCancel
	c.mu.Unlock()
	if cancelConn != nil {
		cancelConn()
	}
	c.opMu.Lock()
	c.cancelAllConfirmsLocked()
	c.opMu.Unlock()

	c.mu.Lock()
	prevCurrent := c.current
	c.current = ""
	c.sessions = nil
	c.connID = ""
	c.connected = false
	c.seq = 0
	c.status = nil
	c.settings = nil
	c.participants = nil
	c.clients = nil
	c.live = nil
	c.busy = map[string]bool{}
	c.prevBusy = map[string]bool{}
	c.done = map[string]uint64{}
	c.pending = map[string]wire.ConfirmRequest{}
	c.pendingCxl = map[string]context.CancelFunc{}
	c.seen = map[string]bool{}
	c.tree = port.TreeGraph{}
	c.treeOK = false
	c.editActive = false
	c.editCount = 0
	c.nodeTexts = map[conversation.MessageID]string{}
	c.lastErr = nil
	c.paused = false
	c.mu.Unlock()

	c.api.SetEndpoint(norm, token)
	if prevCurrent != "" {
		c.emit(port.WithSession(port.ClearEvent{}, conversation.ID(prevCurrent)))
	} else {
		c.emit(port.ClearEvent{})
	}
	c.updateInterrupt()
	c.kick()
	return nil
}

// kick 唤醒重连循环：在等退避计时或暂停时立刻恢复。
func (c *Client) kick() {
	select {
	case c.wakeCh <- struct{}{}:
	default:
	}
}

// recordErr 记下连接失败原因（nil = 清空）。
func (c *Client) recordErr(err error) {
	c.mu.Lock()
	c.lastErr = err
	c.mu.Unlock()
}

// stateText 把连接失败原因翻成一句用户面说明（关于页状态行用）。
func stateText(err error) string {
	if err == nil {
		return ""
	}
	var he *httplink.HTTPError
	if errors.As(err, &he) {
		if he.Status == 401 || he.Status == 403 {
			return i18n.T("remote.state.auth_failed")
		}
		return i18n.Tf("remote.state.http_failed", "status", he.Status)
	}
	return fmt.Sprintf("%s", i18n.T("remote.state.unreachable"))
}

// ConnState 连接状态快照的原始材料（装配根的管理面把它翻成 uiapi.ConnectionSnapshot）。
func (c *Client) ConnState() (url, name string, connected, paused, tokenSet bool, errText string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.api.BaseURL(), c.name, c.connected, c.paused, c.api.TokenSet(), stateText(c.lastErr)
}
