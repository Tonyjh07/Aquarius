package boot

// srv5_harness_test.go 六步切片验收（SRV5）用的端到端脚手架：
// 脚本化 LLM、真实服务器角色（run -mode=server）、远程界面端（remoteui）与运行端。
// 不碰外部网络，不依赖 GUI。

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/adapter/envclient"
	"github.com/Tonyjh07/Aquarius/internal/adapter/httplink"
	"github.com/Tonyjh07/Aquarius/internal/adapter/jobproc"
	"github.com/Tonyjh07/Aquarius/internal/adapter/remoteui"
	"github.com/Tonyjh07/Aquarius/internal/adapter/toolbuiltin"
	"github.com/Tonyjh07/Aquarius/internal/port"
	"github.com/Tonyjh07/Aquarius/internal/port/envwire"
	"github.com/Tonyjh07/Aquarius/internal/port/wire"
)

// sliceResp 一次脚本模型响应的内容。pauseAt > 0 时在前 pauseAt 条 data 行之后停住，
// 等 release（或客户端断开），用于制造「流到一半」的窗口做插话、停止与确认。
type sliceResp struct {
	lines   []string
	pauseAt int
	reached chan struct{}
	release chan struct{}
	rOnce   sync.Once
}

func (r *sliceResp) releaseNow() {
	if r != nil && r.release != nil {
		r.rOnce.Do(func() { close(r.release) })
	}
}

// sliceLLM 按顺序消费脚本响应的假 LLM 服务器（OpenAI chat SSE）。
type sliceLLM struct {
	mu      sync.Mutex
	resps   []*sliceResp
	reqs    []string
	next    int
	arrived chan int
	srv     *httptest.Server
}

func newSliceLLM(t *testing.T, resps ...*sliceResp) *sliceLLM {
	t.Helper()
	for _, r := range resps {
		if r.pauseAt > 0 {
			r.reached = make(chan struct{})
			r.release = make(chan struct{})
		}
	}
	l := &sliceLLM{resps: resps, arrived: make(chan int, 64)}
	l.srv = httptest.NewServer(http.HandlerFunc(l.serve))
	t.Cleanup(func() {
		for _, r := range resps {
			r.releaseNow()
		}
		l.srv.Close()
	})
	return l
}

func (l *sliceLLM) serve(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/chat/completions" {
		http.NotFound(w, r)
		return
	}
	body, _ := io.ReadAll(r.Body)
	l.mu.Lock()
	i := l.next
	l.next++
	l.reqs = append(l.reqs, string(body))
	var resp *sliceResp
	if i < len(l.resps) {
		resp = l.resps[i]
	}
	l.mu.Unlock()
	select {
	case l.arrived <- i:
	default:
	}
	if resp == nil {
		http.Error(w, "script exhausted", http.StatusInternalServerError)
		return
	}
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "no flusher", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	for j, line := range resp.lines {
		if _, err := io.WriteString(w, line+"\n\n"); err != nil {
			return
		}
		fl.Flush()
		if resp.pauseAt > 0 && j+1 == resp.pauseAt {
			close(resp.reached)
			select {
			case <-resp.release:
			case <-r.Context().Done():
				return
			}
		}
	}
	_, _ = io.WriteString(w, "data: [DONE]\n\n")
	fl.Flush()
}

// waitRequest 等到第 n 个（1 基）请求开始处理。
func (l *sliceLLM) waitRequest(t *testing.T, n int) {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		l.mu.Lock()
		got := len(l.reqs)
		l.mu.Unlock()
		if got >= n {
			return
		}
		select {
		case <-l.arrived:
		case <-deadline:
			t.Fatalf("timed out waiting for LLM request %d (got %d)", n, got)
		}
	}
}

func (l *sliceLLM) request(i int) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if i-1 < len(l.reqs) {
		return l.reqs[i-1]
	}
	return ""
}

func (l *sliceLLM) requestCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.reqs)
}

// sliceServer 一个真实启动的服务器角色（run -mode=server）。
type sliceServer struct {
	t       *testing.T
	dir     string
	prof    string
	addr    string
	token   string
	base    string
	llm     *sliceLLM
	done    chan int
	oldRole Role
	stopOne sync.Once
}

func freeLoopbackAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve loopback port: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

func startSliceServer(t *testing.T, llm *sliceLLM) *sliceServer {
	t.Helper()
	dir := t.TempDir()
	cfg := fmt.Sprintf(`{
  "model": {"providers":[{"name":"openai-compatible","base_url":%q,"keys":[{"api_key":"secret:AQ_E2E_KEY"}],"models":[{"name":"m"}]}],"name":"m"},
  "ui": {"kind":"repl"},
  "limits": {"max_turns": 8, "max_context_tokens": 64000, "tool_output_chars": 20000, "tool_timeout_sec": 60}
}`, llm.srv.URL)
	prof := writeProfileLayout(t, dir, cfg)
	t.Setenv("AQ_E2E_KEY", "test-key")
	addr := freeLoopbackAddr(t)
	s := &sliceServer{
		t: t, dir: dir, prof: prof, addr: addr, token: "slice-token",
		base: "http://" + addr, llm: llm, done: make(chan int, 1), oldRole: procRole,
	}
	args := []string{"-data", dir, "-mode=server", "-listen", addr, "-token", s.token}
	go func() { s.done <- run(args, strings.NewReader(""), io.Discard, io.Discard) }()
	s.waitListening()
	t.Cleanup(s.stop)
	return s
}

func (s *sliceServer) waitListening() {
	s.t.Helper()
	api := s.api()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		var sv httplink.SessionsView
		if err := api.Do(context.Background(), http.MethodGet, "/sessions", nil, nil, &sv); err == nil && len(sv.Sessions) > 0 {
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	s.t.Fatal("slice server did not become reachable with a default session")
}

func (s *sliceServer) api() *httplink.APIClient {
	return httplink.NewClient(httplink.ClientOptions{BaseURL: s.base, Token: s.token})
}

func (s *sliceServer) sessions() []httplink.SessionItem {
	s.t.Helper()
	// 保存走临时文件替换，极短的窗口里目录列表可能读空；短重试后再报告。
	deadline := time.Now().Add(2 * time.Second)
	for {
		var sv httplink.SessionsView
		if err := s.api().Do(context.Background(), http.MethodGet, "/sessions", nil, nil, &sv); err != nil {
			s.t.Fatalf("list sessions: %v", err)
		}
		if len(sv.Sessions) > 0 || time.Now().After(deadline) {
			return sv.Sessions
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (s *sliceServer) defaultSession() string {
	s.t.Helper()
	sv := s.sessions()
	if len(sv) == 0 {
		s.t.Logf("sessions empty; dump follows")
		req, _ := http.NewRequest(http.MethodGet, s.base+"/sessions", nil)
		req.Header.Set("Authorization", "Bearer "+s.token)
		if res, err := http.DefaultClient.Do(req); err == nil {
			b, _ := io.ReadAll(res.Body)
			_ = res.Body.Close()
			s.t.Logf("raw /sessions: %d %s", res.StatusCode, b)
		}
		if files, _ := filepath.Glob(filepath.Join(s.prof, "logs", "aquarius-*.log")); len(files) > 0 {
			if raw, err := os.ReadFile(files[0]); err == nil {
				lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
				if len(lines) > 20 {
					lines = lines[len(lines)-20:]
				}
				s.t.Logf("log tail:\n%s", strings.Join(lines, "\n"))
			}
		}
		s.t.Fatal("server has no session")
	}
	return sv[0].ID
}

// stop 经 /quit 让服务器主循环退出，并还原进程角色。
func (s *sliceServer) stop() {
	s.stopOne.Do(func() {
		// 会话列表在保存替换文件的瞬间可能读空，短重试后再发 /quit。
		var id string
		for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline) && id == ""; {
			var sv httplink.SessionsView
			if err := s.api().Do(context.Background(), http.MethodGet, "/sessions", nil, nil, &sv); err == nil && len(sv.Sessions) > 0 {
				id = sv.Sessions[0].ID
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if id != "" {
			_ = s.api().Do(context.Background(), http.MethodPost, "/input", nil,
				map[string]any{"session": id, "text": "/quit"}, nil)
		}
		select {
		case <-s.done:
		case <-time.After(5 * time.Second):
			s.t.Errorf("slice server did not exit after /quit")
		}
		procRole = s.oldRole
	})
}

// sliceFront 远程界面端的假前端（uigui 的最小替身）：收集事件与对话文本，驱动确认与输入。
type sliceFront struct {
	mu        sync.Mutex
	events    []port.Event
	said      []string
	wake      chan struct{}
	confirmCh chan port.ConfirmRequest
	answerCh  chan port.ConfirmAnswer
	inCh      chan port.UserInput
	interrupt func()
}

func newSliceFront() *sliceFront {
	return &sliceFront{
		wake:      make(chan struct{}, 1),
		confirmCh: make(chan port.ConfirmRequest, 8),
		answerCh:  make(chan port.ConfirmAnswer, 8),
		inCh:      make(chan port.UserInput, 32),
	}
}

func (f *sliceFront) notify() {
	select {
	case f.wake <- struct{}{}:
	default:
	}
}

func (f *sliceFront) Emit(_ context.Context, ev port.Event) error {
	f.mu.Lock()
	f.events = append(f.events, ev)
	f.mu.Unlock()
	f.notify()
	return nil
}

func (f *sliceFront) Say(text string) {
	f.mu.Lock()
	f.said = append(f.said, text)
	f.mu.Unlock()
	f.notify()
}

func (f *sliceFront) Confirm(ctx context.Context, req port.ConfirmRequest) (port.ConfirmAnswer, error) {
	select {
	case f.confirmCh <- req:
	default:
	}
	select {
	case ans := <-f.answerCh:
		return ans, nil
	case <-ctx.Done():
		return port.ConfirmAnswer{}, ctx.Err()
	}
}

func (f *sliceFront) Next(ctx context.Context) (port.UserInput, error) {
	select {
	case in := <-f.inCh:
		return in, nil
	case <-ctx.Done():
		return port.UserInput{}, ctx.Err()
	}
}

func (f *sliceFront) SetInterrupt(fn func()) {
	f.mu.Lock()
	f.interrupt = fn
	f.mu.Unlock()
}

func (f *sliceFront) sendText(text string) {
	f.inCh <- port.UserInput{Text: text}
}

func (f *sliceFront) stopTurn() {
	f.mu.Lock()
	fn := f.interrupt
	f.mu.Unlock()
	if fn != nil {
		fn()
	}
}

// waitEvent 等某条满足条件的事件（含已到达的）。
func (f *sliceFront) waitEvent(t *testing.T, desc string, want func(port.Event) bool) port.Event {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		f.mu.Lock()
		for _, ev := range f.events {
			if want(ev) {
				f.mu.Unlock()
				return ev
			}
		}
		f.mu.Unlock()
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", desc)
		}
		select {
		case <-f.wake:
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func (f *sliceFront) waitSaid(t *testing.T, desc, substr string) string {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		f.mu.Lock()
		for _, s := range f.said {
			if strings.Contains(s, substr) {
				f.mu.Unlock()
				return s
			}
		}
		f.mu.Unlock()
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for said containing %q (%s)", substr, desc)
		}
		select {
		case <-f.wake:
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func (f *sliceFront) deltaText() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var b strings.Builder
	for _, ev := range f.events {
		if d, ok := ev.(port.DeltaEvent); ok && !d.Summary {
			b.WriteString(d.Delta.Text)
		}
	}
	return b.String()
}

func (f *sliceFront) eventCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.events)
}

func (f *sliceFront) findConfirm(t *testing.T, desc string) port.ConfirmRequest {
	t.Helper()
	select {
	case req := <-f.confirmCh:
		return req
	case <-time.After(10 * time.Second):
		t.Fatalf("timed out waiting for confirm (%s)", desc)
		return port.ConfirmRequest{}
	}
}

// sliceUI 一台连到服务器的远程界面端（remoteui + 假前端）。
type sliceUI struct {
	c      *remoteui.Client
	f      *sliceFront
	cancel context.CancelFunc
}

func (s *sliceServer) connectUI(t *testing.T, clientID, name string) *sliceUI {
	t.Helper()
	f := newSliceFront()
	rc, err := remoteui.New(remoteui.Options{
		BaseURL: s.base, Token: s.token, ClientID: clientID, Name: name, Platform: "windows",
		RetryMin: 50 * time.Millisecond, RetryMax: 200 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("remoteui.New: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	rc.Bind(f)
	rc.Start(ctx)
	u := &sliceUI{c: rc, f: f, cancel: cancel}
	t.Cleanup(u.close)
	deadline := time.Now().Add(10 * time.Second)
	for !(rc.Connected() && rc.Current() != "") {
		if time.Now().After(deadline) {
			t.Fatalf("remote ui %s did not connect (connected=%v current=%q)", name, rc.Connected(), rc.Current())
		}
		time.Sleep(20 * time.Millisecond)
	}
	return u
}

func (u *sliceUI) close() {
	u.cancel()
	u.c.Close()
}

// sliceRuntime 一个连到服务器的运行端（真实 envclient + 环境工具，与 runRuntime 同一套装配）。
type sliceRuntime struct {
	t       *testing.T
	envID   string
	name    string
	workDir string
	dir     string
	cancel  context.CancelFunc
	done    chan struct{}
}

func (s *sliceServer) startRuntime(t *testing.T, name, workdir string) *sliceRuntime {
	t.Helper()
	dir := t.TempDir()
	idPath := filepath.Join(dir, "runtime_identity.json")
	ident, err := envclient.EnsureIdentity(idPath, name, "windows")
	if err != nil {
		t.Fatalf("runtime identity: %v", err)
	}
	jobs, err := jobproc.New(filepath.Join(dir, "jobs"), jobproc.Options{})
	if err != nil {
		t.Fatalf("jobproc: %v", err)
	}
	t.Cleanup(jobs.Close)
	all := toolbuiltin.New(toolbuiltin.Deps{Jobs: jobs, ToolTimeout: 60 * time.Second, Sandbox: dir})
	var tools []port.Tool
	var names []string
	for _, tl := range all {
		n := tl.Spec().Name
		if toolbuiltin.IsEnvTool(n) {
			tools = append(tools, tl)
			names = append(names, n)
		}
	}
	cli := envclient.New(envclient.Options{
		BaseURL: s.base, Token: s.token,
		Info: envwire.RegisterRequest{
			Protocol: envwire.Version, EnvID: ident.EnvID, Name: ident.Name,
			Platform: "windows", WorkDir: workdir, PathStyle: "windows", Tools: names,
		},
		Tools: tools, Backoff: 50 * time.Millisecond,
	})
	ctx, cancel := context.WithCancel(context.Background())
	rt := &sliceRuntime{t: t, envID: ident.EnvID, name: name, workDir: workdir, dir: dir, cancel: cancel, done: make(chan struct{})}
	go func() {
		_ = cli.Run(ctx)
		close(rt.done)
	}()
	t.Cleanup(rt.stop)
	rt.waitOnline(s)
	return rt
}

func (rt *sliceRuntime) stop() {
	rt.cancel()
	select {
	case <-rt.done:
	case <-time.After(3 * time.Second):
		rt.t.Errorf("runtime %s did not stop", rt.name)
	}
}

// waitOnline 轮询快照的已知环境清单，等该运行端登记成功。
func (rt *sliceRuntime) waitOnline(s *sliceServer) {
	rt.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		var sv httplink.SessionsView
		if err := s.api().Do(context.Background(), http.MethodGet, "/sessions", nil, nil, &sv); err == nil && len(sv.Sessions) > 0 {
			var snap httplink.Snapshot
			q := url.Values{}
			q.Set("session", sv.Sessions[0].ID)
			if err := s.api().Do(context.Background(), http.MethodGet, "/snapshot", q, nil, &snap); err == nil && snap.Env != nil {
				for _, e := range snap.Env.Environments {
					if e.ID == rt.envID && e.Online {
						return
					}
				}
			}
		}
		time.Sleep(30 * time.Millisecond)
	}
	rt.t.Fatalf("runtime %s (%s) did not come online", rt.name, rt.envID)
}

// snapshot 取会话快照（直接 HTTP，便于多端断言）。
func (s *sliceServer) snapshot(session string) httplink.Snapshot {
	s.t.Helper()
	q := url.Values{}
	q.Set("session", session)
	var lastErr error
	for i := 0; i < 30; i++ {
		var snap httplink.Snapshot
		lastErr = s.api().Do(context.Background(), http.MethodGet, "/snapshot", q, nil, &snap)
		if lastErr == nil {
			return snap
		}
		// 保存替换会话文件时 Windows 可能短暂占住句柄，等一会儿再读。
		time.Sleep(10 * time.Millisecond)
	}
	s.t.Fatalf("snapshot: %v", lastErr)
	return httplink.Snapshot{}
}

// post 发 JSON 请求并解析响应（测试里断言 HTTP 状态）。
func (s *sliceServer) post(path string, body map[string]any, out any) (int, string) {
	s.t.Helper()
	raw, _ := json.Marshal(body)
	req, _ := http.NewRequest(http.MethodPost, s.base+path, strings.NewReader(string(raw)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+s.token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		s.t.Fatalf("POST %s: %v", path, err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	if out != nil && res.StatusCode == http.StatusOK {
		_ = json.Unmarshal(b, out)
	}
	return res.StatusCode, string(b)
}

// fileReadCall 构造一条 file_read 工具调用响应。
func fileReadCall(id, path string) *sliceResp {
	args, _ := json.Marshal(map[string]any{"path": path})
	return &sliceResp{lines: []string{toolCallData(id, "file_read", string(args))}}
}

func textReply(deltas ...string) *sliceResp {
	r := &sliceResp{}
	for _, d := range deltas {
		r.lines = append(r.lines, contentData(d))
	}
	return r
}

// envIDOf 从配置或文件取运行端工作目录常用于测试的绝对路径。
func absIn(t *testing.T, dir, name string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	return p
}

// writeFileForTest 在指定路径落一个测试文件。
func writeFileForTest(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// waitSessionIdle 等目标会话当前轮结束（列表里 Busy 变回 false）。
func waitSessionIdle(t *testing.T, s *sliceServer, session string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		idle := false
		for _, it := range s.sessions() {
			if it.ID == session {
				idle = !it.Busy
			}
		}
		if idle {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("session %s did not become idle", session)
}

// jsonEscaped 把本机路径转成 JSON 字符串里的转义形态，便于在请求正文里查找。
func jsonEscaped(s string) string {
	b, _ := json.Marshal(s)
	if len(b) >= 2 {
		return string(b[1 : len(b)-1])
	}
	return s
}

// sseWatcher 直接消费 /events 下行（协议层观察者）：拿 wire 信封做精确断言。
type sseWatcher struct {
	es     *httplink.EventStream
	mu     sync.Mutex
	events []wire.Envelope
}

func (s *sliceServer) watchSSE(t *testing.T, session, clientID string) *sseWatcher {
	t.Helper()
	es, err := s.api().Events(context.Background(), url.Values{
		"session": {session}, "client_id": {clientID},
	})
	if err != nil {
		t.Fatalf("open events: %v", err)
	}
	w := &sseWatcher{es: es}
	go func() {
		for {
			name, data, err := es.Next()
			if err != nil {
				return
			}
			if name != "ev" {
				continue
			}
			var env wire.Envelope
			if json.Unmarshal(data, &env) != nil {
				continue
			}
			w.mu.Lock()
			w.events = append(w.events, env)
			w.mu.Unlock()
		}
	}()
	t.Cleanup(func() { _ = es.Close() })
	return w
}

func (w *sseWatcher) wait(t *testing.T, desc string, want func(wire.Envelope) bool) wire.Envelope {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		w.mu.Lock()
		for _, ev := range w.events {
			if want(ev) {
				w.mu.Unlock()
				return ev
			}
		}
		w.mu.Unlock()
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for SSE %s", desc)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
