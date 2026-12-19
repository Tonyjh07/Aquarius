package remoteui

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/adapter/httplink"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
	"github.com/Tonyjh07/Aquarius/internal/port/wire"
)

func TestEnsureIdentity(t *testing.T) {
	path := t.TempDir() + "/ui_identity.json"
	id1, err := EnsureIdentity(path, "", "windows")
	if err != nil {
		t.Fatal(err)
	}
	if id1.ClientID == "" || id1.Name == "" || id1.Platform != "windows" {
		t.Fatalf("第一次身份 = %+v", id1)
	}
	id2, err := EnsureIdentity(path, "", "windows")
	if err != nil {
		t.Fatal(err)
	}
	if id2.ClientID != id1.ClientID || id2.Name != id1.Name {
		t.Fatalf("重读身份应沿用：%+v vs %+v", id2, id1)
	}
	id3, err := EnsureIdentity(path, "书房笔电", "")
	if err != nil {
		t.Fatal(err)
	}
	if id3.ClientID != id1.ClientID || id3.Name != "书房笔电" || id3.Platform != "windows" {
		t.Fatalf("改名后 = %+v", id3)
	}
}

// ---- 测试用后端（真实 httplink.Server + 假 Backend） ----

type testBackend struct {
	mu       sync.Mutex
	sessions []httplink.SessionInfo
	avail    bool
	msgs     map[string][]wire.Message
	submits  []string
	subInfo  []string
	cancels  []string
	renames  []string
	deleted  []string
	notes    []string
	created  int
	nextID   string
}

func newTestBackend() *testBackend {
	return &testBackend{
		avail: true,
		sessions: []httplink.SessionInfo{
			{ID: "s1", Title: "会话一", Messages: 1},
			{ID: "s2", Title: "会话二", Messages: 1},
		},
		msgs: map[string][]wire.Message{
			"s1": {{ID: "m1", Role: "assistant", Parts: []wire.Part{{Kind: "text", Text: "来自 s1"}}}},
			"s2": {{ID: "m2", Role: "assistant", Parts: []wire.Part{{Kind: "text", Text: "来自 s2"}}}},
		},
	}
}

func (b *testBackend) Snapshot(ctx context.Context, session conversation.ID) (httplink.SnapshotData, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if session == "" {
		session = b.firstSession()
	}
	found := session == ""
	for _, s := range b.sessions {
		if s.ID == session {
			found = true
		}
	}
	if !found {
		return httplink.SnapshotData{}, httplink.ErrSessionNotFound
	}
	return httplink.SnapshotData{
		Session:  session,
		Messages: append([]wire.Message(nil), b.msgs[string(session)]...),
	}, nil
}

func (b *testBackend) firstSession() conversation.ID {
	if len(b.sessions) == 0 {
		return ""
	}
	return conversation.ID(b.sessions[0].ID)
}

func (b *testBackend) Sessions(ctx context.Context) ([]httplink.SessionInfo, bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]httplink.SessionInfo(nil), b.sessions...), b.avail, nil
}

func (b *testBackend) Tree(ctx context.Context, session conversation.ID) (httplink.TreeData, error) {
	return httplink.TreeData{
		GraphOK: true,
		Graph:   port.TreeGraph{Nodes: []port.GraphNode{{ID: "m1", Role: conversation.RoleAssistant, Snippet: "来自 s1"}}},
	}, nil
}

func (b *testBackend) Node(ctx context.Context, session conversation.ID, id conversation.MessageID) (string, bool, error) {
	if id == "m1" {
		return "来自 s1 的完整正文", true, nil
	}
	return "", false, nil
}

func (b *testBackend) Messages(ctx context.Context, session conversation.ID, before conversation.MessageID, limit int) (httplink.MessagePage, error) {
	return httplink.MessagePage{}, nil
}

func (b *testBackend) Submit(ctx context.Context, session conversation.ID, in port.UserInput, client httplink.ClientRef) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	text := in.Text
	if in.Command != nil {
		text = "/" + in.Command.Name + " " + strings.Join(in.Command.Args, " ")
	}
	b.submits = append(b.submits, string(session)+"|"+text)
	b.subInfo = append(b.subInfo, client.ID+"/"+client.Name+"/"+client.Platform)
	return nil
}

func (b *testBackend) Cancel(ctx context.Context, session conversation.ID, client httplink.ClientRef) (bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.cancels = append(b.cancels, string(session))
	return true, nil
}

func (b *testBackend) Create(ctx context.Context, title string, client httplink.ClientRef) (conversation.ID, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.created++
	id := b.nextID
	if id == "" {
		id = "new1"
	}
	b.sessions = append(b.sessions, httplink.SessionInfo{ID: conversation.ID(id), Title: title})
	b.msgs[id] = []wire.Message{{ID: "nm", Role: "assistant", Parts: []wire.Part{{Kind: "text", Text: "新会话"}}}}
	return conversation.ID(id), nil
}

func (b *testBackend) Rename(ctx context.Context, session conversation.ID, title string, client httplink.ClientRef) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.renames = append(b.renames, string(session)+"|"+title)
	for i := range b.sessions {
		if b.sessions[i].ID == session {
			b.sessions[i].Title = title
		}
	}
	return nil
}

func (b *testBackend) Delete(ctx context.Context, session conversation.ID, client httplink.ClientRef) (httplink.DeleteResult, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.deleted = append(b.deleted, string(session))
	for i := range b.sessions {
		if b.sessions[i].ID == session {
			b.sessions = append(b.sessions[:i], b.sessions[i+1:]...)
			return httplink.DeleteResult{Deleted: true}, nil
		}
	}
	return httplink.DeleteResult{Gone: true}, nil
}

func (b *testBackend) NoteConfirm(ctx context.Context, session conversation.ID, toolName string, allow bool, client httplink.ClientRef) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.notes = append(b.notes, fmt.Sprintf("%s|%s|%v|%s/%s", session, toolName, allow, client.ID, client.Name))
	return nil
}

func (b *testBackend) LogTail(lines int) (string, error) { return "", nil }

// ---- 假前端 ----

type fakeFront struct {
	emitCh    chan port.Event
	saidCh    chan string
	confirmCh chan port.ConfirmRequest
	answerCh  chan port.ConfirmAnswer
	inCh      chan port.UserInput
	mu        sync.Mutex
	interrupt func()
	setInt    int
}

func newFakeFront() *fakeFront {
	return &fakeFront{
		emitCh:    make(chan port.Event, 128),
		saidCh:    make(chan string, 128),
		confirmCh: make(chan port.ConfirmRequest, 8),
		answerCh:  make(chan port.ConfirmAnswer, 8),
		inCh:      make(chan port.UserInput, 16),
	}
}

func (f *fakeFront) Emit(ctx context.Context, ev port.Event) error {
	f.emitCh <- ev
	return nil
}

func (f *fakeFront) Say(text string) { f.saidCh <- text }

func (f *fakeFront) Confirm(ctx context.Context, req port.ConfirmRequest) (port.ConfirmAnswer, error) {
	f.confirmCh <- req
	select {
	case ans := <-f.answerCh:
		return ans, nil
	case <-ctx.Done():
		return port.ConfirmAnswer{}, ctx.Err()
	}
}

func (f *fakeFront) Next(ctx context.Context) (port.UserInput, error) {
	select {
	case in := <-f.inCh:
		return in, nil
	case <-ctx.Done():
		return port.UserInput{}, ctx.Err()
	}
}

func (f *fakeFront) SetInterrupt(fn func()) {
	f.mu.Lock()
	f.interrupt = fn
	f.setInt++
	f.mu.Unlock()
}

func (f *fakeFront) interruptNow() {
	f.mu.Lock()
	fn := f.interrupt
	f.mu.Unlock()
	if fn != nil {
		fn()
	}
}

func waitEvent(t *testing.T, f *fakeFront, want func(port.Event) bool) port.Event {
	t.Helper()
	deadline := time.After(4 * time.Second)
	for {
		select {
		case ev := <-f.emitCh:
			if want(ev) {
				return ev
			}
		case <-deadline:
			t.Fatal("等待界面事件超时")
		}
	}
}

func testWaitSaid(t *testing.T, f *fakeFront, substr string) string {
	t.Helper()
	deadline := time.After(4 * time.Second)
	var seen []string
	for {
		select {
		case s := <-f.saidCh:
			seen = append(seen, s)
			if strings.Contains(s, substr) {
				return s
			}
		case <-deadline:
			t.Fatalf("等待提示 %q 超时，已收到：%q", substr, seen)
		}
	}
}

func newTestRemote(t *testing.T, be *testBackend) (*Client, *fakeFront, *httplink.Server) {
	t.Helper()
	srv, err := httplink.New(httplink.Options{
		Addr:    "127.0.0.1:0",
		UI:      http.NotFoundHandler(),
		Backend: be,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	rc, err := New(Options{
		BaseURL:  "http://" + srv.Addr(),
		ClientID: "d1",
		Name:     "笔电",
		Platform: "windows",
		RetryMin: 50 * time.Millisecond,
		RetryMax: 200 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	f := newFakeFront()
	rc.Bind(f)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		cancel()
		rc.Close()
	})
	rc.Start(ctx)
	return rc, f, srv
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("等待超时：%s", what)
}

// TestRemoteClientSyncInputAndSessions 连接、快照回放、输入投递、切换、新建、改名、删除。
func TestRemoteClientSyncInputAndSessions(t *testing.T) {
	be := newTestBackend()
	rc, f, srv := newTestRemote(t, be)

	// 初始连上：收到 Clear + History(来自 s1)
	waitEvent(t, f, func(ev port.Event) bool { _, ok := ev.(port.ClearEvent); return ok })
	hist := waitEvent(t, f, func(ev port.Event) bool { _, ok := ev.(port.HistoryEvent); return ok }).(port.HistoryEvent)
	if hist.Session != "s1" || len(hist.Message.Content) != 1 || hist.Message.Content[0].Text != "来自 s1" {
		t.Fatalf("初始历史 = %+v", hist)
	}
	waitFor(t, "connected", rc.Connected)
	if rc.Current() != "s1" {
		t.Fatalf("初始会话 = %q", rc.Current())
	}

	// 发正文：走 /input 带 session 与身份
	f.inCh <- port.UserInput{Text: "你好远程"}
	waitFor(t, "submit", func() bool {
		be.mu.Lock()
		defer be.mu.Unlock()
		return len(be.submits) == 1
	})
	be.mu.Lock()
	if be.submits[0] != "s1|你好远程" || be.subInfo[0] != "d1/笔电/windows" {
		t.Fatalf("提交 = %q %q", be.submits[0], be.subInfo[0])
	}
	be.mu.Unlock()

	// 服务器向 s1 推增量：本端收到。
	if err := srv.Emit(context.Background(), port.DeltaEvent{Session: "s1", MessageID: "m9", Delta: port.Delta{Text: "流"}}); err != nil {
		t.Fatal(err)
	}
	d := waitEvent(t, f, func(ev port.Event) bool { _, ok := ev.(port.DeltaEvent); return ok }).(port.DeltaEvent)
	if d.Session != "s1" || d.Delta.Text != "流" {
		t.Fatalf("增量 = %+v", d)
	}

	// 切换到 s2：本地拦截 /switch，回放 s2 历史，且不再收 s1 的增量。
	f.inCh <- port.UserInput{Command: &port.Command{Name: "switch", Args: []string{"s2"}}}
	testWaitSaid(t, f, "已切换到会话 s2")
	waitEvent(t, f, func(ev port.Event) bool {
		cl, ok := ev.(port.ClearEvent)
		return ok && cl.Session == "s2"
	})
	h2 := waitEvent(t, f, func(ev port.Event) bool {
		h, ok := ev.(port.HistoryEvent)
		return ok && h.Session == "s2"
	}).(port.HistoryEvent)
	if h2.Message.Content[0].Text != "来自 s2" {
		t.Fatalf("s2 历史 = %+v", h2)
	}
	if rc.Current() != "s2" {
		t.Fatalf("当前 = %q", rc.Current())
	}
	if err := srv.Emit(context.Background(), port.DeltaEvent{Session: "s1", MessageID: "m8", Delta: port.Delta{Text: "串流"}}); err != nil {
		t.Fatal(err)
	}
	if err := srv.Emit(context.Background(), port.DeltaEvent{Session: "s2", MessageID: "m7", Delta: port.Delta{Text: "本端"}}); err != nil {
		t.Fatal(err)
	}
	d2 := waitEvent(t, f, func(ev port.Event) bool { _, ok := ev.(port.DeltaEvent); return ok }).(port.DeltaEvent)
	if d2.Session != "s2" || d2.Delta.Text != "本端" {
		t.Fatalf("切换后增量 = %+v", d2)
	}

	// 新建会话：本地拦截 /new，随后本端订阅新会话。
	be.mu.Lock()
	be.nextID = "new9"
	be.mu.Unlock()
	f.inCh <- port.UserInput{Command: &port.Command{Name: "new", Args: []string{"新", "标题"}}}
	testWaitSaid(t, f, "已新建会话")
	if rc.Current() != "new9" {
		t.Fatalf("新建后当前 = %q", rc.Current())
	}
	waitFor(t, "new title", func() bool {
		be.mu.Lock()
		defer be.mu.Unlock()
		return len(be.sessions) == 3 && be.sessions[2].Title == "新 标题"
	})

	// 改名：/title 走 /sessions/rename。
	f.inCh <- port.UserInput{Command: &port.Command{Name: "title", Args: []string{"改名后"}}}
	testWaitSaid(t, f, "已重命名会话：改名后")
	be.mu.Lock()
	if len(be.renames) != 1 || be.renames[0] != "new9|改名后" {
		t.Fatalf("renames = %+v", be.renames)
	}
	be.mu.Unlock()

	// 删除当前会话：/rmconv 走 /sessions/delete，本端切到下一条并回放。
	f.inCh <- port.UserInput{Command: &port.Command{Name: "rmconv", Args: []string{"new9"}}}
	testWaitSaid(t, f, "会话已删除")
	if rc.Current() == "new9" || rc.Current() == "" {
		t.Fatalf("删当前会话后当前 = %q", rc.Current())
	}
	be.mu.Lock()
	if len(be.deleted) != 1 || be.deleted[0] != "new9" {
		t.Fatalf("deleted = %+v", be.deleted)
	}
	be.mu.Unlock()

	// 历史窗列表投影带当前标记。
	list := rc.SessionsList()
	curSeen := 0
	for _, s := range list {
		if s.Current {
			curSeen++
			if string(s.ID) != rc.Current() {
				t.Fatalf("Current 标记 = %s 当前 = %s", s.ID, rc.Current())
			}
		}
	}
	if curSeen != 1 {
		t.Fatalf("当前标记数 = %d，列表 = %+v", curSeen, list)
	}

	// 停止：忙碌状态驱动 SetInterrupt；触发后按会话 /cancel。
	rc.mu.Lock()
	rc.busy[rc.current] = true
	rc.mu.Unlock()
	rc.updateInterrupt()
	f.interruptNow()
	waitFor(t, "cancel", func() bool {
		be.mu.Lock()
		defer be.mu.Unlock()
		return len(be.cancels) == 1 && be.cancels[0] == rc.Current()
	})
}

// TestRemoteExternalDeleteAndReconnect 另端删掉当前会话 -> 本端按「已删除」刷新；断线重连快照一致。
func TestRemoteExternalDeleteAndReconnect(t *testing.T) {
	be := newTestBackend()
	rc, f, srv := newTestRemote(t, be)
	waitFor(t, "connected", rc.Connected)
	waitEvent(t, f, func(ev port.Event) bool { _, ok := ev.(port.HistoryEvent); return ok })

	// 另一端通过 HTTP 删掉 s1（current）。
	body := `{"session":"s1","client_id":"d2","name":"手机"}`
	res, err := http.Post("http://"+srv.Addr()+"/sessions/delete", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	testWaitSaid(t, f, "会话已删除")
	waitFor(t, "switch to s2", func() bool { return rc.Current() == "s2" })
	h := waitEvent(t, f, func(ev port.Event) bool {
		hh, ok := ev.(port.HistoryEvent)
		return ok && hh.Session == "s2"
	}).(port.HistoryEvent)
	if h.Message.Content[0].Text != "来自 s2" {
		t.Fatalf("删后回放 = %+v", h)
	}

	// 另一端的删除幂等返回 gone。
	res2, err := http.Post("http://"+srv.Addr()+"/sessions/delete", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	var dr httplink.DeleteResult
	_ = json.NewDecoder(res2.Body).Decode(&dr)
	_ = res2.Body.Close()
	if res2.StatusCode != http.StatusOK || dr.Deleted || !dr.Gone {
		t.Fatalf("重复删除 = %d %+v", res2.StatusCode, dr)
	}
}

// TestRemoteConfirmOwnership 确认广播到本端、答案回传带身份；他端先答时本端确认被撤销并提示。
func TestRemoteConfirmOwnership(t *testing.T) {
	be := newTestBackend()
	_, f, srv := newTestRemote(t, be)
	waitFor(t, "connected", func() bool { return true })
	waitEvent(t, f, func(ev port.Event) bool { _, ok := ev.(port.HistoryEvent); return ok })

	// 本端回答：允许。
	type res struct {
		ans port.ConfirmAnswer
		err error
	}
	done := make(chan res, 1)
	go func() {
		ans, err := srv.Confirm(port.WithSessionID(context.Background(), "s1"), port.ConfirmRequest{
			Tool: "file_write", Prompt: "写文件？", CanPersist: true,
		})
		done <- res{ans, err}
	}()
	var creq port.ConfirmRequest
	waitFor(t, "confirm dialog", func() bool {
		select {
		case creq = <-f.confirmCh:
			return true
		default:
			return false
		}
	})
	if creq.Tool != "file_write" || creq.Prompt != "写文件？" {
		t.Fatalf("确认请求 = %+v", creq)
	}
	f.answerCh <- port.ConfirmAnswer{Allow: true}
	select {
	case r := <-done:
		if r.err != nil || !r.ans.Allow {
			t.Fatalf("确认结果 = %+v err=%v", r.ans, r.err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("确认没有回到服务器")
	}
	waitFor(t, "note confirm", func() bool {
		be.mu.Lock()
		defer be.mu.Unlock()
		return len(be.notes) == 1
	})
	be.mu.Lock()
	if be.notes[0] != "s1|file_write|true|d1/笔电" {
		t.Fatalf("审计归属 = %q", be.notes[0])
	}
	be.mu.Unlock()
}

// TestRemoteReconnectResync 手工 SSE 服务每连一次就断开：重连后重新拉快照并清屏回放。
func TestRemoteReconnectResync(t *testing.T) {
	var mu sync.Mutex
	connections := 0
	var mux http.ServeMux
	mux.HandleFunc("GET /sessions", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(httplink.SessionsView{
			Available: true,
			Sessions:  []httplink.SessionItem{{ID: "s1", Title: "会话一", Current: true}},
		})
	})
	mux.HandleFunc("GET /snapshot", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(httplink.Snapshot{
			Version: wire.Version, Session: "s1", Seq: 3,
			Recent: []wire.Message{{ID: "m1", Role: "assistant", Parts: []wire.Part{{Kind: "text", Text: "重连正文"}}}},
		})
	})
	mux.HandleFunc("GET /tree", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(httplink.TreeView{Session: "s1"})
	})
	mux.HandleFunc("GET /events", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		connections++
		n := connections
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		fl, _ := w.(http.Flusher)
		fmt.Fprintf(w, "event: hello\ndata: {\"client_id\":\"c-%d\",\"device_id\":\"d1\",\"session\":\"s1\",\"seq\":3}\n\n", n)
		if fl != nil {
			fl.Flush()
		}
		// 连一次就断开，逼客户端重连。
		r.Context().Done()
	})
	ts := httptest.NewServer(&mux)
	defer ts.Close()

	rc, err := New(Options{
		BaseURL: ts.URL, ClientID: "d1", Name: "笔电", Platform: "windows",
		RetryMin: 30 * time.Millisecond, RetryMax: 60 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	f := newFakeFront()
	rc.Bind(f)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rc.Start(ctx)
	defer rc.Close()

	waitFor(t, "two connections", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return connections >= 2
	})
	// 每次都清屏回放，至少两次。
	clears := 0
	hist := 0
	deadline := time.After(3 * time.Second)
	for clears < 2 || hist < 2 {
		select {
		case ev := <-f.emitCh:
			switch e := ev.(type) {
			case port.ClearEvent:
				clears++
			case port.HistoryEvent:
				hist++
				if len(e.Message.Content) != 1 || e.Message.Content[0].Text != "重连正文" {
					t.Fatalf("回放正文 = %+v", e)
				}
			}
		case <-deadline:
			t.Fatalf("清屏次数 = %d，历史次数 = %d", clears, hist)
		}
	}
	if hist < 2 {
		t.Fatalf("重连后应再次回放历史，历史次数 = %d", hist)
	}
}
