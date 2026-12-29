// Package remoteui 桌面界面端的远程适配器：经 httplink 协议连服务器，维护本端订阅与
// 每会话快照缓存，向 uigui 提供只读投影，并把输入、确认、停止与会话操作发回服务器。
package remoteui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/adapter/httplink"
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
	"github.com/Tonyjh07/Aquarius/internal/port/wire"
)

// Front 适配器驱动的界面端面：uigui 实现它（事件、文本、确认、输入、停止键状态）。
type Front interface {
	Emit(ctx context.Context, ev port.Event) error
	Say(text string)
	Confirm(ctx context.Context, req port.ConfirmRequest) (port.ConfirmAnswer, error)
	Next(ctx context.Context) (port.UserInput, error)
	SetInterrupt(fn func())
}

// Options 远程界面端适配器参数。
type Options struct {
	BaseURL  string
	Token    string
	ClientID string
	Name     string
	Platform string
	Log      func(format string, args ...any)
	// RetryMin / RetryMax 断线重连退避（零值用 500ms / 10s；测试可调短）。
	RetryMin time.Duration
	RetryMax time.Duration
	// HTTP 测试注入；nil 用默认客户端。
	HTTP *http.Client
}

// Client 远程界面端适配器。零值不可用，用 New 建。
type Client struct {
	opts  Options
	api   *httplink.APIClient
	front Front

	// opMu 串行化「重取快照 / 切订阅 / 应用下行事件」三类协议动作（不保护字段读取）。
	opMu sync.Mutex
	// mu 保护下列字段；UI 回调只在这里短暂读取，绝不跨网络请求持有。
	mu           sync.Mutex
	current      string
	sessions     []httplink.SessionItem
	connID       string
	connected    bool
	seq          int64
	status       *httplink.StatusView
	settings     *httplink.SessionSettings
	participants []httplink.ParticipantInfo
	clients      []httplink.ClientInfo
	live         *httplink.LiveDraft
	busy         map[string]bool
	prevBusy     map[string]bool
	done         map[string]uint64
	pending      map[string]wire.ConfirmRequest
	pendingCxl   map[string]context.CancelFunc
	seen         map[string]bool
	tree         port.TreeGraph
	treeOK       bool
	editActive   bool
	editCount    int
	nodeTexts    map[conversation.MessageID]string

	// name 设备名（可由设置窗改名）；paused 手动断开；lastErr 最近一次连接失败。
	name       string
	paused     bool
	lastErr    error
	connCancel context.CancelFunc
	// wakeCh 唤醒重连循环（立即重连 / 从暂停恢复 / 退出等待）；缓冲 1，重复只留一次。
	wakeCh chan struct{}

	ctx      context.Context
	cancel   context.CancelFunc
	wg       sync.WaitGroup
	start    sync.Once
	closed   bool
	doneOnce sync.Once
	doneCh   chan struct{}
}

// New 建远程客户端并绑定身份。
func New(opts Options) (*Client, error) {
	if strings.TrimSpace(opts.BaseURL) == "" {
		return nil, errors.New("remoteui: server URL is required")
	}
	if opts.ClientID == "" {
		return nil, errors.New("remoteui: client identity is required")
	}
	if opts.RetryMin <= 0 {
		opts.RetryMin = 500 * time.Millisecond
	}
	if opts.RetryMax <= 0 {
		opts.RetryMax = 10 * time.Second
	}
	if opts.Platform == "" {
		opts.Platform = "desktop"
	}
	return &Client{
		opts:       opts,
		api:        httplink.NewClient(httplink.ClientOptions{BaseURL: opts.BaseURL, Token: opts.Token, HTTP: opts.HTTP}),
		name:       opts.Name,
		wakeCh:     make(chan struct{}, 1),
		busy:       map[string]bool{},
		prevBusy:   map[string]bool{},
		done:       map[string]uint64{},
		pending:    map[string]wire.ConfirmRequest{},
		pendingCxl: map[string]context.CancelFunc{},
		seen:       map[string]bool{},
		nodeTexts:  map[conversation.MessageID]string{},
		doneCh:     make(chan struct{}),
	}, nil
}

// Bind 绑定界面端（uigui），必须在 Start 前调用。
func (c *Client) Bind(f Front) { c.front = f }

// Start 启动 SSE 主循环与用户输入泵；ctx 取消即收尾。重复调用是空操作。
func (c *Client) Start(ctx context.Context) {
	c.start.Do(func() {
		c.ctx, c.cancel = context.WithCancel(ctx)
		c.wg.Add(2)
		go func() {
			defer c.wg.Done()
			c.runLoop(c.ctx)
		}()
		go func() {
			defer c.wg.Done()
			c.inputLoop(c.ctx)
		}()
	})
}

// Close 停止全部后台动作。
func (c *Client) Close() {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	cancel := c.cancel
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	c.wg.Wait()
}

func (c *Client) logf(format string, args ...any) {
	if c.opts.Log != nil {
		c.opts.Log(format, args...)
	}
}

func (c *Client) say(text string) {
	if c.front != nil && text != "" {
		c.front.Say(text)
	}
}

func (c *Client) emit(ev port.Event) {
	if c.front == nil {
		return
	}
	_ = c.front.Emit(context.Background(), ev)
}

func (c *Client) postJSON(ctx context.Context, path string, body map[string]any) ([]byte, error) {
	payload := map[string]any{}
	for k, v := range body {
		payload[k] = v
	}
	payload["client_id"] = c.opts.ClientID
	payload["name"] = c.ClientName()
	payload["platform"] = c.opts.Platform
	var raw json.RawMessage
	if err := c.api.Do(ctx, http.MethodPost, path, nil, payload, &raw); err != nil {
		return nil, err
	}
	return raw, nil
}

func (c *Client) getJSON(ctx context.Context, path string, q url.Values, out any) error {
	return c.api.Do(ctx, http.MethodGet, path, q, nil, out)
}

// Current 本端当前订阅的会话 ID。
func (c *Client) Current() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.current
}

// Connected 是否已连上 SSE。
func (c *Client) Connected() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.connected
}

// ---------------------------------------------------------------------------
// SSE 主循环与重连
// ---------------------------------------------------------------------------

func (c *Client) runLoop(ctx context.Context) {
	backoff := c.opts.RetryMin
	failed := false
	for {
		if ctx.Err() != nil {
			return
		}
		if c.Paused() {
			// 手动断开：不重试，等恢复/重连/退出。
			if !c.waitWake(ctx) {
				return
			}
			backoff, failed = c.opts.RetryMin, false
			continue
		}
		connCtx, cancel := context.WithCancel(ctx)
		c.mu.Lock()
		c.connCancel = cancel
		c.mu.Unlock()
		connected := c.connectionOnce(connCtx)
		cancel()
		c.mu.Lock()
		c.connCancel = nil
		c.mu.Unlock()
		if ctx.Err() != nil {
			return
		}
		if c.Paused() {
			continue
		}
		// 刚被重连/切换唤醒过：不播报倒计时，直接再连一次。
		if c.drainWake() {
			backoff, failed = c.opts.RetryMin, false
			continue
		}
		if connected {
			backoff = c.opts.RetryMin
			failed = false
		} else if !failed {
			c.say(i18n.Tf("remote.connecting", "url", c.api.BaseURL()))
			failed = true
		}
		c.logf("remoteui: disconnected, retrying in %v", backoff)
		c.say(i18n.Tf("remote.disconnected", "sec", fmt.Sprintf("%.0f", backoff.Seconds())))
		t := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-c.wakeCh:
			t.Stop()
			backoff, failed = c.opts.RetryMin, false
			continue
		case <-t.C:
		}
		backoff *= 2
		if backoff > c.opts.RetryMax {
			backoff = c.opts.RetryMax
		}
	}
}

// waitWake 暂停态下等唤醒（重连、退出）；ctx 结束返回 false。
func (c *Client) waitWake(ctx context.Context) bool {
	select {
	case <-ctx.Done():
		return false
	case <-c.wakeCh:
		return true
	}
}

// drainWake 取走一条积压的唤醒信号（没有则立即返回 false）。
func (c *Client) drainWake() bool {
	select {
	case <-c.wakeCh:
		return true
	default:
		return false
	}
}

// connectionOnce 连一次并读流直到断开；返回值表示本次连上过（收到 hello）。
func (c *Client) connectionOnce(ctx context.Context) bool {
	if err := c.initSession(ctx); err != nil {
		if ctx.Err() == nil {
			c.recordErr(err)
		}
		c.logf("remoteui: connect %s: %v", c.api.BaseURL(), err)
		return false
	}
	session := c.currentID()

	q := url.Values{}
	q.Set("session", session)
	q.Set("client_id", c.opts.ClientID)
	if name := c.ClientName(); name != "" {
		q.Set("name", name)
	}
	if c.opts.Platform != "" {
		q.Set("platform", c.opts.Platform)
	}
	es, err := c.api.Events(ctx, q)
	if err != nil {
		if ctx.Err() == nil {
			c.recordErr(err)
		}
		c.logf("remoteui: events: %v", err)
		return false
	}
	defer es.Close()

	gotHello := false
	for {
		name, data, err := es.Next()
		if err != nil {
			break
		}
		switch name {
		case "hello":
			var h wire.Hello
			if json.Unmarshal(data, &h) == nil {
				gotHello = true
				c.handleHello(ctx, h)
			}
		case "ev":
			c.handleEnvelope(ctx, data)
		}
	}
	c.dropConnection()
	return gotHello
}

// initSession 选本端初始会话：已记住且仍存在就沿用，否则取服务器快照指向的会话或列表首条。
func (c *Client) initSession(ctx context.Context) error {
	var sv httplink.SessionsView
	q := url.Values{}
	cur := c.currentID()
	if cur != "" {
		q.Set("session", cur)
	}
	if err := c.getJSON(ctx, "/sessions", q, &sv); err != nil {
		return err
	}
	c.opMu.Lock()
	defer c.opMu.Unlock()
	c.applySessionsLocked(sv)
	if cur != "" && sv.Available {
		found := false
		for _, it := range sv.Sessions {
			if it.ID == cur {
				found = true
				break
			}
		}
		if !found {
			cur = ""
		}
	}
	if cur == "" {
		var snap httplink.Snapshot
		if err := c.getJSON(ctx, "/snapshot", nil, &snap); err == nil && snap.Session != "" {
			cur = snap.Session
		}
		if cur == "" && len(sv.Sessions) > 0 {
			cur = sv.Sessions[0].ID
		}
	}
	if cur != "" {
		c.mu.Lock()
		c.current = cur
		c.mu.Unlock()
	}
	return nil
}

// handleHello 握手：记录连接 ID/水位，重取快照并按快照重放本端视图（断线重连一致）。
func (c *Client) handleHello(ctx context.Context, h wire.Hello) {
	c.opMu.Lock()
	defer c.opMu.Unlock()
	c.mu.Lock()
	c.connID = h.ClientID
	c.connected = true
	c.lastErr = nil
	if h.Session != "" && c.current == "" {
		c.current = h.Session
	}
	if h.Seq > c.seq {
		c.seq = h.Seq
	}
	c.mu.Unlock()
	c.say(i18n.Tf("remote.connected", "url", c.api.BaseURL()))
	c.reloadLocked(ctx, true)
}

// dropConnection 连接断开：清在线状态并取消本端正在显示的确认（重连后由快照补发）。
func (c *Client) dropConnection() {
	c.mu.Lock()
	c.connected = false
	c.connID = ""
	c.clients = nil
	c.mu.Unlock()
	c.opMu.Lock()
	c.cancelAllConfirmsLocked()
	c.opMu.Unlock()
}

func (c *Client) cancelAllConfirmsLocked() {
	for id, cancel := range c.pendingCxl {
		cancel()
		delete(c.pendingCxl, id)
	}
	c.mu.Lock()
	c.pending = map[string]wire.ConfirmRequest{}
	c.mu.Unlock()
}

// reloadLocked 重取会话列表、当前会话快照与树；resetView=true 时清屏回放（调用方持 opMu）。
func (c *Client) reloadLocked(ctx context.Context, resetView bool) {
	cur := c.currentID()
	q := url.Values{}
	if cur != "" {
		q.Set("session", cur)
	}
	var sv httplink.SessionsView
	if err := c.getJSON(ctx, "/sessions", q, &sv); err != nil {
		c.logf("remoteui: sessions: %v", err)
		return
	}
	c.applySessionsLocked(sv)

	deleted := false
	found := false
	for _, it := range sv.Sessions {
		if it.ID == cur {
			found = true
			break
		}
	}
	if cur != "" && !found {
		deleted = true
		cur = ""
	}
	if cur == "" && len(sv.Sessions) > 0 {
		cur = sv.Sessions[0].ID
	}
	switched := cur != c.currentID()
	c.mu.Lock()
	c.current = cur
	c.mu.Unlock()
	if deleted {
		c.say(i18n.T("remote.session_deleted"))
	}
	if cur == "" {
		c.clearSessionLocked()
		c.updateInterrupt()
		return
	}
	if switched {
		_ = c.viewLocked(ctx, cur)
	}
	c.loadSessionLocked(ctx, cur, resetView || switched || deleted)
	c.updateInterrupt()
}

func (c *Client) currentID() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.current
}

func (c *Client) viewLocked(ctx context.Context, session string) error {
	c.mu.Lock()
	connID := c.connID
	c.mu.Unlock()
	if connID == "" {
		return nil
	}
	_, err := c.postJSON(ctx, "/view", map[string]any{"connection_id": connID, "session": session})
	if err != nil {
		c.logf("remoteui: view %s: %v", session, err)
	}
	return err
}

// loadSessionLocked 取快照与树并更新缓存；resetView 时清屏回放消息与流式草稿。
func (c *Client) loadSessionLocked(ctx context.Context, session string, resetView bool) {
	q := url.Values{}
	q.Set("session", session)
	var snap httplink.Snapshot
	if err := c.getJSON(ctx, "/snapshot", q, &snap); err != nil {
		c.logf("remoteui: snapshot %s: %v", session, err)
		return
	}
	c.mu.Lock()
	if snap.Seq > c.seq {
		c.seq = snap.Seq
	}
	c.status = snap.Status
	c.settings = snap.Settings
	c.participants = snap.Participants
	c.clients = snap.Clients
	c.live = snap.Live
	c.mu.Unlock()

	var tr httplink.TreeView
	if err := c.getJSON(ctx, "/tree", q, &tr); err == nil {
		c.applyTreeLocked(tr)
	}
	if !resetView {
		return
	}
	id := conversation.ID(session)
	c.seen = map[string]bool{}
	c.emit(port.WithSession(port.ClearEvent{}, id))
	for _, m := range snap.Recent {
		c.emitConversationMessage(id, m, true)
	}
	if snap.Live != nil && snap.Live.Text != "" {
		c.emit(port.DeltaEvent{
			Session:   id,
			MessageID: conversation.MessageID(snap.Live.MessageID),
			Delta:     port.Delta{Text: snap.Live.Text, Reasoning: snap.Live.Reasoning},
			Summary:   snap.Live.Summary,
		})
	}
	for _, p := range snap.Pending {
		c.handleConfirmAsk(ctx, p)
	}
}

func (c *Client) clearSessionLocked() {
	id := conversation.ID(c.currentID())
	c.mu.Lock()
	c.status = nil
	c.settings = nil
	c.participants = nil
	c.live = nil
	c.tree = port.TreeGraph{}
	c.treeOK = false
	c.nodeTexts = map[conversation.MessageID]string{}
	c.mu.Unlock()
	c.seen = map[string]bool{}
	if id != "" {
		c.emit(port.WithSession(port.ClearEvent{}, id))
	}
}

// applyTreeLocked 把 /tree 投影换成 port.TreeGraph 缓存，并在后台预取节点正文。
func (c *Client) applyTreeLocked(tr httplink.TreeView) {
	nodes := make([]port.GraphNode, 0, len(tr.Nodes))
	for _, n := range tr.Nodes {
		nodes = append(nodes, port.GraphNode{
			ID:           conversation.MessageID(n.ID),
			Parent:       conversation.MessageID(n.Parent),
			Role:         conversation.Role(n.Role),
			Snippet:      n.Snippet,
			Source:       n.Source,
			Trigger:      n.Trigger,
			CreatedAt:    n.CreatedAt,
			EdgeKind:     port.EdgeKind(n.EdgeKind),
			SiblingIdx:   n.SiblingIdx,
			SiblingCount: n.SiblingCount,
		})
	}
	g := port.TreeGraph{
		Anchor:   conversation.MessageID(tr.Anchor),
		Nodes:    nodes,
		Total:    tr.Total,
		Revision: tr.Revision,
	}
	c.mu.Lock()
	c.tree = g
	c.treeOK = len(nodes) > 0 || tr.Total == 0
	c.editActive = tr.Edit.Active
	c.editCount = tr.Edit.Edits
	c.mu.Unlock()
	if len(nodes) == 0 {
		return
	}
	ctx := c.ctx
	if ctx == nil {
		return
	}
	session := tr.Session
	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
		for _, n := range nodes {
			if ctx.Err() != nil {
				return
			}
			c.mu.Lock()
			_, have := c.nodeTexts[n.ID]
			c.mu.Unlock()
			if have {
				continue
			}
			q := url.Values{}
			q.Set("session", session)
			q.Set("id", string(n.ID))
			var out struct {
				Text string `json:"text"`
			}
			if err := c.getJSON(ctx, "/node", q, &out); err != nil {
				continue
			}
			c.mu.Lock()
			if c.current == session {
				c.nodeTexts[n.ID] = out.Text
			}
			c.mu.Unlock()
		}
	}()
}

// applySessionsLocked 更新会话列表缓存与三态完成计数（调用方持 opMu）。
func (c *Client) applySessionsLocked(sv httplink.SessionsView) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sessions = append([]httplink.SessionItem(nil), sv.Sessions...)
	for _, it := range c.sessions {
		was := c.prevBusy[it.ID]
		if was && !it.Busy {
			c.done[it.ID]++
		}
		c.prevBusy[it.ID] = it.Busy
		if it.Busy {
			c.busy[it.ID] = true
		} else {
			delete(c.busy, it.ID)
		}
	}
}

// updateInterrupt 按当前会话的忙碌状态切换停止键语义（生成中才可点停止）。
func (c *Client) updateInterrupt() {
	if c.front == nil {
		return
	}
	c.mu.Lock()
	busy := c.busy[c.current]
	c.mu.Unlock()
	if busy {
		c.front.SetInterrupt(func() { c.cancelCurrent() })
	} else {
		c.front.SetInterrupt(nil)
	}
}

func (c *Client) cancelCurrent() {
	session := c.currentID()
	if session == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := c.postJSON(ctx, "/cancel", map[string]any{"session": session}); err != nil {
		c.logf("remoteui: cancel: %v", err)
	}
}

// ---------------------------------------------------------------------------
// 会话操作（远程）
// ---------------------------------------------------------------------------

// SelectSession 本地切换订阅：不改服务器焦点，只切本端视图并拉快照。
func (c *Client) SelectSession(ctx context.Context, id string) {
	if id == "" {
		return
	}
	c.opMu.Lock()
	defer c.opMu.Unlock()
	c.mu.Lock()
	c.current = id
	c.mu.Unlock()
	_ = c.viewLocked(ctx, id)
	c.loadSessionLocked(ctx, id, true)
	c.mu.Lock()
	for i := range c.sessions {
		c.sessions[i].Current = c.sessions[i].ID == id
	}
	c.mu.Unlock()
	c.updateInterrupt()
}

// NewSession 请服务器新建会话，随后本端订阅新会话；不影响其他端。
func (c *Client) NewSession(ctx context.Context, title string) (string, error) {
	raw, err := c.postJSON(ctx, "/sessions/new", map[string]any{"title": title})
	if err != nil {
		return "", err
	}
	var out struct {
		OK      bool   `json:"ok"`
		Session string `json:"session"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || out.Session == "" {
		return "", errors.New("remoteui: bad new-session response")
	}
	c.SelectSession(ctx, out.Session)
	return out.Session, nil
}

// RenameSession 重命名目标会话（空 = 当前）。
func (c *Client) RenameSession(ctx context.Context, id, title string) error {
	if id == "" {
		id = c.currentID()
	}
	if id == "" || strings.TrimSpace(title) == "" {
		return errors.New("remoteui: session and title are required")
	}
	if _, err := c.postJSON(ctx, "/sessions/rename", map[string]any{"session": id, "title": title}); err != nil {
		return err
	}
	c.refreshSessions(ctx)
	return nil
}

// DeleteSession 删除目标会话；当前会话被删时本端切到下一条或空态并按「已删除」刷新。
func (c *Client) DeleteSession(ctx context.Context, id string) error {
	if id == "" {
		return errors.New("remoteui: session is required")
	}
	raw, err := c.postJSON(ctx, "/sessions/delete", map[string]any{"session": id})
	if err != nil {
		return err
	}
	var res httplink.DeleteResult
	_ = json.Unmarshal(raw, &res)
	if res.Deleted || res.Gone {
		c.handleGone(ctx, id)
	}
	return nil
}

func (c *Client) refreshSessions(ctx context.Context) {
	c.opMu.Lock()
	defer c.opMu.Unlock()
	c.refreshSessionsLocked(ctx)
}

func (c *Client) refreshSessionsLocked(ctx context.Context) {
	q := url.Values{}
	q.Set("session", c.currentID())
	var sv httplink.SessionsView
	if err := c.getJSON(ctx, "/sessions", q, &sv); err != nil {
		return
	}
	c.applySessionsLocked(sv)
}

// handleGone 删除收尾（本端动作或事件触发）：持 opMu 后转给 handleGoneLocked。
func (c *Client) handleGone(ctx context.Context, id string) {
	c.opMu.Lock()
	defer c.opMu.Unlock()
	c.handleGoneLocked(ctx, id)
}

// handleGoneLocked 由调用方持 opMu：若是当前会话被删，切下一条或空态；否则只刷新列表。
func (c *Client) handleGoneLocked(ctx context.Context, id string) {
	c.mu.Lock()
	wasCurrent := c.current == id
	kept := c.sessions[:0]
	for _, it := range c.sessions {
		if it.ID != id {
			kept = append(kept, it)
		}
	}
	c.sessions = append([]httplink.SessionItem(nil), kept...)
	next := ""
	if wasCurrent {
		if len(c.sessions) > 0 {
			next = c.sessions[0].ID
		}
		c.current = next
	}
	c.mu.Unlock()
	if !wasCurrent {
		c.refreshSessionsLocked(ctx)
		return
	}
	c.say(i18n.T("remote.session_deleted"))
	if next == "" {
		c.clearSessionLocked()
		c.updateInterrupt()
		return
	}
	_ = c.viewLocked(ctx, next)
	c.loadSessionLocked(ctx, next, true)
	c.updateInterrupt()
}

// ---------------------------------------------------------------------------
// 输入泵：把界面端输入发到服务器或就地拦截为本地会话操作
// ---------------------------------------------------------------------------

// Done 界面端输入通道结束时关闭（窗口关闭 / 输入端 EOF）：供装配根决定退出远程模式。
func (c *Client) Done() <-chan struct{} { return c.doneCh }

func (c *Client) inputLoop(ctx context.Context) {
	defer c.doneOnce.Do(func() { close(c.doneCh) })
	for {
		in, err := c.front.Next(ctx)
		if err != nil {
			return
		}
		if in.Wake {
			continue
		}
		c.handleInput(ctx, in)
	}
}

func (c *Client) handleInput(ctx context.Context, in port.UserInput) {
	if in.Raw != nil {
		c.say(i18n.T("remote.err_attach"))
		return
	}
	if in.Command != nil {
		cmd := in.Command
		switch cmd.Name {
		case "switch":
			if len(cmd.Args) == 0 {
				c.say(i18n.T("usage.switch"))
				return
			}
			c.SelectSession(ctx, cmd.Args[0])
			c.say(i18n.Tf("remote.switched", "id", shortID(cmd.Args[0])))
			return
		case "new":
			title := strings.Join(cmd.Args, " ")
			id, err := c.NewSession(ctx, title)
			if err != nil {
				c.say(i18n.Tf("remote.err_request", "err", err.Error()))
				return
			}
			if title == "" {
				title = shortID(id)
			}
			c.say(i18n.Tf("remote.session_created", "title", title))
			return
		case "title":
			if len(cmd.Args) > 0 {
				title := strings.Join(cmd.Args, " ")
				if err := c.RenameSession(ctx, c.currentID(), title); err != nil {
					c.say(i18n.Tf("remote.err_request", "err", err.Error()))
					return
				}
				c.say(i18n.Tf("remote.session_renamed", "title", title))
				return
			}
		case "rmconv":
			if len(cmd.Args) == 0 {
				c.say(i18n.T("usage.rmconv"))
				return
			}
			for _, id := range cmd.Args {
				if err := c.DeleteSession(ctx, id); err != nil {
					c.say(i18n.Tf("remote.err_request", "err", err.Error()))
					return
				}
			}
			return
		}
	}
	session := c.currentID()
	if session == "" {
		c.say(i18n.T("remote.no_session"))
		return
	}
	line := inputLine(in)
	if line == "" {
		return
	}
	if _, err := c.postJSON(ctx, "/input", map[string]any{"session": session, "text": line}); err != nil {
		c.say(i18n.Tf("remote.err_request", "err", err.Error()))
		c.logf("remoteui: input: %v", err)
		return
	}
	c.mu.Lock()
	c.busy[session] = true
	c.mu.Unlock()
	c.updateInterrupt()
}

// inputLine 把已解析输入还原成一行文本（命令按参数重新加引号，正文原样）。
func inputLine(in port.UserInput) string {
	if in.Command == nil {
		return in.Text
	}
	parts := []string{"/" + in.Command.Name}
	for _, a := range in.Command.Args {
		parts = append(parts, quoteArg(a))
	}
	return strings.Join(parts, " ")
}

func quoteArg(a string) string {
	if a == "" {
		return `""`
	}
	if !strings.ContainsAny(a, " \t\n\r\"'") {
		return a
	}
	if !strings.Contains(a, `"`) {
		return `"` + a + `"`
	}
	if !strings.Contains(a, `'`) {
		return `'` + a + `'`
	}
	return a
}

func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}
