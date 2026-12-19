package httplink

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
	"github.com/Tonyjh07/Aquarius/internal/port/wire"
)

// fakeBackend 测试用后端：记录每次调用并返回固定投影。
type fakeBackend struct {
	mu           sync.Mutex
	sessions     []SessionInfo
	available    bool
	snap         SnapshotData
	tree         TreeData
	nodes        map[conversation.MessageID]string
	page         MessagePage
	logText      string
	logErr       error
	submitErr    error
	snapshotErr  error
	cancelResult bool

	submits     []submitCall
	cancels     []cancelCall
	creates     []ClientRef
	renames     []renameCall
	deletes     []deleteCall
	notes       []noteCall
	delExist    map[string]bool
	nextCreated int
}

type submitCall struct {
	Session conversation.ID
	Input   port.UserInput
	Client  ClientRef
}

type cancelCall struct {
	Session conversation.ID
	Client  ClientRef
}

type renameCall struct {
	Session conversation.ID
	Title   string
	Client  ClientRef
}

type deleteCall struct {
	Session conversation.ID
	Client  ClientRef
}

type noteCall struct {
	Session conversation.ID
	Tool    string
	Allow   bool
	Client  ClientRef
}

func (b *fakeBackend) Snapshot(ctx context.Context, session conversation.ID) (SnapshotData, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.snapshotErr != nil {
		return SnapshotData{}, b.snapshotErr
	}
	out := b.snap
	if session != "" {
		out.Session = session
	}
	return out, nil
}

func (b *fakeBackend) Sessions(ctx context.Context) ([]SessionInfo, bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]SessionInfo(nil), b.sessions...), b.available, nil
}

func (b *fakeBackend) Tree(ctx context.Context, session conversation.ID) (TreeData, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.tree, nil
}

func (b *fakeBackend) Node(ctx context.Context, session conversation.ID, id conversation.MessageID) (string, bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	t, ok := b.nodes[id]
	return t, ok, nil
}

func (b *fakeBackend) Messages(ctx context.Context, session conversation.ID, before conversation.MessageID, limit int) (MessagePage, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.page, nil
}

func (b *fakeBackend) Submit(ctx context.Context, session conversation.ID, in port.UserInput, client ClientRef) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.submitErr != nil {
		return b.submitErr
	}
	b.submits = append(b.submits, submitCall{Session: session, Input: in, Client: client})
	return nil
}

func (b *fakeBackend) Cancel(ctx context.Context, session conversation.ID, client ClientRef) (bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.cancels = append(b.cancels, cancelCall{Session: session, Client: client})
	return b.cancelResult, nil
}

func (b *fakeBackend) Create(ctx context.Context, title string, client ClientRef) (conversation.ID, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.nextCreated++
	b.creates = append(b.creates, client)
	return conversation.ID("new" + string(rune('0'+b.nextCreated))), nil
}

func (b *fakeBackend) Rename(ctx context.Context, session conversation.ID, title string, client ClientRef) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.renames = append(b.renames, renameCall{Session: session, Title: title, Client: client})
	for i := range b.sessions {
		if b.sessions[i].ID == session {
			b.sessions[i].Title = title
		}
	}
	return nil
}

func (b *fakeBackend) Delete(ctx context.Context, session conversation.ID, client ClientRef) (DeleteResult, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.deletes = append(b.deletes, deleteCall{Session: session, Client: client})
	if b.delExist == nil {
		b.delExist = map[string]bool{}
	}
	if b.delExist[string(session)] {
		return DeleteResult{Gone: true}, nil
	}
	b.delExist[string(session)] = true
	return DeleteResult{Deleted: true}, nil
}

func (b *fakeBackend) NoteConfirm(ctx context.Context, session conversation.ID, tool string, allow bool, client ClientRef) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.notes = append(b.notes, noteCall{Session: session, Tool: tool, Allow: allow, Client: client})
	return nil
}

func (b *fakeBackend) LogTail(lines int) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.logErr != nil {
		return "", b.logErr
	}
	return b.logText, nil
}

func newTestServer(t *testing.T, opts Options) *Server {
	t.Helper()
	opts.Addr = "127.0.0.1:0"
	if opts.UI == nil {
		mux := http.NewServeMux()
		mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte("<!doctype html><title>t</title>"))
		})
		mux.HandleFunc("GET /assets/", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("/* asset */"))
		})
		opts.UI = mux
	}
	if opts.Backend == nil {
		opts.Backend = &fakeBackend{snap: SnapshotData{Session: "s1"}}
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

func httpGet(s *Server, path string) *http.Response {
	res, err := http.Get("http://" + s.Addr() + path)
	if err != nil {
		panic(err)
	}
	return res
}

type sseEvent struct {
	name string
	data string
}

type sseStream struct {
	events chan sseEvent
	cancel context.CancelFunc
}

func openSSE(t *testing.T, s *Server, query string) *sseStream {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	url := "http://" + s.Addr() + "/events"
	if query != "" {
		url += "?" + query
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = res.Body.Close() })
	st := &sseStream{events: make(chan sseEvent, 64), cancel: cancel}
	go func() {
		defer close(st.events)
		sc := bufio.NewScanner(res.Body)
		sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
		name, data := "", ""
		for sc.Scan() {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "event: "):
				name = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				data = strings.TrimPrefix(line, "data: ")
			case line == "":
				if data != "" {
					st.events <- sseEvent{name: name, data: data}
				}
				name, data = "", ""
			}
		}
	}()
	return st
}

func (st *sseStream) next(t *testing.T) (string, string) {
	t.Helper()
	select {
	case e, ok := <-st.events:
		if !ok {
			t.Fatal("下行流已关闭")
		}
		return e.name, e.data
	case <-time.After(3 * time.Second):
		t.Fatal("等下行事件超时")
		return "", ""
	}
}

// nextEnvelope 跳到下一条 ev 帧并解出信封。
func (st *sseStream) nextEnvelope(t *testing.T) wire.Envelope {
	t.Helper()
	for {
		name, data := st.next(t)
		if name != "ev" {
			continue
		}
		var env wire.Envelope
		if err := json.Unmarshal([]byte(data), &env); err != nil {
			t.Fatalf("解信封: %v (%s)", err, data)
		}
		return env
	}
}

// TestInputAndCommandQueue 上行文本与命令投给目标会话，解析走共用切分。
func TestInputAndCommandQueue(t *testing.T) {
	be := &fakeBackend{snap: SnapshotData{Session: "s1"}}
	s := newTestServer(t, Options{Backend: be})
	if res := post(t, s, "/input", `{"text":"你好","session":"s1","client_id":"d1","name":"笔电"}`); res.StatusCode != http.StatusOK {
		t.Fatalf("input = %d", res.StatusCode)
	}
	if res := post(t, s, "/command", `{"text":"/mode b","session":"s2","client_id":"d1"}`); res.StatusCode != http.StatusOK {
		t.Fatalf("command = %d", res.StatusCode)
	}
	if res := post(t, s, "/input", `{"text":"  ","session":"s1"}`); res.StatusCode != http.StatusBadRequest {
		t.Fatalf("空文本应当 400，得到 %d", res.StatusCode)
	}
	if res := post(t, s, "/input", `{"text":"没有会话"}`); res.StatusCode != http.StatusBadRequest {
		t.Fatalf("缺 session 应当 400，得到 %d", res.StatusCode)
	}
	if res := post(t, s, "/input", `{"text":"忙","session":"s1"}`); res.StatusCode != http.StatusOK {
		t.Fatal("s1 输入失败")
	}
	if len(be.submits) != 3 {
		t.Fatalf("投递次数 = %d", len(be.submits))
	}
	if be.submits[0].Session != "s1" || be.submits[0].Input.Text != "你好" || be.submits[0].Input.Command != nil {
		t.Fatalf("第一条 = %+v", be.submits[0])
	}
	if be.submits[0].Client.ID != "d1" || be.submits[0].Client.Name != "笔电" {
		t.Fatalf("身份 = %+v", be.submits[0].Client)
	}
	c := be.submits[1]
	if c.Session != "s2" || c.Input.Command == nil || c.Input.Command.Name != "mode" {
		t.Fatalf("命令 = %+v", c)
	}
	be.submitErr = ErrSessionBusy
	if res := post(t, s, "/input", `{"text":"挤","session":"s2"}`); res.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("队列忙应当 503，得到 %d", res.StatusCode)
	}
	be.submitErr = ErrSessionNotFound
	if res := post(t, s, "/input", `{"text":"没了","session":"s9"}`); res.StatusCode != http.StatusNotFound {
		t.Fatalf("会话不存在应当 404，得到 %d", res.StatusCode)
	}
	if len(be.submits) != 3 {
		t.Fatalf("被拒的请求不该进 backend: %d", len(be.submits))
	}
}

// TestConfirmFirstAnswerWins 确认全局广播，先答者生效，后到者 409 带赢家，归属落审计钩子。
func TestConfirmFirstAnswerWins(t *testing.T) {
	be := &fakeBackend{snap: SnapshotData{Session: "s1"}}
	s := newTestServer(t, Options{Backend: be})
	a := openSSE(t, s, "session=s1&client_id=d1&name=笔电")
	b := openSSE(t, s, "session=s2&client_id=d2&name=手机")
	_, h := a.next(t)
	if !strings.Contains(h, `"device_id":"d1"`) {
		t.Fatalf("hello = %s", h)
	}
	b.next(t)

	type result struct {
		ans port.ConfirmAnswer
		err error
	}
	got := make(chan result, 1)
	go func() {
		ctx := port.WithSessionID(context.Background(), "s1")
		ans, err := s.Confirm(ctx, port.ConfirmRequest{Tool: "file_write", Prompt: "写文件？", CanPersist: true})
		got <- result{ans, err}
	}()

	// 两台都该收到确认请求（确认是全局事件，不限订阅会话）。
	var req wire.ConfirmRequest
	for i, st := range []*sseStream{a, b} {
		env := st.nextEnvelope(t)
		if env.Type != wire.TypeConfirmAsk {
			t.Fatalf("端 %d 首帧 type = %s", i, env.Type)
		}
		if env.Session != "s1" {
			t.Fatalf("端 %d 确认会话 = %q", i, env.Session)
		}
		if err := json.Unmarshal(env.Payload, &req); err != nil {
			t.Fatal(err)
		}
		if req.RequestID == "" || req.Tool != "file_write" {
			t.Fatalf("确认请求 = %+v", req)
		}
	}

	// d1 先答：允许。
	if res := post(t, s, "/confirm", `{"request_id":"`+req.RequestID+`","allow":true,"session":"s1","client_id":"d1","name":"笔电"}`); res.StatusCode != http.StatusOK {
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
	// 裁决广播带赢家归属。
	for i, st := range []*sseStream{a, b} {
		env := nextEnvelopeType(t, st, wire.TypeConfirmDone)
		var res wire.ConfirmResolved
		if err := json.Unmarshal(env.Payload, &res); err != nil {
			t.Fatal(err)
		}
		if res.ByID != "d1" || res.By != "笔电" || !res.Allow || res.Session != "s1" {
			t.Fatalf("端 %d 裁决 = %+v", i, res)
		}
	}
	// 晚到者 409，带赢家说明。
	res := post(t, s, "/confirm", `{"request_id":"`+req.RequestID+`","allow":false,"client_id":"d2","name":"手机"}`)
	if res.StatusCode != http.StatusConflict {
		t.Fatalf("重复确认应当 409，得到 %d", res.StatusCode)
	}
	var conflict struct {
		Error string `json:"error"`
		By    string `json:"by"`
		ByID  string `json:"by_id"`
		Allow bool   `json:"allow"`
	}
	if err := json.NewDecoder(res.Body).Decode(&conflict); err != nil {
		t.Fatal(err)
	}
	if conflict.ByID != "d1" || conflict.By != "笔电" || !conflict.Allow {
		t.Fatalf("409 载荷 = %+v", conflict)
	}
	if len(be.notes) != 1 || be.notes[0].Tool != "file_write" || !be.notes[0].Allow || be.notes[0].Session != "s1" || be.notes[0].Client.ID != "d1" {
		t.Fatalf("NoteConfirm = %+v", be.notes)
	}
}

func nextEnvelopeType(t *testing.T, st *sseStream, want string) wire.Envelope {
	t.Helper()
	for i := 0; i < 20; i++ {
		env := st.nextEnvelope(t)
		if env.Type == want {
			return env
		}
	}
	t.Fatalf("没有等到 %s 事件", want)
	return wire.Envelope{}
}

// TestPendingConfirmReplayedOnConnect 挂起中的确认随握手补发：新连上的设备也答得了。
func TestPendingConfirmReplayedOnConnect(t *testing.T) {
	s := newTestServer(t, Options{})
	go func() {
		_, _ = s.Confirm(port.WithSessionID(context.Background(), "s1"), port.ConfirmRequest{Prompt: "读文件？"})
	}()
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
	st := openSSE(t, s, "session=s1&client_id=d9")
	if ev, _ := st.next(t); ev != "hello" {
		t.Fatalf("hello = %q", ev)
	}
	ev, data := st.next(t)
	if ev != "ev" || !strings.Contains(data, wire.TypeConfirmAsk) {
		t.Fatalf("补发 = %q %s", ev, data)
	}
}

// TestSnapshotRecentAndSession 快照带最近节点、缓存合并与在线客户端列表。
func TestSnapshotRecentAndSession(t *testing.T) {
	be := &fakeBackend{snap: SnapshotData{
		Session:      "s1",
		Messages:     []wire.Message{{ID: "m0", Role: "user", Parts: []wire.Part{{Kind: "text", Text: "旧"}}}},
		Participants: []ParticipantInfo{{DeviceID: "d1", Name: "笔电"}},
	}}
	s := newTestServer(t, Options{Backend: be})
	st := openSSE(t, s, "session=s1&client_id=d2&name=网页端&platform=web")
	st.next(t)
	_ = s.Emit(context.Background(), port.CommittedEvent{Session: "s1", Message: conversation.Message{
		ID: "m1", Role: conversation.RoleUser, Content: []conversation.Part{{Kind: conversation.PartText, Text: "hi"}},
	}})
	res := httpGet(s, "/snapshot?session=s1")
	defer res.Body.Close()
	var snap Snapshot
	if err := json.NewDecoder(res.Body).Decode(&snap); err != nil {
		t.Fatal(err)
	}
	if snap.Session != "s1" || snap.Version != wire.Version || len(snap.Recent) != 2 {
		t.Fatalf("快照 = %+v", snap)
	}
	if snap.Recent[1].ID != "m1" || len(snap.Recent[1].Parts) != 1 || snap.Recent[1].Parts[0].Text != "hi" {
		t.Fatalf("缓存节点 = %+v", snap.Recent[1])
	}
	if len(snap.Clients) != 1 || snap.Clients[0].ClientID != "d2" || snap.Clients[0].Name != "网页端" || snap.Clients[0].Session != "s1" {
		t.Fatalf("clients = %+v", snap.Clients)
	}
	if len(snap.Participants) != 1 || snap.Participants[0].DeviceID != "d1" {
		t.Fatalf("participants = %+v", snap.Participants)
	}
}

// TestMultiSubscriberIsolation 两个客户端各看一个会话：增量、提交、清屏不串流，全局事件都收到。
func TestMultiSubscriberIsolation(t *testing.T) {
	s := newTestServer(t, Options{})
	a := openSSE(t, s, "session=s1&client_id=d1&name=A")
	b := openSSE(t, s, "session=s2&client_id=d2&name=B")
	a.next(t)
	b.next(t)

	ctx := context.Background()
	if err := s.Emit(ctx, port.DeltaEvent{Session: "s1", MessageID: "m1", Delta: port.Delta{Text: "只给一"}}); err != nil {
		t.Fatal(err)
	}
	env := a.nextEnvelope(t)
	if env.Session != "s1" || env.Type != wire.TypeDelta {
		t.Fatalf("A 事件 = %+v", env)
	}
	// B 不该收到 s1 的增量：推一条全局通知当栅栏，B 收到的第一条必须是它。
	_ = s.Emit(ctx, port.NoticeEvent{Text: "全局"})
	envB := b.nextEnvelope(t)
	if envB.Type != wire.TypeNotice {
		t.Fatalf("B 串流收到了 %s（session=%s）", envB.Type, envB.Session)
	}
	envA := a.nextEnvelope(t)
	if envA.Type != wire.TypeNotice {
		t.Fatalf("A 栅栏 = %s", envA.Type)
	}

	// 历史回放与提交只进对应会话缓存。
	_ = s.Emit(ctx, port.HistoryEvent{Session: "s2", Message: conversation.Message{ID: "h2", Role: conversation.RoleUser}})
	_ = s.Emit(ctx, port.CommittedEvent{Session: "s1", Message: conversation.Message{
		ID: "c1", Role: conversation.RoleAssistant,
		Content: []conversation.Part{{Kind: conversation.PartText, Text: "好"}},
	}})
	// A：s1 增量被合批后可能再补一帧，提交一定到；B：只收到 s2 历史。
	envA = a.nextEnvelope(t)
	for envA.Type != wire.TypeCommitted {
		envA = a.nextEnvelope(t)
	}
	envB = b.nextEnvelope(t)
	if envB.Type != wire.TypeHistory || envB.Session != "s2" {
		t.Fatalf("B 历史 = %+v", envB)
	}
	// 快照各自独立。
	snapB := getSnap(t, s, "s2")
	if len(snapB.Recent) != 1 || snapB.Recent[0].ID != "h2" {
		t.Fatalf("s2 快照 = %+v", snapB.Recent)
	}
	snapA := getSnap(t, s, "s1")
	if len(snapA.Recent) != 1 || snapA.Recent[0].ID != "c1" {
		t.Fatalf("s1 快照 = %+v", snapA.Recent)
	}
}

func getSnap(t *testing.T, s *Server, session string) Snapshot {
	t.Helper()
	res := httpGet(s, "/snapshot?session="+session)
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("/snapshot = %d", res.StatusCode)
	}
	var snap Snapshot
	if err := json.NewDecoder(res.Body).Decode(&snap); err != nil {
		t.Fatal(err)
	}
	return snap
}

// TestViewSwitch 客户端切订阅后只收到新会话事件，快照 clients 反映新订阅。
func TestViewSwitch(t *testing.T) {
	s := newTestServer(t, Options{})
	st := openSSE(t, s, "session=s1&client_id=d1&name=A")
	_, hello := st.next(t)
	var h wire.Hello
	if err := json.Unmarshal([]byte(hello), &h); err != nil {
		t.Fatal(err)
	}
	if h.ClientID == "" || h.DeviceID != "d1" || h.Session != "s1" {
		t.Fatalf("hello = %+v", h)
	}
	res := post(t, s, "/view", `{"connection_id":"`+h.ClientID+`","session":"s2","client_id":"d1"}`)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("/view = %d", res.StatusCode)
	}
	if res := post(t, s, "/view", `{"connection_id":"nope","session":"s2"}`); res.StatusCode != http.StatusNotFound {
		t.Fatalf("未知连接 /view = %d", res.StatusCode)
	}
	// 订到 s2 后 s1 的事件收不到，s2 的收得到。
	_ = s.Emit(context.Background(), port.CommittedEvent{Session: "s1", Message: conversation.Message{ID: "x1", Role: conversation.RoleUser}})
	_ = s.Emit(context.Background(), port.CommittedEvent{Session: "s2", Message: conversation.Message{ID: "x2", Role: conversation.RoleUser}})
	env := st.nextEnvelope(t)
	if env.Session != "s2" {
		t.Fatalf("切换后收到 %s", env.Session)
	}
	if snap := getSnap(t, s, "s2"); len(snap.Clients) != 1 || snap.Clients[0].Session != "s2" {
		t.Fatalf("clients = %+v", snap.Clients)
	}
}

// TestSessionManagement 新建、改名、删除：广播与幂等。
func TestSessionManagement(t *testing.T) {
	be := &fakeBackend{
		available: true,
		sessions: []SessionInfo{
			{ID: "s1", Title: "会话一", Messages: 2, Participants: []ParticipantInfo{{DeviceID: "d1", Name: "笔电"}}},
			{ID: "s2", Title: "会话二", Messages: 1},
		},
		snap: SnapshotData{Session: "s1"},
	}
	s := newTestServer(t, Options{Backend: be})
	st := openSSE(t, s, "session=s1&client_id=d1&name=笔电")
	_, hello := st.next(t)
	var h wire.Hello
	_ = json.Unmarshal([]byte(hello), &h)

	res := post(t, s, "/sessions/new", `{"title":"新会话","client_id":"d1","name":"笔电"}`)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("/sessions/new = %d", res.StatusCode)
	}
	var created struct {
		OK      bool   `json:"ok"`
		Session string `json:"session"`
	}
	if err := json.NewDecoder(res.Body).Decode(&created); err != nil || !created.OK || created.Session != "new1" {
		t.Fatalf("新建 = %+v err=%v", created, err)
	}
	env := nextEnvelopeType(t, st, wire.TypeSessions)
	var sv SessionsView
	if err := json.Unmarshal(env.Payload, &sv); err != nil {
		t.Fatal(err)
	}
	if !sv.Available || len(sv.Sessions) != 2 || len(sv.Sessions[0].Participants) != 1 {
		t.Fatalf("sessions 推送 = %+v", sv)
	}
	// /sessions 的 Current 取请求者的订阅参数，不是全局焦点。
	res = httpGet(s, "/sessions?session=s2")
	var got SessionsView
	if err := json.NewDecoder(res.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if got.Current != "s2" || got.Sessions[0].Current || !got.Sessions[1].Current {
		t.Fatalf("sessions current = %+v", got)
	}

	if res := post(t, s, "/sessions/rename", `{"session":"s1","title":"改名","client_id":"d1"}`); res.StatusCode != http.StatusOK {
		t.Fatalf("rename = %d", res.StatusCode)
	}
	if res := post(t, s, "/sessions/rename", `{"session":"s1","title":"  "}`); res.StatusCode != http.StatusBadRequest {
		t.Fatalf("空标题应当 400，得到 %d", res.StatusCode)
	}
	if len(be.renames) != 1 || be.renames[0].Title != "改名" || be.renames[0].Session != "s1" {
		t.Fatalf("renames = %+v", be.renames)
	}
	nextEnvelopeType(t, st, wire.TypeSessions)

	// 首次删除：deleted=true，广播 session.deleted 与会话列表。
	res = post(t, s, "/sessions/delete", `{"session":"s1","client_id":"d1"}`)
	var dr DeleteResult
	if res.StatusCode != http.StatusOK {
		t.Fatalf("delete = %d", res.StatusCode)
	}
	if err := json.NewDecoder(res.Body).Decode(&dr); err != nil || !dr.Deleted || dr.Gone {
		t.Fatalf("首次删除 = %+v err=%v", dr, err)
	}
	env = nextEnvelopeType(t, st, wire.TypeSessionGone)
	var sd wire.SessionDeleted
	if err := json.Unmarshal(env.Payload, &sd); err != nil || sd.Session != "s1" {
		t.Fatalf("session.deleted = %+v env=%+v", sd, env)
	}
	nextEnvelopeType(t, st, wire.TypeSessions)

	// 第二次删除（别端已删）：幂等返回 gone，不再广播删除。
	res = post(t, s, "/sessions/delete", `{"session":"s1","client_id":"d2"}`)
	dr = DeleteResult{}
	if err := json.NewDecoder(res.Body).Decode(&dr); err != nil || dr.Deleted || !dr.Gone {
		t.Fatalf("重复删除 = %+v err=%v", dr, err)
	}
	if res := post(t, s, "/sessions/delete", `{}`); res.StatusCode != http.StatusBadRequest {
		t.Fatalf("缺 session 应当 400，得到 %d", res.StatusCode)
	}
	_ = h
}

// TestCancelPerSessionAndLegacy 带 session 走 Backend.Cancel；不带 session 兼容旧中断回调。
func TestCancelPerSessionAndLegacy(t *testing.T) {
	be := &fakeBackend{snap: SnapshotData{Session: "s1"}}
	be.cancelResult = true
	s := newTestServer(t, Options{Backend: be})
	res := post(t, s, "/cancel", `{"session":"s1","client_id":"d1","name":"笔电"}`)
	var body map[string]bool
	_ = json.NewDecoder(res.Body).Decode(&body)
	if res.StatusCode != http.StatusOK || !body["ok"] {
		t.Fatalf("cancel = %d %+v", res.StatusCode, body)
	}
	if len(be.cancels) != 1 || be.cancels[0].Session != "s1" || be.cancels[0].Client.ID != "d1" {
		t.Fatalf("cancels = %+v", be.cancels)
	}
	fired := make(chan struct{}, 1)
	s.SetInterrupt(func() { fired <- struct{}{} })
	if res := post(t, s, "/cancel", `{}`); res.StatusCode != http.StatusOK {
		t.Fatalf("legacy cancel = %d", res.StatusCode)
	}
	select {
	case <-fired:
	case <-time.After(time.Second):
		t.Fatal("旧中断没有触发")
	}
}

// TestLoopbackTokenPolicy 非回环缺令牌默认拒绝启动；AllowNoToken 可显式放行；配了令牌一律 401。
func TestLoopbackTokenPolicy(t *testing.T) {
	be := &fakeBackend{snap: SnapshotData{Session: "s1"}}
	if _, err := New(Options{Addr: "0.0.0.0:0", UI: http.NotFoundHandler(), Backend: be}); err == nil {
		t.Fatal("非回环且无令牌应当拒绝启动")
	}
	// AllowNoToken：正常监听且不验令牌。
	noTok := newTestServer(t, Options{Addr: "0.0.0.0:0", AllowNoToken: true, Backend: be})
	res := httpGet(noTok, "/snapshot")
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("AllowNoToken 应当放行，得到 %d", res.StatusCode)
	}
	// 传了令牌时即使 AllowNoToken 也校验。
	both := newTestServer(t, Options{Addr: "0.0.0.0:0", AllowNoToken: true, Token: "s3cret", Backend: be})
	res = httpGet(both, "/snapshot")
	_ = res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("配了令牌后无凭证应当 401，得到 %d", res.StatusCode)
	}
	s := newTestServer(t, Options{Addr: "0.0.0.0:0", Token: "s3cret", Backend: be})
	res = httpGet(s, "/snapshot")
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

// TestUIHandlerMountAndAuth UI 处理器注入连接层：页面受令牌保护，/assets/ 公开，缺处理器或后端快速失败。
func TestUIHandlerMountAndAuth(t *testing.T) {
	if _, err := New(Options{Addr: "127.0.0.1:0"}); err == nil {
		t.Fatal("missing UI handler should be rejected")
	}
	if _, err := New(Options{Addr: "127.0.0.1:0", UI: http.NotFoundHandler()}); err == nil {
		t.Fatal("missing backend should be rejected")
	}
	s := newTestServer(t, Options{Token: "s3cret"})

	res, err := http.Get("http://" + s.Addr() + "/")
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("GET / without token = %d, want 401", res.StatusCode)
	}
	req, _ := http.NewRequest(http.MethodGet, "http://"+s.Addr()+"/", nil)
	req.Header.Set("Authorization", "Bearer s3cret")
	ok, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = ok.Body.Close()
	if ok.StatusCode != http.StatusOK || !strings.HasPrefix(ok.Header.Get("Content-Type"), "text/html") {
		t.Fatalf("GET / with token = %d %q", ok.StatusCode, ok.Header.Get("Content-Type"))
	}
	asset, err := http.Get("http://" + s.Addr() + "/assets/echarts.min.js")
	if err != nil {
		t.Fatal(err)
	}
	_ = asset.Body.Close()
	if asset.StatusCode != http.StatusOK {
		t.Fatalf("GET /assets/... without token = %d, want 200", asset.StatusCode)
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
	st := openSSE(t, s, "session=s1")
	if ev, _ := st.next(t); ev != "hello" {
		t.Fatalf("第一帧应当是 hello，得到 %q", ev)
	}

	ctx := context.Background()
	var want strings.Builder
	for i := 0; i < 20; i++ {
		txt := string(rune('a' + i))
		want.WriteString(txt)
		if err := s.Emit(ctx, port.DeltaEvent{Session: "s1", MessageID: "m1", Delta: port.Delta{Text: txt}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Emit(ctx, port.CommittedEvent{Session: "s1", Message: conversation.Message{
		ID: "m1", Role: conversation.RoleAssistant,
		Content: []conversation.Part{{Kind: conversation.PartText, Text: want.String()}},
	}}); err != nil {
		t.Fatal(err)
	}

	_, data := st.next(t)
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

	_, data = st.next(t)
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

	_, data = st.next(t)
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

// TestDeltaFirstFrameImmediate 空转后的第一个增量不等窗口。
func TestDeltaFirstFrameImmediate(t *testing.T) {
	s := newTestServer(t, Options{})
	st := openSSE(t, s, "session=s1")
	st.next(t)
	start := time.Now()
	if err := s.Emit(context.Background(), port.DeltaEvent{Session: "s1", MessageID: "m1", Delta: port.Delta{Text: "首"}}); err != nil {
		t.Fatal(err)
	}
	if _, data := st.next(t); !strings.Contains(data, "首") {
		t.Fatalf("首帧 = %s", data)
	}
	if d := time.Since(start); d >= batchWindow {
		t.Fatalf("首帧等了 %v，超过一个合批窗口", d)
	}
}

// TestTreeSessionsAndNodeMessagesEndpoints 树、会话列表、节点、消息分页与快照投影。
func TestTreeSessionsAndNodeMessagesEndpoints(t *testing.T) {
	think := true
	be := &fakeBackend{
		available: true,
		sessions: []SessionInfo{
			{ID: "s1", Title: "会话一", Messages: 3},
		},
		snap: SnapshotData{
			Session: "s1",
			Status:  &StatusView{Model: "m", Level: "B", Title: "会话一", CtxTokens: 12, CtxMax: 100},
			Settings: &SessionSettings{
				Model: "p/m", ModelFrom: "session", Think: &think, ThinkFrom: "default",
				Permission: "strict", PermFrom: "default", PermCeiling: "permissive",
				Unattended: true, UnattFrom: "session", MaxCtxTokens: 1024, MaxCtxFrom: "session",
				Threshold: 0.8, ThresholdFrom: "default", Preset: "work", PresetFrom: "session",
			},
		},
		tree: TreeData{
			GraphOK: true,
			Graph: port.TreeGraph{
				Revision: 7, Anchor: "m2", Total: 2,
				Nodes: []port.GraphNode{
					{ID: "m1", Role: "root"},
					{ID: "m2", Parent: "m1", Role: "assistant", Snippet: "结果"},
				},
			},
			EditActive: true, EditCount: 2,
		},
		nodes:   map[conversation.MessageID]string{"m2": "完整正文"},
		page:    MessagePage{Messages: []wire.Message{{ID: "old1", Role: "user", Parts: []wire.Part{{Kind: "text", Text: "更早"}}}}, Before: "old1", HasMore: true},
		logText: "第一行\n第二行",
	}
	s := newTestServer(t, Options{Token: "tok", Backend: be})
	get := func(path string) *http.Response {
		t.Helper()
		sep := "?"
		if strings.Contains(path, "?") {
			sep = "&"
		}
		res, err := http.Get("http://" + s.Addr() + path + sep + "token=tok")
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	if res := httpGet(s, "/tree?session=s1"); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("缺令牌应当 401，得到 %d", res.StatusCode)
	}
	res := get("/tree?session=s1")
	var tv TreeView
	if err := json.NewDecoder(res.Body).Decode(&tv); err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK || tv.Session != "s1" || tv.Total != 2 || tv.Revision != 7 || len(tv.Nodes) != 2 || !tv.Edit.Active || tv.Edit.Edits != 2 {
		t.Fatalf("tree = %+v status=%d", tv, res.StatusCode)
	}
	res = get("/sessions?session=s1")
	var sv SessionsView
	if err := json.NewDecoder(res.Body).Decode(&sv); err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if !sv.Available || len(sv.Sessions) != 1 || sv.Sessions[0].Title != "会话一" || !sv.Sessions[0].Current || sv.Current != "s1" {
		t.Fatalf("sessions = %+v", sv)
	}
	res = get("/node?session=s1&id=m2")
	var nv map[string]string
	if err := json.NewDecoder(res.Body).Decode(&nv); err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if nv["text"] != "完整正文" || nv["id"] != "m2" {
		t.Fatalf("node = %+v", nv)
	}
	if res := get("/node?session=s1"); res.StatusCode != http.StatusBadRequest {
		t.Fatalf("缺 id 应当 400，得到 %d", res.StatusCode)
	}
	if res := get("/node?session=s1&id=missing"); res.StatusCode != http.StatusNotFound {
		t.Fatalf("不存在的节点应当 404，得到 %d", res.StatusCode)
	}
	res = get("/messages?session=s1&before=m9&limit=5")
	var mv MessagesView
	if err := json.NewDecoder(res.Body).Decode(&mv); err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if len(mv.Messages) != 1 || mv.Messages[0].ID != "old1" || mv.Before != "old1" || !mv.HasMore {
		t.Fatalf("messages = %+v", mv)
	}
	res = get("/snapshot?session=s1")
	var snap Snapshot
	if err := json.NewDecoder(res.Body).Decode(&snap); err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if snap.Status == nil || snap.Status.Model != "m" || snap.Status.CtxTokens != 12 {
		t.Fatalf("snapshot status = %+v", snap.Status)
	}
	if snap.Settings == nil || snap.Settings.Model != "p/m" || snap.Settings.ModelFrom != "session" ||
		snap.Settings.Think == nil || !*snap.Settings.Think || snap.Settings.Permission != "strict" ||
		snap.Settings.PermCeiling != "permissive" || !snap.Settings.Unattended || snap.Settings.Preset != "work" {
		t.Fatalf("snapshot settings = %+v", snap.Settings)
	}
	res = get("/log")
	var lv struct{ Lines string }
	if err := json.NewDecoder(res.Body).Decode(&lv); err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK || lv.Lines != "第一行\n第二行" {
		t.Fatalf("/log = %d %+v", res.StatusCode, lv)
	}
	be.logErr = errors.New("no log")
	res = get("/log")
	_ = res.Body.Close()
	if res.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("未接日志时 /log = %d，期望 503", res.StatusCode)
	}
}

// TestSnapshotReconnectSeq 断线重连拿到的快照 seq 与后续事件序号连续；挂起确认计入快照。
func TestSnapshotReconnectSeq(t *testing.T) {
	s := newTestServer(t, Options{})
	ctx := context.Background()
	_ = s.Emit(ctx, port.NoticeEvent{Text: "一"})
	_ = s.Emit(ctx, port.NoticeEvent{Text: "二"})
	snap := getSnap(t, s, "s1")
	if snap.Seq != 2 {
		t.Fatalf("快照 seq = %d，期望 2", snap.Seq)
	}
	// 重连先收到 hello 的 seq 至少等于快照 seq；随后的事件序号更大。
	st := openSSE(t, s, "session=s1&client_id=d1")
	_, hello := st.next(t)
	var h wire.Hello
	if err := json.Unmarshal([]byte(hello), &h); err != nil {
		t.Fatal(err)
	}
	if h.Seq < snap.Seq {
		t.Fatalf("hello seq = %d < 快照 seq %d", h.Seq, snap.Seq)
	}
	_ = s.Emit(ctx, port.NoticeEvent{Text: "三"})
	env := st.nextEnvelope(t)
	if env.Seq != snap.Seq+1 {
		t.Fatalf("后续事件 seq = %d，期望 %d", env.Seq, snap.Seq+1)
	}
}

// TestClearResetsRecent 清屏事件之后对应会话快照的最近节点也清空，且不影响其他会话。
func TestClearResetsRecent(t *testing.T) {
	s := newTestServer(t, Options{})
	ctx := context.Background()
	_ = s.Emit(ctx, port.HistoryEvent{Session: "s1", Message: conversation.Message{ID: "m1", Role: "user"}})
	_ = s.Emit(ctx, port.HistoryEvent{Session: "s2", Message: conversation.Message{ID: "m2", Role: "user"}})
	if len(getSnap(t, s, "s1").Recent) != 1 {
		t.Fatal("历史回放后 recent 不应为空")
	}
	if err := s.Emit(ctx, port.ClearEvent{Session: "s1"}); err != nil {
		t.Fatal(err)
	}
	if got := getSnap(t, s, "s1").Recent; len(got) != 0 {
		t.Fatalf("清屏后 s1 recent = %+v", got)
	}
	if got := getSnap(t, s, "s2").Recent; len(got) != 1 {
		t.Fatalf("s2 recent 被误清 = %+v", got)
	}
}

// TestDeltaLiveDraftSnapshot 流式增量刷新快照里的草稿，提交后清掉草稿。
func TestDeltaLiveDraftSnapshot(t *testing.T) {
	s := newTestServer(t, Options{})
	ctx := context.Background()
	_ = s.Emit(ctx, port.DeltaEvent{Session: "s1", MessageID: "m1", Delta: port.Delta{Text: "草"}})
	if lv := getSnap(t, s, "s1").Live; lv == nil || lv.MessageID != "m1" || lv.Text != "草" {
		t.Fatalf("live = %+v", lv)
	}
	_ = s.Emit(ctx, port.CommittedEvent{Session: "s1", Message: conversation.Message{
		ID: "m1", Role: conversation.RoleAssistant,
		Content: []conversation.Part{{Kind: conversation.PartText, Text: "草稿"}},
	}})
	if lv := getSnap(t, s, "s1").Live; lv != nil {
		t.Fatalf("提交后 live 应为空，得到 %+v", lv)
	}
}

// TestWakeWakesNext Wake 入队一条唤醒输入，供服务器主循环空转时醒来。
func TestWakeWakesNext(t *testing.T) {
	s := newTestServer(t, Options{})
	s.Wake()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	in, err := s.Next(ctx)
	if err != nil || !in.Wake {
		t.Fatalf("Next = %+v err=%v", in, err)
	}
	// 没有输入时 Next 等 ctx 取消。
	ctx2, cancel2 := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel2()
	if _, err := s.Next(ctx2); err == nil {
		t.Fatal("空队列应当等 ctx 取消")
	}
}
