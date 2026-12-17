package httplink

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
	"github.com/Tonyjh07/Aquarius/internal/uiapi"
	"github.com/Tonyjh07/Aquarius/internal/wire"
)

func newTestServer(t *testing.T, opts Options) *Server {
	t.Helper()
	opts.Addr = "127.0.0.1:0"
	if opts.Page == nil {
		opts.Page = []byte("<!doctype html><title>t</title>")
	}
	s, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func post(t *testing.T, s *Server, path, body string) *http.Response {
	t.Helper()
	res, err := http.Post("http://"+s.Addr()+path, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = res.Body.Close() })
	return res
}

// sse 读一条下行流，按事件名回调。
func sse(t *testing.T, s *Server) *bufio.Scanner {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+s.Addr()+"/events", nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = res.Body.Close() })
	return bufio.NewScanner(res.Body)
}

// nextEvent 扫描到下一条 data 行，返回 (event, data)。
func nextEvent(t *testing.T, sc *bufio.Scanner) (string, string) {
	t.Helper()
	event := "message"
	done := make(chan struct{})
	var ev, data string
	go func() {
		defer close(done)
		for sc.Scan() {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "event: "):
				ev = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				data = strings.TrimPrefix(line, "data: ")
				return
			}
		}
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("等下行事件超时")
	}
	if ev != "" {
		event = ev
	}
	if data == "" {
		t.Fatal("收到空 data")
	}
	return event, data
}

// TestInputAndCommandQueue 上行文本进同一个队列，命令解析走共用切分。
func TestInputAndCommandQueue(t *testing.T) {
	s := newTestServer(t, Options{})
	if res := post(t, s, "/input", `{"text":"你好"}`); res.StatusCode != http.StatusOK {
		t.Fatalf("input = %d", res.StatusCode)
	}
	in, err := s.Next(context.Background())
	if err != nil || in.Text != "你好" || in.Command != nil {
		t.Fatalf("in = %+v err = %v", in, err)
	}
	if res := post(t, s, "/command", `{"text":"/mode b"}`); res.StatusCode != http.StatusOK {
		t.Fatalf("command = %d", res.StatusCode)
	}
	in, err = s.Next(context.Background())
	if err != nil || in.Command == nil || in.Command.Name != "mode" {
		t.Fatalf("in = %+v err = %v", in, err)
	}
	if res := post(t, s, "/input", `{"text":"  "}`); res.StatusCode != http.StatusBadRequest {
		t.Fatalf("空文本应当 400，得到 %d", res.StatusCode)
	}
}

// TestConfirmFirstAnswerWins 确认广播给所有端，先答者生效，后到者按「已处理」。
func TestConfirmFirstAnswerWins(t *testing.T) {
	s := newTestServer(t, Options{})
	sc := sse(t, s)
	if ev, _ := nextEvent(t, sc); ev != "hello" {
		t.Fatalf("第一帧应当是 hello，得到 %q", ev)
	}

	type result struct {
		ans port.ConfirmAnswer
		err error
	}
	got := make(chan result, 1)
	go func() {
		ans, err := s.Confirm(context.Background(), port.ConfirmRequest{Tool: "file_write", Prompt: "写文件？", CanPersist: true})
		got <- result{ans, err}
	}()

	ev, data := nextEvent(t, sc)
	if ev != "ev" {
		t.Fatalf("确认应当走 ev 帧，得到 %q", ev)
	}
	var env wire.Envelope
	if err := json.Unmarshal([]byte(data), &env); err != nil {
		t.Fatal(err)
	}
	if env.Type != wire.TypeConfirmAsk {
		t.Fatalf("type = %s", env.Type)
	}
	var req wire.ConfirmRequest
	_ = json.Unmarshal(env.Payload, &req)
	if req.RequestID == "" || req.Tool != "file_write" {
		t.Fatalf("确认请求 = %+v", req)
	}

	if res := post(t, s, "/confirm", `{"request_id":"`+req.RequestID+`","allow":true,"by":"laptop"}`); res.StatusCode != http.StatusOK {
		t.Fatalf("确认 = %d", res.StatusCode)
	}
	select {
	case r := <-got:
		if r.err != nil || !r.ans.Allow {
			t.Fatalf("答案 = %+v err = %v", r.ans, r.err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("确认没有回到内核")
	}
	// 第二条（另一台设备）晚到：不是错误，按「已处理」告诉他。
	if res := post(t, s, "/confirm", `{"request_id":"`+req.RequestID+`","allow":false}`); res.StatusCode != http.StatusConflict {
		t.Fatalf("重复确认应当 409，得到 %d", res.StatusCode)
	}
}

// TestPendingConfirmReplayedOnConnect 挂起中的确认随握手补发：新连上的设备也答得了。
func TestPendingConfirmReplayedOnConnect(t *testing.T) {
	s := newTestServer(t, Options{})
	go func() { _, _ = s.Confirm(context.Background(), port.ConfirmRequest{Prompt: "读文件？"}) }()
	// 等请求进挂起表。
	deadline := time.Now().Add(2 * time.Second)
	for {
		s.mu.Lock()
		n := len(s.pending)
		s.mu.Unlock()
		if n == 1 || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	sc := sse(t, s)
	if ev, _ := nextEvent(t, sc); ev != "hello" {
		t.Fatalf("hello = %q", ev)
	}
	ev, data := nextEvent(t, sc)
	if ev != "ev" || !strings.Contains(data, wire.TypeConfirmAsk) {
		t.Fatalf("补发 = %q %s", ev, data)
	}
}

// TestSnapshotRecentAndSession 快照带最近节点与会话 ID。
func TestSnapshotRecentAndSession(t *testing.T) {
	s := newTestServer(t, Options{Session: func() conversation.ID { return "s1" }})
	_ = s.Emit(context.Background(), port.CommittedEvent{Message: conversation.Message{
		ID: "m1", Role: conversation.RoleUser, Content: []conversation.Part{{Kind: conversation.PartText, Text: "hi"}},
	}})
	res, err := http.Get("http://" + s.Addr() + "/snapshot")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var snap snapshot
	if err := json.NewDecoder(res.Body).Decode(&snap); err != nil {
		t.Fatal(err)
	}
	if snap.Session != "s1" || snap.Version != wire.Version || len(snap.Recent) != 1 {
		t.Fatalf("快照 = %+v", snap)
	}
}

// TestLoopbackTokenPolicy 非回环监听必须带令牌；带了令牌没凭证一律 401。
func TestLoopbackTokenPolicy(t *testing.T) {
	if _, err := New(Options{Addr: "0.0.0.0:0"}); err == nil {
		t.Fatal("非回环且无令牌应当拒绝启动")
	}
	s := newTestServer(t, Options{Addr: "0.0.0.0:0", Token: "s3cret"})
	res, err := http.Get("http://" + s.Addr() + "/snapshot")
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("无令牌应当 401，得到 %d", res.StatusCode)
	}
	req, _ := http.NewRequest(http.MethodGet, "http://"+s.Addr()+"/snapshot", nil)
	req.Header.Set("Authorization", "Bearer s3cret")
	ok, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = ok.Body.Close()
	if ok.StatusCode != http.StatusOK {
		t.Fatalf("带令牌应当 200，得到 %d", ok.StatusCode)
	}
}

// TestCancelCallsInterrupt POST /cancel 触发「停止本轮」。
func TestCancelCallsInterrupt(t *testing.T) {
	s := newTestServer(t, Options{})
	fired := make(chan struct{}, 1)
	s.SetInterrupt(func() { fired <- struct{}{} })
	if res := post(t, s, "/cancel", `{}`); res.StatusCode != http.StatusOK {
		t.Fatalf("cancel = %d", res.StatusCode)
	}
	select {
	case <-fired:
	case <-time.After(time.Second):
		t.Fatal("停止没有触发")
	}
}

// TestLargeFrameChunked 大帧按块下发，块集能拼回原帧。
func TestLargeFrameChunked(t *testing.T) {
	big := strings.Repeat("界", wire.MaxChunk)
	frame := sseFrame("ev", []byte(`{"x":"`+big+`"}`))
	if frame == nil {
		t.Fatal("切帧失败")
	}
	if !strings.Contains(string(frame), "event: chunk") {
		t.Fatal("大帧应当切块")
	}
	// 逐块解出来拼回。
	var chunks []wire.Chunk
	for _, block := range strings.Split(strings.TrimSpace(string(frame)), "\n\n") {
		for _, line := range strings.Split(block, "\n") {
			if strings.HasPrefix(line, "data: ") {
				var c wire.Chunk
				if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &c); err != nil {
					t.Fatal(err)
				}
				chunks = append(chunks, c)
			}
		}
	}
	body, err := wire.Join(chunks)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(body), `{"x":"`) {
		t.Fatalf("拼回内容不对：%.40s", body)
	}
}

// TestDeltaBatched 连发的增量按窗口拼成一帧：正文不丢、顺序不乱、序号不留空洞。
func TestDeltaBatched(t *testing.T) {
	s := newTestServer(t, Options{})
	sc := sse(t, s)
	if ev, _ := nextEvent(t, sc); ev != "hello" {
		t.Fatalf("第一帧应当是 hello，得到 %q", ev)
	}

	ctx := context.Background()
	var want strings.Builder
	for i := 0; i < 20; i++ {
		txt := string(rune('a' + i))
		want.WriteString(txt)
		if err := s.Emit(ctx, port.DeltaEvent{MessageID: "m1", Delta: port.Delta{Text: txt}}); err != nil {
			t.Fatal(err)
		}
	}
	// 收尾事件是顺序边界：它到达时攒着的增量必须先发出去。
	if err := s.Emit(ctx, port.CommittedEvent{Message: conversation.Message{
		ID: "m1", Role: conversation.RoleAssistant,
		Content: []conversation.Part{{Kind: conversation.PartText, Text: want.String()}},
	}}); err != nil {
		t.Fatal(err)
	}

	_, data := nextEvent(t, sc)
	var env wire.Envelope
	if err := json.Unmarshal([]byte(data), &env); err != nil {
		t.Fatal(err)
	}
	if env.Type != wire.TypeDelta {
		t.Fatalf("第一条应当是增量，得到 %s", env.Type)
	}
	var first wire.Delta
	if err := json.Unmarshal(env.Payload, &first); err != nil {
		t.Fatal(err)
	}
	if first.Text != "a" {
		t.Fatalf("空转后的首帧应当只有第一个字节，得到 %q", first.Text)
	}

	// 其余 19 段攒成一帧：这正是合批要的效果（本来会是 19 帧）。
	_, data = nextEvent(t, sc)
	if err := json.Unmarshal([]byte(data), &env); err != nil {
		t.Fatal(err)
	}
	var rest wire.Delta
	if err := json.Unmarshal(env.Payload, &rest); err != nil {
		t.Fatal(err)
	}
	if got := first.Text + rest.Text; got != want.String() {
		t.Fatalf("合批后正文 = %q，应为 %q", got, want.String())
	}

	_, data = nextEvent(t, sc)
	if err := json.Unmarshal([]byte(data), &env); err != nil {
		t.Fatal(err)
	}
	if env.Type != wire.TypeCommitted {
		t.Fatalf("第三条应当是提交，得到 %s", env.Type)
	}
	if env.Seq != 3 {
		t.Fatalf("合批后序号应当连续（提交是 3），得到 %d", env.Seq)
	}
}

// TestDeltaFirstFrameImmediate 空转后的第一个增量不等窗口：久无输出再开口，不该先慢 40ms。
func TestDeltaFirstFrameImmediate(t *testing.T) {
	s := newTestServer(t, Options{})
	sc := sse(t, s)
	if ev, _ := nextEvent(t, sc); ev != "hello" {
		t.Fatalf("第一帧应当是 hello，得到 %q", ev)
	}
	start := time.Now()
	if err := s.Emit(context.Background(), port.DeltaEvent{MessageID: "m1", Delta: port.Delta{Text: "首"}}); err != nil {
		t.Fatal(err)
	}
	if _, data := nextEvent(t, sc); !strings.Contains(data, "首") {
		t.Fatalf("首帧 = %s", data)
	}
	if d := time.Since(start); d >= batchWindow {
		t.Fatalf("首帧等了 %v，超过一个合批窗口", d)
	}
}

// TestControlCommandsJumpQueue 退出与切换走优先队列：内核忙、普通队列排满时仍然收得下。
func TestControlCommandsJumpQueue(t *testing.T) {
	s := newTestServer(t, Options{})
	for i := 0; i < inputQueue; i++ {
		if res := post(t, s, "/input", `{"text":"排队"}`); res.StatusCode != http.StatusOK {
			t.Fatalf("第 %d 条输入应当还在队列里，得到 %d", i, res.StatusCode)
		}
	}
	if res := post(t, s, "/command", `{"text":"/quit"}`); res.StatusCode != http.StatusOK {
		t.Fatalf("退出命令不该吃 503，得到 %d", res.StatusCode)
	}
	in, err := s.Next(context.Background())
	if err != nil || in.Command == nil || in.Command.Name != "quit" {
		t.Fatalf("优先队列没有先出 /quit：%+v err = %v", in, err)
	}
}

type stubTree struct {
	port.TreeView
	graph port.TreeGraph
	ok    bool
	text  map[conversation.MessageID]string
	edit  bool
	edits int
}

func (s stubTree) Graph() (port.TreeGraph, bool) { return s.graph, s.ok }
func (s stubTree) NodeText(id conversation.MessageID) (string, bool) {
	t, ok := s.text[id]
	return t, ok
}
func (s stubTree) TreeEditState() (bool, int) { return s.edit, s.edits }

type stubSessions []port.SessionSummary

func (s stubSessions) List() []port.SessionSummary { return s }

// TestTreeSessionsAndNodeEndpoints 树、会话列表与节点正文三个只读端点返回装配注入的数据。
func TestTreeSessionsAndNodeEndpoints(t *testing.T) {
	tree := stubTree{
		graph: port.TreeGraph{
			Revision: 7, Anchor: "m2", Total: 2,
			Nodes: []port.GraphNode{
				{ID: "m1", Role: "root"},
				{ID: "m2", Parent: "m1", Role: "assistant", Snippet: "结果"},
			},
		},
		ok: true, text: map[conversation.MessageID]string{"m2": "完整正文"}, edit: true, edits: 2,
	}
	s := newTestServer(t, Options{
		Token: "tok",
		Tree:  tree,
		Sessions: stubSessions{
			{ID: "s1", Title: "会话一", Messages: 3, Current: true},
		},
		Status: func() uiapi.Status {
			return uiapi.Status{Model: "m", Level: "B", Facts: port.SessionFacts{Title: "会话一", CtxTokens: 12, CtxMax: 100}}
		},
	})
	tok := "tok"
	get := func(path string) *http.Response {
		t.Helper()
		sep := "?"
		if strings.Contains(path, "?") {
			sep = "&"
		}
		res, err := http.Get("http://" + s.Addr() + path + sep + "token=" + tok)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	if res := httpGet(s, "/tree"); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("缺令牌应当 401，得到 %d", res.StatusCode)
	}
	res := get("/tree")
	var tv treeView
	if err := json.NewDecoder(res.Body).Decode(&tv); err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK || tv.Total != 2 || tv.Revision != 7 || len(tv.Nodes) != 2 || !tv.Edit.Active || tv.Edit.Edits != 2 {
		t.Fatalf("tree = %+v status=%d", tv, res.StatusCode)
	}
	res = get("/sessions")
	var sv sessionsView
	if err := json.NewDecoder(res.Body).Decode(&sv); err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if len(sv.Sessions) != 1 || sv.Sessions[0].Title != "会话一" || !sv.Sessions[0].Current {
		t.Fatalf("sessions = %+v", sv)
	}
	res = get("/node?id=m2")
	var nv map[string]string
	if err := json.NewDecoder(res.Body).Decode(&nv); err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if nv["text"] != "完整正文" {
		t.Fatalf("node = %+v", nv)
	}
	res = httpGet(s, "/snapshot?token="+tok)
	var snap snapshot
	if err := json.NewDecoder(res.Body).Decode(&snap); err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if snap.Status == nil || snap.Status.Model != "m" || snap.Status.CtxTokens != 12 {
		t.Fatalf("snapshot status = %+v", snap.Status)
	}
}

// httpGet 用默认客户端发 GET（测试辅助）。
func httpGet(s *Server, path string) *http.Response {
	res, err := http.Get("http://" + s.Addr() + path)
	if err != nil {
		panic(err)
	}
	return res
}

// TestClearResetsRecent 清屏事件之后快照的最近节点也应清空；切换会话后回放不能混入旧会话。
func TestClearResetsRecent(t *testing.T) {
	s := newTestServer(t, Options{})
	if err := s.Emit(context.Background(), port.HistoryEvent{Message: conversation.Message{ID: "m1", Role: "user"}}); err != nil {
		t.Fatal(err)
	}
	if len(s.snap().Recent) == 0 {
		t.Fatal("历史回放后 recent 不应为空")
	}
	if err := s.Emit(context.Background(), port.ClearEvent{}); err != nil {
		t.Fatal(err)
	}
	if got := s.snap().Recent; len(got) != 0 {
		t.Fatalf("清屏后 recent = %+v", got)
	}
}
