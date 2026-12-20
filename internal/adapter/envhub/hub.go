// Package envhub 服务器侧运行环境注册表与反向工具调用（SRV4b）。
//
// 运行端主动向服务器登记并挂一条 SSE 长连接；服务器经这条连接下发 runtime.call，
// 运行端用普通 POST 回传结果与心跳。环境离线时在途调用立即失败（不挂死），之后的调用
// 由代理工具返回 OK=false 的 env_offline，不重试、不回落服务器本机环境。
package envhub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/port"
	"github.com/Tonyjh07/Aquarius/internal/port/envwire"
)

var (
	// ErrEnvOffline 环境不在线。
	ErrEnvOffline = errors.New("runtime environment offline")
	// ErrUnknownEnv 环境 ID 未登记。
	ErrUnknownEnv = errors.New("unknown runtime environment")
)

// Options 注册表参数；零值走缺省心跳（5s / 15s）。
type Options struct {
	Heartbeat    time.Duration
	OfflineAfter time.Duration
	// Build 服务器自身构建版本：只用于登记时发现两端版本漂移并记一条 warn，不拒载。
	Build string
	Log   func(format string, args ...any)
}

type callWaiter struct {
	connID string
	ch     chan envwire.Result
}

type runtimeConn struct {
	id       string
	envID    string
	send     chan envwire.Envelope
	attached bool
	done     chan struct{}
	once     sync.Once
	lastHB   time.Time
}

func (c *runtimeConn) close() { c.once.Do(func() { close(c.done) }) }

type envState struct {
	info port.EnvInfo
	conn *runtimeConn
}

// Hub 环境注册表 + 调用路由。同时实现 port.EnvDirectory 与 http.Handler 的一部分
// （HTTP 端点见 http.go）。
type Hub struct {
	mu      sync.Mutex
	envs    map[string]*envState
	order   []string
	conns   map[string]*runtimeConn
	waits   map[string]*callWaiter
	seq     atomic.Uint64
	hb      time.Duration
	offline time.Duration
	build   string
	logf    func(format string, args ...any)
	stop    chan struct{}
	once    sync.Once
}

// New 建空注册表并起离线扫描协程；Close 停止它。
func New(opts Options) *Hub {
	hb := opts.Heartbeat
	if hb <= 0 {
		hb = 5 * time.Second
	}
	off := opts.OfflineAfter
	if off <= 0 {
		off = 15 * time.Second
	}
	h := &Hub{
		envs:    map[string]*envState{},
		conns:   map[string]*runtimeConn{},
		waits:   map[string]*callWaiter{},
		hb:      hb,
		offline: off,
		build:   opts.Build,
		logf:    opts.Log,
		stop:    make(chan struct{}),
	}
	go h.sweepLoop()
	return h
}

// Close 停止扫描并让所有在线连接收尾（在途调用随 done 失败）。
func (h *Hub) Close() {
	h.once.Do(func() {
		close(h.stop)
		h.mu.Lock()
		conns := make([]*runtimeConn, 0, len(h.conns))
		for _, c := range h.conns {
			conns = append(conns, c)
		}
		for _, e := range h.envs {
			if e.conn != nil {
				e.conn.close()
				e.conn = nil
			}
			e.info.Online = false
		}
		h.conns = map[string]*runtimeConn{}
		h.waits = map[string]*callWaiter{}
		h.mu.Unlock()
		for _, c := range conns {
			c.close()
		}
	})
}

// HeartbeatInterval 注册响应里告诉运行端的心跳间隔。
func (h *Hub) HeartbeatInterval() time.Duration { return h.hb }

func (h *Hub) sweepLoop() {
	step := h.hb
	if step > time.Second {
		step = time.Second
	}
	if step < 100*time.Millisecond {
		step = 100 * time.Millisecond
	}
	t := time.NewTicker(step)
	defer t.Stop()
	for {
		select {
		case <-h.stop:
			return
		case <-t.C:
			h.sweep()
		}
	}
}

func (h *Hub) sweep() {
	now := time.Now()
	var dead []*runtimeConn
	h.mu.Lock()
	for _, c := range h.conns {
		if now.Sub(c.lastHB) > h.offline {
			dead = append(dead, c)
		}
	}
	h.mu.Unlock()
	for _, c := range dead {
		h.dropConn(c, "heartbeat timeout")
	}
}

// Register 登记一个运行端环境，返回连接 ID。同一 env_id 重登记会替换旧连接并让旧连接
// 上的在途调用失败（旧运行端进程退出/重连）。
func (h *Hub) Register(req envwire.RegisterRequest) (envwire.RegisterResponse, error) {
	if req.Protocol != envwire.Version {
		return envwire.RegisterResponse{}, fmt.Errorf("runtime protocol %d unsupported (want %d)", req.Protocol, envwire.Version)
	}
	if req.EnvID == "" {
		return envwire.RegisterResponse{}, errors.New("env_id required")
	}
	req.PathStyle = strings.ToLower(strings.TrimSpace(req.PathStyle))
	if req.PathStyle != "posix" && req.PathStyle != "windows" {
		return envwire.RegisterResponse{}, errors.New(`path_style required: "posix" or "windows"`)
	}
	if h.build != "" && req.Build != "" && req.Build != h.build && h.logf != nil {
		h.logf("envhub: env %s build %s differs from server %s", req.EnvID, req.Build, h.build)
	}
	id := fmt.Sprintf("rt-%d", h.seq.Add(1))
	now := time.Now()
	c := &runtimeConn{
		id:     id,
		envID:  req.EnvID,
		send:   make(chan envwire.Envelope, 64),
		done:   make(chan struct{}),
		lastHB: now,
	}
	info := port.EnvInfo{
		ID: req.EnvID, Name: req.Name, Platform: req.Platform,
		WorkDir: req.WorkDir, PathStyle: req.PathStyle,
		Tools: append([]string(nil), req.Tools...), Online: true,
	}
	if info.Name == "" {
		info.Name = req.EnvID
	}
	var old *runtimeConn
	h.mu.Lock()
	st, ok := h.envs[req.EnvID]
	if !ok {
		st = &envState{}
		h.envs[req.EnvID] = st
		h.order = append(h.order, req.EnvID)
	}
	old = st.conn
	st.info = info
	st.conn = c
	h.conns[id] = c
	h.mu.Unlock()
	if old != nil {
		h.dropConn(old, "replaced")
	}
	return envwire.RegisterResponse{ConnID: id, HeartbeatMS: int(h.hb / time.Millisecond)}, nil
}

// Attach 打开某连接的 SSE 下行；返回事件通道、连接关闭通道与断开函数。
// 连接已失效返回 false。
func (h *Hub) Attach(connID string) (<-chan envwire.Envelope, <-chan struct{}, func(), bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	c, ok := h.conns[connID]
	if !ok {
		return nil, nil, nil, false
	}
	if c.attached {
		return nil, nil, nil, false
	}
	c.attached = true
	detach := func() { h.dropConn(c, "stream closed") }
	return c.send, c.done, detach, true
}

// Heartbeat 记录一次运行端上行心跳。
func (h *Hub) Heartbeat(connID string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	c, ok := h.conns[connID]
	if !ok {
		return false
	}
	c.lastHB = time.Now()
	return true
}

// Deliver 交付一条运行端结果；未知或已取消的 call_id 返回 false。
func (h *Hub) Deliver(res envwire.Result) bool {
	h.mu.Lock()
	w, ok := h.waits[res.CallID]
	if ok && w.connID != res.ConnID {
		// 别的连接不能冒领（也不能顺手删掉）这次调用的等待者。
		h.mu.Unlock()
		return false
	}
	if ok {
		delete(h.waits, res.CallID)
	}
	h.mu.Unlock()
	if !ok {
		return false
	}
	select {
	case w.ch <- res:
		return true
	default:
		return false
	}
}

func (h *Hub) dropConn(c *runtimeConn, reason string) {
	if c == nil {
		return
	}
	h.mu.Lock()
	_, alive := h.conns[c.id]
	if !alive {
		h.mu.Unlock()
		return
	}
	delete(h.conns, c.id)
	if st := h.envs[c.envID]; st != nil && st.conn == c {
		st.conn = nil
		st.info.Online = false
	}
	h.mu.Unlock()
	c.close()
	if h.logf != nil {
		h.logf("envhub: env %s offline (%s)", c.envID, reason)
	}
}

// Call 向指定环境发一次工具调用，阻塞到结果、取消或环境离线。
func (h *Hub) Call(ctx context.Context, envID string, call envwire.Call) (envwire.Result, error) {
	h.mu.Lock()
	st, ok := h.envs[envID]
	if !ok {
		h.mu.Unlock()
		return envwire.Result{}, ErrUnknownEnv
	}
	c := st.conn
	if c == nil || !st.info.Online {
		h.mu.Unlock()
		return envwire.Result{}, ErrEnvOffline
	}
	callID := fmt.Sprintf("call-%d", h.seq.Add(1))
	call.CallID = callID
	wait := &callWaiter{connID: c.id, ch: make(chan envwire.Result, 1)}
	h.waits[callID] = wait
	h.mu.Unlock()

	payload, err := json.Marshal(call)
	if err != nil {
		h.removeWait(callID)
		return envwire.Result{}, err
	}
	ev := envwire.Envelope{Type: envwire.EventCall, Payload: payload}
	select {
	case c.send <- ev:
	case <-c.done:
		h.removeWait(callID)
		return envwire.Result{}, ErrEnvOffline
	case <-ctx.Done():
		h.removeWait(callID)
		return envwire.Result{}, ctx.Err()
	}

	select {
	case res := <-wait.ch:
		return res, nil
	case <-c.done:
		h.removeWait(callID)
		return envwire.Result{}, ErrEnvOffline
	case <-ctx.Done():
		h.removeWait(callID)
		// 尽力通知运行端取消；结果晚到会被 Deliver 当作未知 call_id 丢弃。
		h.sendCancel(c, callID, "context done")
		return envwire.Result{}, ctx.Err()
	}
}

func (h *Hub) removeWait(callID string) {
	h.mu.Lock()
	delete(h.waits, callID)
	h.mu.Unlock()
}

func (h *Hub) sendCancel(c *runtimeConn, callID, reason string) {
	raw, err := json.Marshal(envwire.Cancel{CallID: callID, Reason: reason})
	if err != nil {
		return
	}
	select {
	case c.send <- envwire.Envelope{Type: envwire.EventCancel, Payload: raw}:
	default:
	}
}

// List 实现 port.EnvDirectory。
func (h *Hub) List() []port.EnvInfo {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]port.EnvInfo, 0, len(h.order))
	for _, id := range h.order {
		st := h.envs[id]
		if st == nil {
			continue
		}
		cp := st.info
		cp.Tools = append([]string(nil), st.info.Tools...)
		out = append(out, cp)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Online && !out[j].Online })
	return out
}

// Lookup 实现 port.EnvDirectory。
func (h *Hub) Lookup(id string) (port.EnvInfo, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	st, ok := h.envs[id]
	if !ok {
		return port.EnvInfo{}, false
	}
	cp := st.info
	cp.Tools = append([]string(nil), st.info.Tools...)
	return cp, true
}

// Default 实现 port.EnvDirectory：第一个在线运行端；没有返回 false。
func (h *Hub) Default() (port.EnvInfo, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, id := range h.order {
		st := h.envs[id]
		if st != nil && st.conn != nil && st.info.Online {
			cp := st.info
			cp.Tools = append([]string(nil), st.info.Tools...)
			return cp, true
		}
	}
	return port.EnvInfo{}, false
}

// ManifestHas 某环境声明清单里是否包含工具名（离线后仍保留上次声明）。
func (h *Hub) ManifestHas(envID, toolName string) bool {
	info, ok := h.Lookup(envID)
	if !ok {
		return false
	}
	for _, n := range info.Tools {
		if n == toolName {
			return true
		}
	}
	return false
}
