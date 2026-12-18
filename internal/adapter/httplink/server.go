// Package httplink 服务器角色的界面端：HTTP + SSE（协议 v1）。
//
// 它实现前端那几个端口（Presenter / Prompter / Confirmer），把内核的事件投影成线格式
// 广播给所有连着的客户端，把客户端的上行请求排进同一个输入队列。浏览器只是这套端点上的
// 一个渲染器；第三方用任何栈接这几个端点也是一等客户端。
//
// 第一版的范围（docs/aquarius-next-stage.md §9.16 第 1、2、4 步）：开会话、发话、看流式、
// 答确认。会话切换与树管理仍走命令通道（`/switch`、`/new` 等照旧是键入的文本）。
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
	"github.com/Tonyjh07/Aquarius/internal/uiapi"
	"github.com/Tonyjh07/Aquarius/internal/wire"
)

// Options 服务器的装配参数。
type Options struct {
	// Addr 监听地址（`127.0.0.1:8765`）。缺省只用回环。
	Addr string
	// Token 共享口令。非回环监听时必须给（这台机器能跑工具）。
	Token string
	// Page 首页 HTML（由调用方嵌入二进制）。
	Page []byte
	// Log 诊断出口（可为 nil）。只给装配根记「监听在哪」这类事实，不是运行日志。
	Log func(format string, args ...any)
	// Session 当前会话 ID（快照里带给客户端；可为 nil）。
	Session func() conversation.ID
	// Tree 当前会话的消息树只读视图（树面板与树编辑用；可为 nil）。
	Tree port.TreeView
	// Sessions 会话列表只读视图（左栏用；可为 nil）。
	Sessions port.SessionLister
	// Status 当前界面状态（模型、权限档、上下文用量等；可为 nil）。
	Status func() uiapi.Status
	// Busy 各会话是否正在跑一轮（左栏「运行中」态；可为 nil）。
	Busy func() map[conversation.ID]bool
	// Settings 当前会话的生效设置与来源（右栏设置面板；可为 nil）。
	Settings func() *SessionSettings
	// LogTail 运行日志尾部若干行（右栏日志面板；可为 nil）。
	LogTail func(lines int) (string, error)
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

// Server 一个服务器前端实例。零值不可用，用 New 建。
type Server struct {
	opts  Options
	srv   *http.Server
	ln    net.Listener
	token string

	seq atomic.Int64

	mu       sync.Mutex
	clients  map[*subscriber]struct{}
	pending  map[string]*pending
	confirms int
	closed   bool

	inputs    chan port.UserInput
	controls  chan port.UserInput
	interrupt atomic.Pointer[func()]

	// 合批缓冲（见 emitDelta）。与 mu 分开：发帧时要在持有 dmu 的情况下广播，
	// 而广播自己会拿 mu。
	dmu      sync.Mutex
	delta    *wire.Delta
	deltaSig string
	deltaSes string
	deltaAt  time.Time
	lastSend time.Time

	stop chan struct{}

	// recent 最近提交的渲染消息（快照回放用；只留尾部若干条）。
	recent []wire.Message
}

// pending 一条挂起中的确认：谁先答谁生效。
type pending struct {
	req  wire.ConfirmRequest
	done chan wire.ConfirmResolved
}

// subscriber 一条在线下行连接。
type subscriber struct {
	id     string
	name   string
	frames chan []byte
	closed chan struct{}
}

// recentLimit 快照保留的节点条数：够铺首屏，又不至于让 /snapshot 变成整棵历史。
const recentLimit = 40

// inputQueue 上行队列长度。满了回 503：宁可让客户端重试，也不让 HTTP 请求挂在
// 内核忙碌上。
const inputQueue = 32

// controlQueue 控制命令的独立短队列（停止、退出、切换）。它排不进 inputQueue：
// 内核忙碌正是用户按停止的时刻，那条命令不该跟在一队输入后面等，更不该吃 503。
const controlQueue = 8

// batchWindow 连续增量的合批窗口。
//
// 量过一笔账：一条增量一帧时，100 token/s 就是 100 帧/秒、每帧 106 字节（其中 96% 是
// 信封与字段名），400 token/s 时客户端那 64 帧缓冲只够 0.16 秒，网络抖一下就断流。
// 40 ms 窗口把帧率钉成「跟墙钟走」：30 / 100 / 400 token/s 都落在 25 帧/秒上下，而首字
// 延迟最多 40 ms——比一个 token 的生成时间还短。空转后的第一个 token 不等窗口（见
// emitDelta），所以「思考很久再开口」不会额外慢一拍。
const batchWindow = 40 * time.Millisecond

// New 建服务器并开始监听。非回环地址缺令牌直接报错——不给「忘了配令牌」留后门。
func New(opts Options) (*Server, error) {
	addr := opts.Addr
	if addr == "" {
		addr = "127.0.0.1:8765"
	}
	loopback, err := isLoopbackAddr(addr)
	if err != nil {
		return nil, err
	}
	if !loopback && opts.Token == "" {
		return nil, fmt.Errorf("httplink: listening on %s needs a token; set -token or bind 127.0.0.1", addr)
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("httplink: listen %s: %w", addr, err)
	}
	s := &Server{
		opts:     opts,
		token:    opts.Token,
		clients:  map[*subscriber]struct{}{},
		pending:  map[string]*pending{},
		inputs:   make(chan port.UserInput, inputQueue),
		controls: make(chan port.UserInput, controlQueue),
		stop:     make(chan struct{}),
		ln:       ln,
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

// Emit 内核事件 → 线格式广播（Presenter）。
//
// 流式增量先攒着（emitDelta），其余事件先冲刷增量再发：顺序是「一段回答的词」先于
// 「这段回答的结尾」，攒着的增量不能越过后面的工具调用或提交。
func (s *Server) Emit(ctx context.Context, ev port.Event) error {
	if d, ses, sig, ok := deltaOf(ev); ok {
		s.emitDelta(d, ses, sig)
		return nil
	}
	s.flushDelta()

	env, ok, err := wire.FromEvent(s.seq.Add(1), ev)
	if err != nil || !ok {
		if err != nil {
			s.logf("httplink: project event: %v", err)
		}
		return nil
	}
	s.remember(ev)
	raw, err := json.Marshal(env)
	if err != nil {
		return nil
	}
	s.broadcast("ev", raw)
	return nil
}

// emitDelta 把一段增量并进当前缓冲，窗口到了就发。
//
// 同一条消息（同会话、同 message_id、同为摘要流）的增量拼成一帧；三者任一变化就另起
// 一帧——拼错了会把两条消息的正文粘在一起。
func (s *Server) emitDelta(d wire.Delta, session, sig string) {
	s.dmu.Lock()
	defer s.dmu.Unlock()
	if s.delta != nil && s.deltaSig == sig {
		s.delta.Text += d.Text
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
	// 空转后的第一个 token 不等窗口：距上一帧已超过一个窗口，说明此前没有在说话。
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

// flushDeltaLocked 发一帧增量。序号在发帧时才分配：合批后事件数少于序号的话，
// 客户端会把序号空洞当成丢帧。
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
	env, err := json.Marshal(wire.Envelope{Seq: s.seq.Add(1), Session: session, Type: wire.TypeDelta, Payload: payload})
	if err != nil {
		return
	}
	s.broadcast("ev", env)
}

// flushLoop 定时把到期的增量发出去。窗口在「有东西攒着」时才计时，空闲不空转发送。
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

// deltaOf 判定一条事件是不是流式增量。sig 是合批的分组键：会话 + 消息 + 是否摘要流 +
// 是否思维链。四者任一变化都另起一帧——把推理和正文拼进同一帧，前端就分不开了。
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

// Next 取一条上行输入（Prompter）。控制命令优先：内核跑着正是用户按停止的时刻，
// 那条命令不该排在普通输入后面。没有客户端时也照常阻塞：服务器不假设有人在线。
func (s *Server) Next(ctx context.Context) (port.UserInput, error) {
	select {
	case in := <-s.controls:
		return in, nil
	default:
	}
	select {
	case in := <-s.controls:
		return in, nil
	case in := <-s.inputs:
		return in, nil
	case <-ctx.Done():
		return port.UserInput{}, ctx.Err()
	}
}

// Confirm 广播确认请求并挂起，等任一客户端作答（Confirmer）。
//
// 没有超时：等到有人答、这一轮被停止（ctx 取消）、或服务器关闭。挂起期间占用一轮——
// 这是「挂着」的真实代价。
func (s *Server) Confirm(ctx context.Context, req port.ConfirmRequest) (port.ConfirmAnswer, error) {
	session := s.sessionID()
	if id, ok := port.SessionIDFrom(ctx); ok && id != "" {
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
	s.mu.Lock()
	s.confirms++
	p.req.RequestID = fmt.Sprintf("c%d", s.confirms)
	s.pending[p.req.RequestID] = p
	s.mu.Unlock()

	s.pushSession(session, p.req.RequestID, wire.TypeConfirmAsk, p.req)

	select {
	case res := <-p.done:
		return port.ConfirmAnswer{Allow: res.Allow, Persist: res.Persist, Level: res.Level}, nil
	case <-ctx.Done():
		s.dropPending(p.req.RequestID, wire.ConfirmResolved{RequestID: p.req.RequestID, Note: "turn stopped"})
		return port.ConfirmAnswer{}, ctx.Err()
	}
}

// Ask 提问面（Asker）不在第一版：Web 只做「用」里的确认与输入，提问留在有本地界面的
// 形态。给一句能读懂的原因，而不是假装无人值守。
func (s *Server) Ask(ctx context.Context, req port.AskRequest) (port.AskAnswer, error) {
	return port.AskAnswer{}, errors.New("asking is not available over the web link yet")
}

// Say 一行会话文本（命令回执、启动提示）走通知事件。
func (s *Server) Say(text string) {
	s.Emit(context.Background(), port.NoticeEvent{Text: text}) //nolint:errcheck // 通知失败没有补救动作
}

// Prompt 输入提示：服务器端没有「提示符」可打，空实现。
func (s *Server) Prompt() {}

// SetInterrupt 注入「停止本轮」回调（POST /cancel 触发）。
func (s *Server) SetInterrupt(fn func()) {
	if fn == nil {
		s.interrupt.Store(nil)
		return
	}
	s.interrupt.Store(&fn)
}

// Wake 空闲唤醒：插一条 Wake 输入把阻塞的 Next 敲醒。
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
	s.mu.Unlock()

	close(s.stop)  // 先停合批定时器
	s.flushDelta() // 攒着的最后一段词不能随连接一起丢掉：这时客户端还在表里

	s.mu.Lock()
	subs := make([]*subscriber, 0, len(s.clients))
	for c := range s.clients {
		subs = append(subs, c)
	}
	s.clients = map[*subscriber]struct{}{}
	s.mu.Unlock()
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

// broadcast 把一帧发给所有在线客户端。发送队列满就断开那个客户端：慢消费者不该拖住
// 内核的事件循环。
func (s *Server) broadcast(event string, body []byte) {
	frame := sseFrame(event, body)
	s.mu.Lock()
	targets := make([]*subscriber, 0, len(s.clients))
	for c := range s.clients {
		targets = append(targets, c)
	}
	s.mu.Unlock()
	for _, c := range targets {
		select {
		case c.frames <- frame:
		default:
			s.dropSubscriber(c)
		}
	}
}

// push 发一条不带会话归属的内部事件（内部用：确认请求）。
func (s *Server) push(id, typ string, payload any) {
	s.pushSession("", id, typ, payload)
}

// pushSession 发一条带 JSON 负载与会话归属的内部事件（确认请求与裁决）。
func (s *Server) pushSession(session, id, typ string, payload any) {
	s.flushDelta() // 确认要排在这一段词后面：先发词，再发问题
	raw, err := json.Marshal(payload)
	if err != nil {
		return
	}
	env, err := json.Marshal(wire.Envelope{Seq: s.seq.Add(1), Session: session, Type: typ, Payload: raw})
	if err != nil {
		return
	}
	s.broadcast("ev", env)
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

// resolve 处理一次确认应答：先答者生效，后到者收到「已被处理」。
func (s *Server) resolve(id string, res wire.ConfirmResolved) (bool, string) {
	s.mu.Lock()
	p, ok := s.pending[id]
	if !ok {
		s.mu.Unlock()
		return false, "already resolved"
	}
	delete(s.pending, id)
	s.mu.Unlock()
	res.RequestID = id
	p.done <- res
	return true, ""
}

// dropPending 让一条挂起的确认以「未答」收场（本轮被停止、服务器关闭）。
func (s *Server) dropPending(id string, res wire.ConfirmResolved) {
	session := s.pendingSession(id)
	res.Session = session
	if ok, _ := s.resolve(id, res); ok {
		s.pushSession(session, id, wire.TypeConfirmDone, res)
	}
}

// pendingSession 取某条挂起确认所属的会话（不存在时返回空）。
func (s *Server) pendingSession(id string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p := s.pending[id]; p != nil {
		return p.req.Session
	}
	return ""
}

// remember 记下最近提交的节点，供快照使用。
func (s *Server) remember(ev port.Event) {
	if _, ok := ev.(port.ClearEvent); ok {
		s.mu.Lock()
		s.recent = nil
		s.mu.Unlock()
		return
	}
	if _, ok := ev.(*port.ClearEvent); ok {
		s.mu.Lock()
		s.recent = nil
		s.mu.Unlock()
		return
	}
	var m conversation.Message
	switch e := ev.(type) {
	case port.CommittedEvent:
		m = e.Message
	case port.HistoryEvent:
		m = e.Message
	default:
		return
	}
	wm := wire.ProjectMessage(m)
	s.mu.Lock()
	s.recent = append(s.recent, wm)
	if len(s.recent) > recentLimit {
		s.recent = s.recent[len(s.recent)-recentLimit:]
	}
	s.mu.Unlock()
}

// snapshot 当前视图：会话、待答确认、最近节点、界面状态。
type snapshot struct {
	Version  int                   `json:"version"`
	Session  string                `json:"session,omitempty"`
	Pending  []wire.ConfirmRequest `json:"pending,omitempty"`
	Recent   []wire.Message        `json:"recent,omitempty"`
	Clients  int                   `json:"clients"`
	Status   *statusView           `json:"status,omitempty"`
	Settings *SessionSettings      `json:"settings,omitempty"`
}

// statusView 状态行与概览面板的只读投影。字段缺省都用 omitempty，让空状态保持轻量。
type statusView struct {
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

func (s *Server) status() *statusView {
	if s.opts.Status == nil {
		return nil
	}
	st := s.opts.Status()
	return &statusView{
		Model: st.Model, Level: st.Level, Effort: st.Effort, Mode: st.Mode,
		Profile: st.Profile, Unattended: st.Unattended,
		Title: st.Facts.Title, ConvID: st.Facts.ConvID,
		CtxTokens: st.Facts.CtxTokens, CtxMax: st.Facts.CtxMax, CtxExact: st.Facts.CtxExact,
		SumIn: st.Facts.SumIn, SumOut: st.Facts.SumOut,
		LastIn: st.Facts.LastIn, LastOut: st.Facts.LastOut,
	}
}

func (s *Server) snap() snapshot {
	s.mu.Lock()
	out := snapshot{Version: wire.Version, Clients: len(s.clients), Recent: append([]wire.Message{}, s.recent...)}
	for _, p := range s.pending {
		out.Pending = append(out.Pending, p.req)
	}
	s.mu.Unlock()
	if s.opts.Session != nil {
		out.Session = string(s.opts.Session())
	}
	out.Status = s.status()
	if s.opts.Settings != nil {
		out.Settings = s.opts.Settings()
	}
	return out
}

// sessionItem 左栏会话行。
type sessionItem struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	UpdatedAt time.Time `json:"updated_at"`
	Messages  int       `json:"messages"`
	Current   bool      `json:"current"`
	Busy      bool      `json:"busy,omitempty"`
	Pending   int       `json:"pending,omitempty"`
}

type sessionsView struct {
	Version   int           `json:"version"`
	Available bool          `json:"available"`
	Current   string        `json:"current,omitempty"`
	Sessions  []sessionItem `json:"sessions"`
}

func (s *Server) sessions() sessionsView {
	out := sessionsView{Version: wire.Version, Sessions: []sessionItem{}}
	if s.opts.Session != nil {
		out.Current = string(s.opts.Session())
	}
	if s.opts.Sessions == nil {
		return out
	}
	out.Available = true
	var busy map[conversation.ID]bool
	if s.opts.Busy != nil {
		busy = s.opts.Busy()
	}
	pending := map[string]int{}
	s.mu.Lock()
	for _, p := range s.pending {
		if p.req.Session != "" {
			pending[p.req.Session]++
		}
	}
	s.mu.Unlock()
	for _, v := range s.opts.Sessions.List() {
		id := string(v.ID)
		out.Sessions = append(out.Sessions, sessionItem{
			ID: id, Title: v.Title, UpdatedAt: v.UpdatedAt,
			Messages: v.Messages, Current: v.Current || id == out.Current,
			Busy: busy[v.ID], Pending: pending[id],
		})
	}
	return out
}

// watchSessions 持续比较会话列表投影，变化时推一条 sessions 事件（左栏的分组、三态、
// 双端增删改都由此同步；客户端不需要轮询）。
func (s *Server) watchSessions() {
	baseline, _ := json.Marshal(s.sessions())
	last := string(baseline)
	go func() {
		t := time.NewTicker(250 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-s.stop:
				return
			case <-t.C:
				v := s.sessions()
				raw, err := json.Marshal(v)
				if err != nil || string(raw) == last {
					continue
				}
				last = string(raw)
				env, err := json.Marshal(wire.Envelope{Seq: s.seq.Add(1), Type: wire.TypeSessions, Payload: raw})
				if err == nil {
					s.broadcast("ev", env)
				}
			}
		}
	}()
}

// treeNode 树面板的单节点投影。
type treeNode struct {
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

type treeEditView struct {
	Active bool `json:"active"`
	Edits  int  `json:"edits"`
}

type treeView struct {
	Session  string       `json:"session,omitempty"`
	Revision uint64       `json:"revision"`
	Anchor   string       `json:"anchor,omitempty"`
	Total    int          `json:"total"`
	Nodes    []treeNode   `json:"nodes"`
	Edit     treeEditView `json:"edit"`
}

func (s *Server) tree() treeView {
	out := treeView{Nodes: []treeNode{}}
	if s.opts.Session != nil {
		out.Session = string(s.opts.Session())
	}
	if s.opts.Tree == nil {
		return out
	}
	if g, ok := s.opts.Tree.Graph(); ok {
		out.Revision = g.Revision
		out.Anchor = string(g.Anchor)
		out.Total = g.Total
		out.Nodes = make([]treeNode, 0, len(g.Nodes))
		for _, n := range g.Nodes {
			out.Nodes = append(out.Nodes, treeNode{
				ID: string(n.ID), Parent: string(n.Parent), Role: string(n.Role),
				Snippet: n.Snippet, Source: n.Source, Trigger: n.Trigger,
				CreatedAt: n.CreatedAt, EdgeKind: string(n.EdgeKind),
				SiblingIdx: n.SiblingIdx, SiblingCount: n.SiblingCount,
			})
		}
	}
	out.Edit.Active, out.Edit.Edits = s.opts.Tree.TreeEditState()
	return out
}

// ---------------------------------------------------------------------------
// HTTP 路由
// ---------------------------------------------------------------------------

func (s *Server) routes() http.Handler {
	api := http.NewServeMux()
	api.HandleFunc("GET /", s.handlePage)
	api.HandleFunc("GET /events", s.handleEvents)
	api.HandleFunc("GET /snapshot", s.handleSnapshot)
	api.HandleFunc("GET /sessions", s.handleSessions)
	api.HandleFunc("GET /tree", s.handleTree)
	api.HandleFunc("GET /node", s.handleNode)
	api.HandleFunc("GET /log", s.handleLog)
	api.HandleFunc("POST /input", s.handleInput)
	api.HandleFunc("POST /command", s.handleCommand)
	api.HandleFunc("POST /confirm", s.handleConfirm)
	api.HandleFunc("POST /cancel", s.handleCancel)

	// ECharts 是公开的第三方运行时，不含用户数据；单独放行，脚本标签才能直接引用。
	mux := http.NewServeMux()
	mux.HandleFunc("GET /assets/echarts.min.js", s.handleECharts)
	mux.Handle("/", s.withToken(api))
	return mux
}

// withToken 令牌校验：回环监听且没配令牌时全放行；配了令牌就要求 Bearer 或 ?token=。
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

func (s *Server) handlePage(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(s.opts.Page)
}

func (s *Server) handleSnapshot(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.snap())
}

func (s *Server) handleSessions(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.sessions())
}

func (s *Server) handleTree(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.tree())
}

// handleNode 返回节点正文全文（树面板选中节点时按需取，不把整树正文一次传完）。
func (s *Server) handleNode(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing id"})
		return
	}
	if s.opts.Tree == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "tree unavailable"})
		return
	}
	text, ok := s.opts.Tree.NodeText(conversation.MessageID(id))
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "node not found"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"id": id, "text": text})
}

func (s *Server) handleECharts(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	_, _ = w.Write(ECharts())
}

// handleLog 日志尾，最近 20 行（日志面板只读）。
func (s *Server) handleLog(w http.ResponseWriter, r *http.Request) {
	if s.opts.LogTail == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "log unavailable"})
		return
	}
	lines, err := s.opts.LogTail(20)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "log unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"lines": lines})
}

type inputBody struct {
	Text string `json:"text"`
	// Name 设备名快照（写进运行日志的 client 维度；第一版只回显，不入库）。
	Name string `json:"name,omitempty"`
}

func (s *Server) handleInput(w http.ResponseWriter, r *http.Request) {
	s.enqueue(w, r)
}

// handleCommand 命令通道。第一版与 /input 共用同一个队列：命令本来就是键入文本的一种，
// 内核侧的解析在 uicommon.ParseInput 里，两条路不会得出两种解释。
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
	in := uicommon.ParseInput(body.Text)
	if controlInput(in) {
		select {
		case s.controls <- in:
			writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		default:
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "kernel busy"})
		}
		return
	}
	select {
	case s.inputs <- in:
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	default:
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "kernel busy"})
	}
}

// controlInput 该走优先队列的命令：退出、切换、新建。这一组回答的是「内核忙着等人的
// 时候，哪些命令仍然要立刻生效」，与 boot 里那组「绕开会话自己的队列」不是一回事
// （那组只管 switch / new，且要先看树编辑模式）。停止不走这里——它有 POST /cancel。
func controlInput(in port.UserInput) bool {
	if in.Command == nil {
		return false
	}
	switch in.Command.Name {
	case "quit", "switch", "new":
		return true
	}
	return false
}

type confirmBody struct {
	RequestID string `json:"request_id"`
	Allow     bool   `json:"allow"`
	Persist   bool   `json:"persist"`
	Level     string `json:"level"`
	By        string `json:"by"`
}

func (s *Server) handleConfirm(w http.ResponseWriter, r *http.Request) {
	var body confirmBody
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad json"})
		return
	}
	session := s.pendingSession(body.RequestID)
	res := wire.ConfirmResolved{RequestID: body.RequestID, Allow: body.Allow, Persist: body.Persist, Level: body.Level, By: body.By, Note: noteBy(body.By), Session: session}
	ok, note := s.resolve(body.RequestID, res)
	if !ok {
		writeJSON(w, http.StatusConflict, map[string]string{"error": note})
		return
	}
	s.pushSession(session, body.RequestID, wire.TypeConfirmDone, res)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// noteBy 裁决结果的说明句（客户端据此在别处关窗时说清是谁批的）。
func noteBy(by string) string {
	if by == "" {
		return ""
	}
	return "resolved by " + by
}

func (s *Server) handleCancel(w http.ResponseWriter, r *http.Request) {
	if fn := s.interrupt.Load(); fn != nil {
		(*fn)()
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": false})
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

// handleEvents 下行流：握手 → 补发待答确认 → 持续推送。断了不补播（客户端重连后
// 用 /snapshot 重新对齐）。
func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	sub := &subscriber{id: newID(), name: strings.TrimSpace(r.URL.Query().Get("name")), frames: make(chan []byte, 64), closed: make(chan struct{})}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		http.Error(w, "server closing", http.StatusServiceUnavailable)
		return
	}
	s.clients[sub] = struct{}{}
	pending := make([]wire.ConfirmRequest, 0, len(s.pending))
	for _, p := range s.pending {
		pending = append(pending, p.req)
	}
	s.mu.Unlock()
	defer s.dropSubscriber(sub)

	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	hello, _ := json.Marshal(wire.Hello{ClientID: sub.id, Version: wire.Version, Session: s.sessionID()})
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

// envelopeJSON 内部事件（不带 seq：确认补发不属于事件流）。Session 留空 = 全局。
func envelopeJSON(typ string, payload any) []byte {
	return envelopeJSONFor("", typ, payload)
}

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

func (s *Server) sessionID() string {
	if s.opts.Session == nil {
		return ""
	}
	return string(s.opts.Session())
}

func newID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("c%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}
