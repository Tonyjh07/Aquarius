// Package httplink 通用 HTTP + SSE 连接层（协议 v1）。
//
// 它实现前端那几个端口（Presenter / Prompter / Confirmer），把内核的事件投影成线格式
// 按会话订阅推给客户端，把客户端的上行请求按目标会话投给装配根的后端。界面页面与
// 静态资源由装配根注入的 http.Handler（Web 界面端 uiweb）提供，连接层不认识页面内容。
package httplink

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/adapter/uicommon"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
	"github.com/Tonyjh07/Aquarius/internal/port/wire"
)

// Options 连接层的装配参数。
type Options struct {
	// Addr 监听地址（`127.0.0.1:8765`）。缺省只用回环。
	Addr string
	// Token 共享口令。非回环监听默认必须给；显式 AllowNoToken 才放行无令牌。
	Token string
	// AllowNoToken 显式确认「非回环监听不带令牌也照常提供服务」。配置了 Token 时仍校验令牌。
	AllowNoToken bool
	// UI 界面端处理器（由装配根注入，例如 uiweb.Handler()）：GET / 提供首页，
	// /assets/ 下的静态资源公开访问（不含用户数据），其余路径仍受 Token 保护。
	UI http.Handler
	// Log 诊断出口（可为 nil）。
	Log func(format string, args ...any)
	// Runtime 运行端协议处理器（SRV4b，envhub.Handler()）：挂在 /runtime/ 下，
	// 与界面 API 共用令牌校验；nil = 本构建不提供运行端接入。
	Runtime http.Handler
	// Backend 装配根实现的会话后端（必填）。
	Backend Backend
}

// SessionSettings 当前会话的会话级设置投影（值与来源）。字段与 app.EffectiveSettings
// 对齐，但保持中性 JSON 形状，客户端不需要知道内核类型。
type SessionSettings struct {
	Model         string  `json:"model,omitempty"`
	ModelFrom     string  `json:"model_from,omitempty"`
	Think         *bool   `json:"think,omitempty"`
	ThinkFrom     string  `json:"think_from,omitempty"`
	Effort        string  `json:"effort,omitempty"`
	EffortFrom    string  `json:"effort_from,omitempty"`
	Permission    string  `json:"permission,omitempty"`
	PermFrom      string  `json:"perm_from,omitempty"`
	PermCeiling   string  `json:"perm_ceiling,omitempty"`
	Unattended    bool    `json:"unattended"`
	UnattFrom     string  `json:"unatt_from,omitempty"`
	MaxCtxTokens  int     `json:"max_ctx_tokens,omitempty"`
	MaxCtxFrom    string  `json:"max_ctx_from,omitempty"`
	Threshold     float64 `json:"threshold,omitempty"`
	ThresholdFrom string  `json:"threshold_from,omitempty"`
	Preset        string  `json:"preset,omitempty"`
	PresetFrom    string  `json:"preset_from,omitempty"`
}

// StatusView 状态行与概览面板的只读投影。字段缺省都用 omitempty，让空状态保持轻量。
type StatusView struct {
	Model      string `json:"model,omitempty"`
	Level      string `json:"level,omitempty"`
	Effort     string `json:"effort,omitempty"`
	Mode       string `json:"mode,omitempty"`
	Profile    string `json:"profile,omitempty"`
	Unattended bool   `json:"unattended,omitempty"`
	Title      string `json:"title,omitempty"`
	ConvID     string `json:"conv_id,omitempty"`
	CtxTokens  int    `json:"ctx_tokens,omitempty"`
	CtxMax     int    `json:"ctx_max,omitempty"`
	CtxExact   bool   `json:"ctx_exact,omitempty"`
	SumIn      int    `json:"sum_in,omitempty"`
	SumOut     int    `json:"sum_out,omitempty"`
	LastIn     int    `json:"last_in,omitempty"`
	LastOut    int    `json:"last_out,omitempty"`
}

// ClientInfo 一个在线连接的身份与订阅。
type ClientInfo struct {
	ConnectionID string    `json:"connection_id,omitempty"`
	ClientID     string    `json:"client_id"`
	Name         string    `json:"name,omitempty"`
	Platform     string    `json:"platform,omitempty"`
	Session      string    `json:"session,omitempty"`
	ConnectedAt  time.Time `json:"connected_at,omitempty"`
}

// LiveDraft 某会话当前未提交的流式草稿全文。
type LiveDraft struct {
	MessageID string `json:"message_id,omitempty"`
	Text      string `json:"text,omitempty"`
	Reasoning bool   `json:"reasoning,omitempty"`
	Summary   bool   `json:"summary,omitempty"`
}

// Snapshot 某会话视图：会话、待答确认、最近节点、流式草稿、在线客户端、状态与设置。
type Snapshot struct {
	Version      int                   `json:"version"`
	Session      string                `json:"session,omitempty"`
	Seq          int64                 `json:"seq"`
	Pending      []wire.ConfirmRequest `json:"pending,omitempty"`
	Recent       []wire.Message        `json:"recent,omitempty"`
	Before       string                `json:"before,omitempty"`
	HasMore      bool                  `json:"has_more,omitempty"`
	Live         *LiveDraft            `json:"live,omitempty"`
	Clients      []ClientInfo          `json:"clients"`
	Status       *StatusView           `json:"status,omitempty"`
	Settings     *SessionSettings      `json:"settings,omitempty"`
	Participants []ParticipantInfo     `json:"participants,omitempty"`
	Env          *wire.EnvState        `json:"env,omitempty"`
}

// SessionItem 左栏会话行。
type SessionItem struct {
	ID           string            `json:"id"`
	Title        string            `json:"title"`
	UpdatedAt    time.Time         `json:"updated_at"`
	Messages     int               `json:"messages"`
	Current      bool              `json:"current"`
	Busy         bool              `json:"busy,omitempty"`
	Pending      int               `json:"pending,omitempty"`
	Participants []ParticipantInfo `json:"participants,omitempty"`
}

// SessionsView /sessions 响应。
type SessionsView struct {
	Version   int           `json:"version"`
	Available bool          `json:"available"`
	Current   string        `json:"current,omitempty"`
	Sessions  []SessionItem `json:"sessions"`
}

// TreeNode 树面板的单节点投影。
type TreeNode struct {
	ID           string    `json:"id"`
	Parent       string    `json:"parent,omitempty"`
	Role         string    `json:"role"`
	Snippet      string    `json:"snippet"`
	Source       string    `json:"source,omitempty"`
	Trigger      bool      `json:"trigger,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
	EdgeKind     string    `json:"edge_kind,omitempty"`
	SiblingIdx   int       `json:"sibling_idx,omitempty"`
	SiblingCount int       `json:"sibling_count,omitempty"`
}

// TreeEditView 树编辑状态。
type TreeEditView struct {
	Active bool `json:"active"`
	Edits  int  `json:"edits"`
}

// TreeView /tree 响应。
type TreeView struct {
	Session  string       `json:"session,omitempty"`
	Revision uint64       `json:"revision"`
	Anchor   string       `json:"anchor,omitempty"`
	Total    int          `json:"total"`
	Nodes    []TreeNode   `json:"nodes"`
	Edit     TreeEditView `json:"edit"`
}

// MessagesView /messages 响应。
type MessagesView struct {
	Session  string         `json:"session,omitempty"`
	Messages []wire.Message `json:"messages"`
	Before   string         `json:"before,omitempty"`
	HasMore  bool           `json:"has_more,omitempty"`
}

// Server 一个服务器前端实例。零值不可用，用 New 建。
type Server struct {
	opts    Options
	backend Backend
	srv     *http.Server
	ln      net.Listener
	token   string

	seq atomic.Int64

	mu       sync.Mutex
	clients  map[*subscriber]struct{}
	pending  map[string]*pending
	resolved map[string]wire.ConfirmResolved
	confirms int
	closed   bool

	// recent / live 每会话的事件缓存（快照用）。
	recent map[string][]wire.Message
	live   map[string]*LiveDraft

	inputs    chan port.UserInput
	interrupt atomic.Pointer[func()]

	// 合批缓冲（见 emitDelta）。与 mu 分开：发帧时要在持有 dmu 的情况下广播，
	// 而广播自己会拿 mu。锁序固定 dmu → mu。
	dmu      sync.Mutex
	delta    *wire.Delta
	deltaSig string
	deltaSes string
	deltaAt  time.Time
	lastSend time.Time

	stop chan struct{}
}

// pending 一条挂起中的确认：谁先答谁生效。
type pending struct {
	req  wire.ConfirmRequest
	done chan wire.ConfirmResolved
}

// subscriber 一条在线下行连接。
type subscriber struct {
	id          string
	connID      string
	deviceID    string
	name        string
	platform    string
	session     string
	connectedAt time.Time
	frames      chan []byte
	closed      chan struct{}
}

// recentLimit 快照保留的节点条数：够铺首屏，又不至于让 /snapshot 变成整棵历史。
const recentLimit = 40

const inputQueue = 16

// batchWindow 连续增量的合批窗口。
const batchWindow = 40 * time.Millisecond

// New 建服务器并开始监听。非回环地址缺令牌默认报错；显式 AllowNoToken 时放行并留警告。
func New(opts Options) (*Server, error) {
	addr := opts.Addr
	if addr == "" {
		addr = "127.0.0.1:8765"
	}
	loopback, err := isLoopbackAddr(addr)
	if err != nil {
		return nil, err
	}
	if !loopback && opts.Token == "" && !opts.AllowNoToken {
		return nil, fmt.Errorf("httplink: listening on %s needs a token; set -token, bind 127.0.0.1, or pass -allow-no-token", addr)
	}
	if opts.UI == nil {
		return nil, errors.New("httplink: UI handler is required")
	}
	if opts.Backend == nil {
		return nil, errors.New("httplink: backend is required")
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("httplink: listen %s: %w", addr, err)
	}
	s := &Server{
		opts:     opts,
		backend:  opts.Backend,
		token:    opts.Token,
		clients:  map[*subscriber]struct{}{},
		pending:  map[string]*pending{},
		resolved: map[string]wire.ConfirmResolved{},
		recent:   map[string][]wire.Message{},
		live:     map[string]*LiveDraft{},
		inputs:   make(chan port.UserInput, inputQueue),
		stop:     make(chan struct{}),
		ln:       ln,
	}
	if !loopback && opts.Token == "" {
		s.logf("httplink: warning: listening on %s without a token (-allow-no-token)", ln.Addr())
	}
	s.srv = &http.Server{Handler: s.routes(), ReadHeaderTimeout: 10 * time.Second}
	go s.flushLoop()
	s.watchSessions()
	go func() {
		if err := s.srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			s.logf("httplink: serve: %v", err)
		}
	}()
	s.logf("httplink: listening on http://%s", ln.Addr())
	return s, nil
}

// Addr 实际监听地址（端口传 0 时由内核选，测试用）。
func (s *Server) Addr() string { return s.ln.Addr().String() }

func (s *Server) logf(format string, args ...any) {
	if s.opts.Log != nil {
		s.opts.Log(format, args...)
	}
}

// isLoopbackAddr 判断监听地址是否只在本机。
func isLoopbackAddr(addr string) (bool, error) {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false, fmt.Errorf("httplink: bad addr %q: %w", addr, err)
	}
	if host == "" {
		return false, nil // ":8765" = 所有网卡
	}
	if host == "localhost" {
		return true, nil
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false, fmt.Errorf("httplink: bad host %q", host)
	}
	return ip.IsLoopback(), nil
}

// ---------------------------------------------------------------------------
// 前端端口实现
// ---------------------------------------------------------------------------

// Emit 内核事件 → 线格式广播（Presenter）。带会话 ID 的事件只发给订阅该会话的连接；
// 不带会话 ID 的全局事件发给所有连接。
func (s *Server) Emit(ctx context.Context, ev port.Event) error {
	if d, ses, sig, ok := deltaOf(ev); ok {
		s.emitDelta(d, ses, sig)
		return nil
	}
	s.flushDelta()

	env, ok, err := wire.FromEvent(0, ev)
	if err != nil || !ok {
		if err != nil {
			s.logf("httplink: project event: %v", err)
		}
		return nil
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	env.Seq = s.seq.Add(1)
	s.recordEventLocked(env.Session, ev)
	raw, err := json.Marshal(env)
	if err == nil {
		s.broadcastLocked("ev", raw, env.Session, env.Session == "")
	}
	s.mu.Unlock()
	return nil
}

// emitDelta 把一段增量并进当前缓冲，窗口到了就发。
func (s *Server) emitDelta(d wire.Delta, session, sig string) {
	s.dmu.Lock()
	defer s.dmu.Unlock()
	if s.delta != nil && s.deltaSig == sig {
		s.delta.Text += d.Text
		s.delta.Reasoning = s.delta.Reasoning || d.Reasoning
		if time.Since(s.deltaAt) >= batchWindow {
			s.flushDeltaLocked()
		}
		return
	}
	s.flushDeltaLocked()
	s.delta = &d
	s.deltaSig = sig
	s.deltaSes = session
	s.deltaAt = time.Now()
	if time.Since(s.lastSend) >= batchWindow {
		s.flushDeltaLocked()
	}
}

// flushDelta 把攒着的增量立刻发出去（顺序边界上调用）。
func (s *Server) flushDelta() {
	s.dmu.Lock()
	defer s.dmu.Unlock()
	s.flushDeltaLocked()
}

// flushDeltaLocked 发一帧增量并把它并进该会话的流式草稿缓存。
func (s *Server) flushDeltaLocked() {
	d := s.delta
	if d == nil {
		return
	}
	session := s.deltaSes
	s.delta = nil
	s.deltaSig = ""
	s.deltaSes = ""
	s.lastSend = time.Now()

	payload, err := json.Marshal(d)
	if err != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	if lv := s.live[session]; lv != nil {
		// 同一消息的后续帧继续累积；换消息则另起草稿。
		if lv.MessageID != d.MessageID {
			*lv = LiveDraft{MessageID: d.MessageID}
		}
		lv.MessageID = d.MessageID
		lv.Summary = lv.Summary || d.Summary
		lv.Reasoning = lv.Reasoning || d.Reasoning
		lv.Text += d.Text
	} else if session != "" || d.MessageID != "" {
		s.live[session] = &LiveDraft{MessageID: d.MessageID, Text: d.Text, Reasoning: d.Reasoning, Summary: d.Summary}
	}
	env, err := json.Marshal(wire.Envelope{Seq: s.seq.Add(1), Session: session, Type: wire.TypeDelta, Payload: payload})
	if err == nil {
		s.broadcastLocked("ev", env, session, session == "")
	}
}

// flushLoop 定时把到期的增量发出去。
func (s *Server) flushLoop() {
	t := time.NewTicker(batchWindow / 4)
	defer t.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-t.C:
			s.dmu.Lock()
			if s.delta != nil && time.Since(s.deltaAt) >= batchWindow {
				s.flushDeltaLocked()
			}
			s.dmu.Unlock()
		}
	}
}

// deltaOf 判定一条事件是不是流式增量。sig 是合批的分组键。
func deltaOf(ev port.Event) (d wire.Delta, session, sig string, ok bool) {
	switch e := ev.(type) {
	case port.DeltaEvent:
		d = wire.Delta{MessageID: string(e.MessageID), Text: e.Delta.Text, Summary: e.Summary, Reasoning: e.Delta.Reasoning}
	case *port.DeltaEvent:
		d = wire.Delta{MessageID: string(e.MessageID), Text: e.Delta.Text, Summary: e.Summary, Reasoning: e.Delta.Reasoning}
	default:
		return wire.Delta{}, "", "", false
	}
	session = string(port.SessionOf(ev))
	return d, session, fmt.Sprintf("%s/%s/%t/%t", session, d.MessageID, d.Summary, d.Reasoning), true
}

// Next 服务器角色的主循环只等唤醒与 ctx 取消：HTTP 输入直接经 Backend.Submit 投递，
// 不走这条队列。
func (s *Server) Next(ctx context.Context) (port.UserInput, error) {
	select {
	case in := <-s.inputs:
		return in, nil
	case <-ctx.Done():
		return port.UserInput{}, ctx.Err()
	}
}

// Confirm 广播确认请求并挂起，等任一客户端作答（Confirmer）。
func (s *Server) Confirm(ctx context.Context, req port.ConfirmRequest) (port.ConfirmAnswer, error) {
	session := ""
	if id, ok := port.SessionIDFrom(ctx); ok {
		session = string(id)
	}
	p := &pending{
		req: wire.ConfirmRequest{
			Tool:       req.Tool,
			Target:     req.Target,
			Prompt:     req.Prompt,
			CanPersist: req.CanPersist,
			Origin:     string(req.Origin),
			Session:    session,
		},
		done: make(chan wire.ConfirmResolved, 1),
	}
	if req.Env != nil {
		p.req.Env = wire.EnvRefOf(*req.Env)
	}
	s.mu.Lock()
	s.confirms++
	p.req.RequestID = fmt.Sprintf("c%d", s.confirms)
	s.pending[p.req.RequestID] = p
	s.mu.Unlock()

	// 确认请求全局广播：任何在线端都能看到并裁决。
	s.pushGlobal(wire.TypeConfirmAsk, session, p.req)

	select {
	case res := <-p.done:
		return port.ConfirmAnswer{Allow: res.Allow, Persist: res.Persist, Level: res.Level}, nil
	case <-ctx.Done():
		s.dropPending(p.req.RequestID, wire.ConfirmResolved{RequestID: p.req.RequestID, Note: "turn stopped"})
		return port.ConfirmAnswer{}, ctx.Err()
	}
}

// Ask 提问面不在连接层实现。
func (s *Server) Ask(ctx context.Context, req port.AskRequest) (port.AskAnswer, error) {
	return port.AskAnswer{}, errors.New("asking is not available over the web link yet")
}

// Say 一行会话文本走全局通知事件。
func (s *Server) Say(text string) {
	s.Emit(context.Background(), port.NoticeEvent{Text: text}) //nolint:errcheck // 通知失败没有补救动作
}

// Prompt 输入提示：服务器端没有提示符可打。
func (s *Server) Prompt() {}

// SetInterrupt 保存焦点槽中断回调（兼容旧接口；按会话取消走 Backend.Cancel）。
func (s *Server) SetInterrupt(fn func()) {
	if fn == nil {
		s.interrupt.Store(nil)
		return
	}
	s.interrupt.Store(&fn)
}

// Wake 空闲唤醒：插一条 Wake 输入把阻塞的 Next 敲醒，主循环再分发给全部槽。
func (s *Server) Wake() {
	select {
	case s.inputs <- port.UserInput{Wake: true}:
	default:
	}
}

// Close 停止监听并断开所有下行连接。重复调用是空操作。
func (s *Server) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	subs := make([]*subscriber, 0, len(s.clients))
	for c := range s.clients {
		subs = append(subs, c)
	}
	s.clients = map[*subscriber]struct{}{}
	s.mu.Unlock()

	s.flushDelta()
	close(s.stop)
	for _, c := range subs {
		close(c.closed)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return s.srv.Shutdown(ctx)
}

// ---------------------------------------------------------------------------
// 广播与确认
// ---------------------------------------------------------------------------

// broadcastLocked 把一帧发给匹配的在线客户端（调用方持有 s.mu）。global=true 发给全部，
// 否则只发给订阅了 session 的连接（session 为空也按全局发）。慢消费者直接断开。
func (s *Server) broadcastLocked(event string, body []byte, session string, global bool) {
	frame := sseFrame(event, body)
	if frame == nil {
		return
	}
	for c := range s.clients {
		if !global && session != "" && c.session != session {
			continue
		}
		select {
		case c.frames <- frame:
		default:
			delete(s.clients, c)
			close(c.closed)
		}
	}
}

// pushGlobal 发一条全局内部事件（确认请求、裁决、会话删除等）。
func (s *Server) pushGlobal(typ, session string, payload any) {
	s.flushDelta()
	raw, err := json.Marshal(payload)
	if err != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	env, err := json.Marshal(wire.Envelope{Seq: s.seq.Add(1), Session: session, Type: typ, Payload: raw})
	if err != nil {
		return
	}
	s.broadcastLocked("ev", env, session, true)
}

func (s *Server) dropSubscriber(c *subscriber) {
	s.mu.Lock()
	if _, ok := s.clients[c]; !ok {
		s.mu.Unlock()
		return
	}
	delete(s.clients, c)
	s.mu.Unlock()
	close(c.closed)
}

// resolve 处理一次确认应答：先答者生效，后到者收到已处理。第二个返回值是说明与赢家。
func (s *Server) resolve(id string, res wire.ConfirmResolved) (bool, string, *wire.ConfirmResolved) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.pending[id]
	if !ok {
		prev, has := s.resolved[id]
		if has {
			return false, "already resolved", &prev
		}
		return false, "already resolved", nil
	}
	delete(s.pending, id)
	res.RequestID = id
	if res.Env == nil {
		res.Env = p.req.Env
	}
	p.done <- res
	if len(s.resolved) >= 128 {
		s.resolved = map[string]wire.ConfirmResolved{}
	}
	s.resolved[id] = res
	return true, "", nil
}

// dropPending 让一条挂起的确认以「未答」收场（本轮被停止、服务器关闭）。
func (s *Server) dropPending(id string, res wire.ConfirmResolved) {
	session := s.pendingSession(id)
	res.Session = session
	s.mu.Lock()
	if p := s.pending[id]; p != nil && res.Env == nil {
		res.Env = p.req.Env
	}
	s.mu.Unlock()
	if ok, _, _ := s.resolve(id, res); ok {
		s.pushGlobal(wire.TypeConfirmDone, session, res)
	}
}

// pendingSession 取某条挂起确认所属的会话（不存在时查已裁决表）。
func (s *Server) pendingSession(id string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p := s.pending[id]; p != nil {
		return p.req.Session
	}
	return s.resolved[id].Session
}

// pendingTool 取某条挂起确认的工具名（已裁决则从已裁决表里找不回工具名，返回空）。
func (s *Server) pendingTool(id string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p := s.pending[id]; p != nil {
		return p.req.Tool
	}
	return ""
}

// recordEventLocked 把非增量事件并入每会话快照缓存（调用方持有 s.mu）。
func (s *Server) recordEventLocked(session string, ev port.Event) {
	switch ev.(type) {
	case port.ClearEvent, *port.ClearEvent:
		s.recent[session] = nil
		delete(s.live, session)
		return
	}
	var m conversation.Message
	switch e := ev.(type) {
	case port.CommittedEvent:
		m = e.Message
		delete(s.live, session)
	case *port.CommittedEvent:
		m = e.Message
		delete(s.live, session)
	case port.HistoryEvent:
		m = e.Message
	case *port.HistoryEvent:
		m = e.Message
	case port.ErrorEvent, *port.ErrorEvent:
		delete(s.live, session)
		return
	default:
		return
	}
	wm := wire.ProjectMessage(m)
	list := s.recent[session]
	replaced := false
	for i := range list {
		if list[i].ID == wm.ID {
			list[i] = wm
			replaced = true
			break
		}
	}
	if !replaced {
		list = append(list, wm)
	}
	if len(list) > recentLimit {
		list = list[len(list)-recentLimit:]
	}
	s.recent[session] = list
}

// snapshot 组装某会话的完整快照。序号与缓存、草稿、待答确认在同一把锁下读取：
// 客户端先连 SSE 再取快照，据此丢弃 seq <= snapshot.seq 的旧事件。
func (s *Server) snapshot(ctx context.Context, requested string) (Snapshot, error) {
	s.flushDelta()
	data, err := s.backend.Snapshot(ctx, conversation.ID(requested))
	if err != nil {
		return Snapshot{}, err
	}
	sid := string(data.Session)
	if sid == "" {
		sid = requested
	}
	out := Snapshot{
		Version:      wire.Version,
		Session:      sid,
		Recent:       append([]wire.Message{}, data.Messages...),
		Before:       data.Before,
		HasMore:      data.HasMore,
		Status:       data.Status,
		Settings:     data.Settings,
		Participants: data.Participants,
		Env:          data.Env,
	}
	s.mu.Lock()
	out.Seq = s.seq.Load()
	for _, p := range s.pending {
		// 待答确认按会话过滤：多会话工作台只把属于本会话的确认放进快照。
		if p.req.Session != "" && p.req.Session != sid {
			continue
		}
		out.Pending = append(out.Pending, p.req)
	}
	if cached := s.recent[sid]; len(cached) > 0 {
		out.Recent = mergeMessages(out.Recent, cached)
	}
	if len(out.Recent) > recentLimit {
		out.Recent = out.Recent[len(out.Recent)-recentLimit:]
	}
	if lv := s.live[sid]; lv != nil {
		cp := *lv
		out.Live = &cp
	}
	out.Clients = make([]ClientInfo, 0, len(s.clients))
	for c := range s.clients {
		id := c.deviceID
		if id == "" {
			id = c.connID
		}
		out.Clients = append(out.Clients, ClientInfo{
			ConnectionID: c.connID,
			ClientID:     id,
			Name:         c.name,
			Platform:     c.platform,
			Session:      c.session,
			ConnectedAt:  c.connectedAt,
		})
	}
	s.mu.Unlock()
	if out.Recent == nil {
		out.Recent = nil
	}
	return out, nil
}

// mergeMessages 合并存储尾部与事件缓存：按 ID 去重，缓存里的新版覆盖旧版，新节点追加在后。
func mergeMessages(base, extra []wire.Message) []wire.Message {
	pos := make(map[string]int, len(base))
	out := make([]wire.Message, 0, len(base)+len(extra))
	for _, m := range base {
		pos[m.ID] = len(out)
		out = append(out, m)
	}
	for _, m := range extra {
		if i, ok := pos[m.ID]; ok {
			out[i] = m
			continue
		}
		pos[m.ID] = len(out)
		out = append(out, m)
	}
	return out
}

// sessions 组装会话列表；current 是请求者当前订阅的会话（只用于标 Current）。
func (s *Server) sessions(ctx context.Context, current string) SessionsView {
	out := SessionsView{Version: wire.Version, Current: current, Sessions: []SessionItem{}}
	items, available, err := s.backend.Sessions(ctx)
	if err != nil {
		return out
	}
	out.Available = available
	pending := map[string]int{}
	s.mu.Lock()
	for _, p := range s.pending {
		if p.req.Session != "" {
			pending[p.req.Session]++
		}
	}
	s.mu.Unlock()
	for _, v := range items {
		id := string(v.ID)
		out.Sessions = append(out.Sessions, SessionItem{
			ID: id, Title: v.Title, UpdatedAt: v.UpdatedAt, Messages: v.Messages,
			Current: id == current, Busy: v.Busy, Pending: pending[id],
			Participants: v.Participants,
		})
	}
	return out
}

// watchSessions 持续比较会话列表投影，变化时推一条 sessions 事件。
func (s *Server) watchSessions() {
	baseline, _ := json.Marshal(s.sessions(context.Background(), ""))
	last := string(baseline)
	go func() {
		t := time.NewTicker(250 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-s.stop:
				return
			case <-t.C:
				v := s.sessions(context.Background(), "")
				raw, err := json.Marshal(v)
				if err != nil || string(raw) == last {
					continue
				}
				last = string(raw)
				s.pushGlobal(wire.TypeSessions, "", v)
			}
		}
	}()
}

// broadcastSessions 立即推一次会话列表（会话新建/改名/删除后调用）。
func (s *Server) broadcastSessions() {
	v := s.sessions(context.Background(), "")
	s.pushGlobal(wire.TypeSessions, "", v)
}

// broadcastDeleted 全局广播会话删除事件。
func (s *Server) broadcastDeleted(session string) {
	s.pushGlobal(wire.TypeSessionGone, session, wire.SessionDeleted{Session: session})
}

// tree 组装某会话的消息树视图。
func (s *Server) tree(ctx context.Context, session string) (TreeView, error) {
	data, err := s.backend.Tree(ctx, conversation.ID(session))
	if err != nil {
		return TreeView{}, err
	}
	out := TreeView{Session: session, Nodes: []TreeNode{}, Edit: TreeEditView{Active: data.EditActive, Edits: data.EditCount}}
	if data.GraphOK {
		g := data.Graph
		out.Revision = g.Revision
		out.Anchor = string(g.Anchor)
		out.Total = g.Total
		out.Nodes = make([]TreeNode, 0, len(g.Nodes))
		for _, n := range g.Nodes {
			out.Nodes = append(out.Nodes, TreeNode{
				ID: string(n.ID), Parent: string(n.Parent), Role: string(n.Role),
				Snippet: n.Snippet, Source: n.Source, Trigger: n.Trigger,
				CreatedAt: n.CreatedAt, EdgeKind: string(n.EdgeKind),
				SiblingIdx: n.SiblingIdx, SiblingCount: n.SiblingCount,
			})
		}
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// HTTP 路由
// ---------------------------------------------------------------------------

func (s *Server) routes() http.Handler {
	api := http.NewServeMux()
	api.Handle("GET /{$}", s.opts.UI)
	api.HandleFunc("GET /events", s.handleEvents)
	api.HandleFunc("GET /snapshot", s.handleSnapshot)
	api.HandleFunc("GET /sessions", s.handleSessions)
	api.HandleFunc("GET /tree", s.handleTree)
	api.HandleFunc("GET /node", s.handleNode)
	api.HandleFunc("GET /messages", s.handleMessages)
	api.HandleFunc("GET /log", s.handleLog)
	api.HandleFunc("POST /input", s.handleInput)
	api.HandleFunc("POST /command", s.handleCommand)
	api.HandleFunc("POST /confirm", s.handleConfirm)
	api.HandleFunc("POST /cancel", s.handleCancel)
	api.HandleFunc("POST /view", s.handleView)
	api.HandleFunc("POST /sessions/new", s.handleSessionNew)
	api.HandleFunc("POST /sessions/rename", s.handleSessionRename)
	api.HandleFunc("POST /sessions/delete", s.handleSessionDelete)
	if s.opts.Runtime != nil {
		api.Handle("/runtime/", http.StripPrefix("/runtime", s.opts.Runtime))
	}

	// 界面静态资源公开访问（不含用户数据），页面与 API 仍走令牌校验。
	mux := http.NewServeMux()
	mux.Handle("GET /assets/", s.opts.UI)
	mux.Handle("/", s.withToken(api))
	return mux
}

// withToken 令牌校验：配了令牌就要求 Bearer 或 ?token=；未配令牌时全放行。
func (s *Server) withToken(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.token != "" && !s.authorized(r) {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"error":"unauthorized"}`)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) authorized(r *http.Request) bool {
	got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if got == "" {
		got = r.URL.Query().Get("token") // EventSource 不能设请求头
	}
	return got != "" && got == s.token
}

func (s *Server) handleSnapshot(w http.ResponseWriter, r *http.Request) {
	session := r.URL.Query().Get("session")
	out, err := s.snapshot(r.Context(), session)
	if err != nil {
		writeBackendErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleSessions(w http.ResponseWriter, r *http.Request) {
	cur := r.URL.Query().Get("session")
	if cur == "" {
		cur = r.URL.Query().Get("current")
	}
	writeJSON(w, http.StatusOK, s.sessions(r.Context(), cur))
}

func (s *Server) handleTree(w http.ResponseWriter, r *http.Request) {
	out, err := s.tree(r.Context(), r.URL.Query().Get("session"))
	if err != nil {
		writeBackendErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleNode(w http.ResponseWriter, r *http.Request) {
	session := r.URL.Query().Get("session")
	id := r.URL.Query().Get("id")
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing id"})
		return
	}
	text, ok, err := s.backend.Node(r.Context(), conversation.ID(session), conversation.MessageID(id))
	if err != nil {
		writeBackendErr(w, err)
		return
	}
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "node not found"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"id": id, "text": text})
}

func (s *Server) handleMessages(w http.ResponseWriter, r *http.Request) {
	session := r.URL.Query().Get("session")
	before := r.URL.Query().Get("before")
	limit := 30
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := parseInt(v); err == nil && n > 0 {
			limit = n
		}
	}
	if limit > 100 {
		limit = 100
	}
	page, err := s.backend.Messages(r.Context(), conversation.ID(session), conversation.MessageID(before), limit)
	if err != nil {
		writeBackendErr(w, err)
		return
	}
	out := MessagesView{Session: session, Messages: page.Messages, Before: page.Before, HasMore: page.HasMore}
	if out.Messages == nil {
		out.Messages = []wire.Message{}
	}
	writeJSON(w, http.StatusOK, out)
}

func parseInt(s string) (int, error) {
	n := 0
	if s == "" {
		return 0, errors.New("empty")
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, errors.New("bad number")
		}
		n = n*10 + int(r-'0')
		if n > 1_000_000 {
			return 0, errors.New("too large")
		}
	}
	return n, nil
}

// handleLog 日志尾，最近 20 行（日志面板只读）。
func (s *Server) handleLog(w http.ResponseWriter, r *http.Request) {
	lines, err := s.backend.LogTail(20)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "log unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"lines": lines})
}

type inputBody struct {
	Text string `json:"text"`
	// Session 目标会话（必填）。
	Session string `json:"session"`
	// ClientID 设备稳定标识；Name/Platform 是设备名与平台快照。
	ClientID string `json:"client_id"`
	Name     string `json:"name,omitempty"`
	Platform string `json:"platform,omitempty"`
}

func (s *Server) handleInput(w http.ResponseWriter, r *http.Request) {
	s.enqueue(w, r)
}

func (s *Server) handleCommand(w http.ResponseWriter, r *http.Request) {
	s.enqueue(w, r)
}

func (s *Server) enqueue(w http.ResponseWriter, r *http.Request) {
	var body inputBody
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad json"})
		return
	}
	if strings.TrimSpace(body.Text) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "empty"})
		return
	}
	if body.Session == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing session"})
		return
	}
	in := uicommon.ParseInput(body.Text)
	client := refineClient(r, ClientRef{ID: body.ClientID, Name: body.Name, Platform: body.Platform})
	err := s.backend.Submit(r.Context(), conversation.ID(body.Session), in, client)
	if err != nil {
		writeBackendErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

type confirmBody struct {
	RequestID string `json:"request_id"`
	Allow     bool   `json:"allow"`
	Persist   bool   `json:"persist"`
	Level     string `json:"level"`
	By        string `json:"by"`
	Session   string `json:"session"`
	ClientID  string `json:"client_id"`
	Name      string `json:"name,omitempty"`
	Platform  string `json:"platform,omitempty"`
}

func (s *Server) handleConfirm(w http.ResponseWriter, r *http.Request) {
	var body confirmBody
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad json"})
		return
	}
	client := refineClient(r, ClientRef{ID: body.ClientID, Name: body.Name, Platform: body.Platform})
	by := body.By
	if by == "" {
		by = client.Name
	}
	if by == "" {
		by = s.clientNameByID(client.ID)
	}
	if by == "" {
		by = client.ID
	}
	session := s.pendingSession(body.RequestID)
	if session == "" {
		session = body.Session
	}
	tool := s.pendingTool(body.RequestID)
	res := wire.ConfirmResolved{
		RequestID: body.RequestID, Allow: body.Allow, Persist: body.Persist, Level: body.Level,
		By: by, ByID: client.ID, Note: noteBy(by), Session: session,
	}
	// 裁决广播与快照沿用请求上的执行环境（先答者生效前先取出，resolve 会删挂起表）。
	s.mu.Lock()
	if p := s.pending[body.RequestID]; p != nil {
		res.Env = p.req.Env
	}
	s.mu.Unlock()
	ok, note, prev := s.resolve(body.RequestID, res)
	if !ok {
		payload := map[string]any{"error": note}
		if prev != nil {
			payload["by"] = prev.By
			payload["by_id"] = prev.ByID
			payload["allow"] = prev.Allow
		}
		writeJSON(w, http.StatusConflict, payload)
		return
	}
	s.pushGlobal(wire.TypeConfirmDone, session, res)
	if s.backend != nil {
		if err := s.backend.NoteConfirm(r.Context(), conversation.ID(session), tool, body.Allow, client); err != nil {
			s.logf("httplink: note confirm: %v", err)
		}
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// noteBy 裁决结果的说明句。
func noteBy(by string) string {
	if by == "" {
		return ""
	}
	return "resolved by " + by
}

// clientNameByID 按设备 ID（或连接 ID）从在线连接里找可读设备名。
func (s *Server) clientNameByID(id string) string {
	if id == "" {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for c := range s.clients {
		if c.deviceID == id || c.connID == id {
			return c.name
		}
	}
	return ""
}

// refineClient 补全缺省的身份字段：body 没带时从在线连接里按设备 ID/连接 ID 反查。
func refineClient(r *http.Request, c ClientRef) ClientRef {
	if c.ID == "" {
		c.ID = strings.TrimSpace(r.Header.Get("X-Client-ID"))
	}
	if c.Name == "" {
		c.Name = strings.TrimSpace(r.Header.Get("X-Client-Name"))
	}
	if c.Platform == "" {
		c.Platform = strings.TrimSpace(r.Header.Get("X-Client-Platform"))
	}
	if c.Platform == "" {
		c.Platform = "web"
	}
	return c
}

type cancelBody struct {
	Session  string `json:"session"`
	ClientID string `json:"client_id"`
	Name     string `json:"name,omitempty"`
	Platform string `json:"platform,omitempty"`
}

func (s *Server) handleCancel(w http.ResponseWriter, r *http.Request) {
	var body cancelBody
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad json"})
		return
	}
	client := refineClient(r, ClientRef{ID: body.ClientID, Name: body.Name, Platform: body.Platform})
	session := body.Session
	if session == "" {
		session = r.URL.Query().Get("session")
	}
	if session == "" {
		// 兼容旧客户端：不指定会话时取消焦点槽当前轮。
		if fn := s.interrupt.Load(); fn != nil {
			(*fn)()
			writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": false})
		return
	}
	stopped, err := s.backend.Cancel(r.Context(), conversation.ID(session), client)
	if err != nil {
		writeBackendErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": stopped})
}

type viewBody struct {
	ConnectionID string `json:"connection_id"`
	Session      string `json:"session"`
	ClientID     string `json:"client_id,omitempty"`
}

func (s *Server) handleView(w http.ResponseWriter, r *http.Request) {
	var body viewBody
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad json"})
		return
	}
	if body.ConnectionID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing connection_id"})
		return
	}
	s.mu.Lock()
	found := false
	for c := range s.clients {
		if c.connID == body.ConnectionID {
			c.session = body.Session
			found = true
			break
		}
	}
	s.mu.Unlock()
	if !found {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "connection not found"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

type newSessionBody struct {
	Title    string `json:"title"`
	ClientID string `json:"client_id"`
	Name     string `json:"name,omitempty"`
	Platform string `json:"platform,omitempty"`
}

func (s *Server) handleSessionNew(w http.ResponseWriter, r *http.Request) {
	var body newSessionBody
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad json"})
		return
	}
	client := refineClient(r, ClientRef{ID: body.ClientID, Name: body.Name, Platform: body.Platform})
	id, err := s.backend.Create(r.Context(), strings.TrimSpace(body.Title), client)
	if err != nil {
		writeBackendErr(w, err)
		return
	}
	s.broadcastSessions()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "session": string(id)})
}

type renameSessionBody struct {
	Session  string `json:"session"`
	Title    string `json:"title"`
	ClientID string `json:"client_id"`
	Name     string `json:"name,omitempty"`
	Platform string `json:"platform,omitempty"`
}

func (s *Server) handleSessionRename(w http.ResponseWriter, r *http.Request) {
	var body renameSessionBody
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad json"})
		return
	}
	if body.Session == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing session"})
		return
	}
	title := strings.TrimSpace(body.Title)
	if title == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "empty title"})
		return
	}
	client := refineClient(r, ClientRef{ID: body.ClientID, Name: body.Name, Platform: body.Platform})
	if err := s.backend.Rename(r.Context(), conversation.ID(body.Session), title, client); err != nil {
		writeBackendErr(w, err)
		return
	}
	s.broadcastSessions()
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

type deleteSessionBody struct {
	Session  string `json:"session"`
	ClientID string `json:"client_id"`
	Name     string `json:"name,omitempty"`
	Platform string `json:"platform,omitempty"`
}

func (s *Server) handleSessionDelete(w http.ResponseWriter, r *http.Request) {
	var body deleteSessionBody
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad json"})
		return
	}
	if body.Session == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing session"})
		return
	}
	client := refineClient(r, ClientRef{ID: body.ClientID, Name: body.Name, Platform: body.Platform})
	res, err := s.backend.Delete(r.Context(), conversation.ID(body.Session), client)
	if err != nil {
		writeBackendErr(w, err)
		return
	}
	if res.Deleted {
		s.broadcastDeleted(body.Session)
		s.broadcastSessions()
	}
	writeJSON(w, http.StatusOK, res)
}

func writeBackendErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrSessionNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "session not found"})
	case errors.Is(err, ErrSessionBusy):
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "session busy"})
	case errors.Is(err, ErrBadRequest):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad request"})
	default:
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// ---------------------------------------------------------------------------
// SSE 下行
// ---------------------------------------------------------------------------

// sseFrame 把一帧编成 SSE 消息。大帧按 wire.Split 切块，每块一条 chunk 事件。
func sseFrame(event string, body []byte) []byte {
	var b strings.Builder
	if len(body) > wire.MaxChunk {
		id := newID()
		chunks, err := wire.Split(id, body)
		if err != nil {
			return nil
		}
		for _, c := range chunks {
			raw, err := json.Marshal(c)
			if err != nil {
				return nil
			}
			b.WriteString("event: chunk\ndata: ")
			b.Write(raw)
			b.WriteString("\n\n")
		}
		return []byte(b.String())
	}
	b.WriteString("event: ")
	b.WriteString(event)
	b.WriteString("\ndata: ")
	b.Write(body)
	b.WriteString("\n\n")
	return []byte(b.String())
}

// handleEvents 下行流：按 ?session= 订阅指定会话 → 握手 → 补发挂起确认 → 持续推送。
func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	q := r.URL.Query()
	connID := newID()
	sub := &subscriber{
		id: newID(), connID: connID,
		deviceID:    strings.TrimSpace(q.Get("client_id")),
		name:        strings.TrimSpace(q.Get("name")),
		platform:    strings.TrimSpace(q.Get("platform")),
		session:     q.Get("session"),
		connectedAt: time.Now(),
		frames:      make(chan []byte, 64),
		closed:      make(chan struct{}),
	}
	if sub.platform == "" {
		sub.platform = "web"
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		http.Error(w, "server closing", http.StatusServiceUnavailable)
		return
	}
	s.clients[sub] = struct{}{}
	// 挂起确认随握手补发，与快照同一过滤：只补发属于本订阅会话的。
	pending := make([]wire.ConfirmRequest, 0, len(s.pending))
	for _, p := range s.pending {
		if p.req.Session != "" && p.req.Session != sub.session {
			continue
		}
		pending = append(pending, p.req)
	}
	seqAtConnect := s.seq.Load()
	s.mu.Unlock()
	defer s.dropSubscriber(sub)

	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	hello, _ := json.Marshal(wire.Hello{
		ClientID: sub.connID, DeviceID: sub.deviceID, Name: sub.name,
		Version: wire.Version, Session: sub.session, Seq: seqAtConnect,
	})
	if _, err := fmt.Fprintf(w, "event: hello\ndata: %s\n\n", hello); err != nil {
		return
	}
	// 挂起中的确认随握手补发：不补，新连上的设备就永远看不见、人也答不了。
	for _, p := range pending {
		if frame := sseFrame("ev", envelopeJSONFor(p.Session, wire.TypeConfirmAsk, p)); frame != nil {
			if _, err := w.Write(frame); err != nil {
				return
			}
		}
	}
	flusher.Flush()

	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-sub.closed:
			return
		case frame := <-sub.frames:
			if _, err := w.Write(frame); err != nil {
				return
			}
			flusher.Flush()
		case <-tick.C:
			if _, err := io.WriteString(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

// envelopeJSONFor 内部事件（不带 seq：确认补发不属于事件流）。Session 留空 = 全局。
func envelopeJSONFor(session, typ string, payload any) []byte {
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil
	}
	env, err := json.Marshal(wire.Envelope{Session: session, Type: typ, Payload: raw})
	if err != nil {
		return nil
	}
	return env
}

func newID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("c%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}
