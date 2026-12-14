package boot

// sessionhost_test.go 多实例外壳的验收台：真 store（临时目录）+ 可控 LLM + 假前端。
//
// 这一组用例只在「同时跑」这件事上做断言：两个会话各跑各的、焦点决定增量进不进转写区、
// 停止键只取消焦点那一轮。前端是假的（不开窗），因为被验的是装配关系而不是渲染。

import (
	"context"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/adapter/decorate"
	"github.com/Tonyjh07/Aquarius/internal/adapter/storejson"
	"github.com/Tonyjh07/Aquarius/internal/app"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/domain/perm"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// ── 测试台 ────────────────────────────────────────────────────────────────

type hostRig struct {
	w   *wiring
	llm *gatedLLM
	ui  *fakeHostUI
}

func newHostRig(t *testing.T) *hostRig {
	t.Helper()
	store, err := storejson.New(t.TempDir())
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	ui := &fakeHostUI{deltas: map[conversation.ID]*strings.Builder{}, history: map[conversation.ID]*strings.Builder{}}
	w := &wiring{
		cfg:        &fileConfig{UI: uiConfig{Kind: "gui"}}, // gui：确认不占输入，可边跑边取输入
		store:      store,
		lvl:        newLevelHolder(perm.DefaultLevel),
		defLevel:   newLevelHolder(perm.DefaultLevel),
		unattended: newUnattendedHolder(false),
		memRoute:   newMemoryRoute(nil, nil), // 记忆来源未接管：把内置那一路留空
	}
	w.ui = ui
	w.presenter = &outputsPresenter{inner: decorate.FocusGate(ui, w.focusID)}
	llm := newGatedLLM()
	w.sessHost = w.newSessionHost(sessionParts{
		llm: llm, ids: systemIDGen{}, cfg: app.Config{Model: "test-model"},
	})
	w.sessHostPtr.Store(w.sessHost)
	return &hostRig{w: w, llm: llm, ui: ui}
}

// open 按启动语义开会话（空 store 时即新建）。
func (g *hostRig) open(t *testing.T, ctx context.Context) *sessionRunner {
	t.Helper()
	r, err := g.w.sessHost.open(ctx, "")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	return r
}

// route 走主循环同一条分派路径。
func (g *hostRig) route(t *testing.T, ctx context.Context, in port.UserInput) {
	t.Helper()
	if err := g.w.sessHost.route(ctx, in); err != nil {
		t.Fatalf("route: %v", err)
	}
}

// awaitStart 等到某一轮真的开跑（脚本里的文本即会话的标识）。
func (g *hostRig) awaitStart(t *testing.T, want string) {
	t.Helper()
	select {
	case got := <-g.llm.started:
		if got != want {
			t.Fatalf("起跑的是 %q，want %q", got, want)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("没等到 %q 起跑", want)
	}
}

// load 从磁盘读回一个会话（断言「真的落盘了」用磁盘，不用内存里的树）。
func (g *hostRig) load(t *testing.T, id conversation.ID) *conversation.Conversation {
	t.Helper()
	c, err := g.w.store.Load(context.Background(), id)
	if err != nil {
		t.Fatalf("load %s: %v", id, err)
	}
	return c
}

// texts 会话里全部正文（角色不限），拼成一串便于断言「不该出现的没出现」。
func textsOf(c *conversation.Conversation) string {
	var b strings.Builder
	for _, m := range c.Messages() {
		for _, p := range m.Content {
			b.WriteString(p.Text)
			b.WriteString("\n")
		}
	}
	return b.String()
}

// ── 假前端 ────────────────────────────────────────────────────────────────

type fakeHostUI struct {
	port.Confirmer // 本组用例不碰确认（没有工具）
	port.Asker

	mu         sync.Mutex
	deltas     map[conversation.ID]*strings.Builder
	history    map[conversation.ID]*strings.Builder
	said       []string
	cleared    int
	interrupt  func()
	generating bool
}

func (u *fakeHostUI) Emit(_ context.Context, ev port.Event) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	switch e := ev.(type) {
	case port.DeltaEvent:
		if u.deltas[e.Session] == nil {
			u.deltas[e.Session] = &strings.Builder{}
		}
		u.deltas[e.Session].WriteString(e.Delta.Text)
	case port.HistoryEvent:
		if u.history[e.Session] == nil {
			u.history[e.Session] = &strings.Builder{}
		}
		for _, p := range e.Message.Content {
			u.history[e.Session].WriteString(p.Text)
		}
	case port.ClearEvent:
		u.cleared++
	}
	return nil
}

func (u *fakeHostUI) Next(context.Context) (port.UserInput, error) { return port.UserInput{}, io.EOF }

func (u *fakeHostUI) Say(text string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.said = append(u.said, text)
}

func (u *fakeHostUI) Prompt() {}

func (u *fakeHostUI) SetInterrupt(fn func()) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.interrupt = fn
	u.generating = fn != nil
}

func (u *fakeHostUI) Wake()        {}
func (u *fakeHostUI) Close() error { return nil }

// stop 按下停止键（没有轮在跑时是空操作，与真前端同义）。
func (u *fakeHostUI) stop() {
	u.mu.Lock()
	fn := u.interrupt
	u.mu.Unlock()
	if fn != nil {
		fn()
	}
}

func (u *fakeHostUI) stream(id conversation.ID) string {
	u.mu.Lock()
	defer u.mu.Unlock()
	if b := u.deltas[id]; b != nil {
		return b.String()
	}
	return ""
}

func (u *fakeHostUI) replay(id conversation.ID) string {
	u.mu.Lock()
	defer u.mu.Unlock()
	if b := u.history[id]; b != nil {
		return b.String()
	}
	return ""
}

func (u *fakeHostUI) isGenerating() bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.generating
}

func (u *fakeHostUI) saidAll() string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return strings.Join(u.said, "\n")
}

// ── 可控 LLM ──────────────────────────────────────────────────────────────

// gatedLLM 每次生成先报到，再等放行——把「正在生成」这个状态钉在手里，才构造得出
// 「A 还在跑」的那一刻。
type gatedLLM struct {
	started chan string
	release chan struct{}
}

func newGatedLLM() *gatedLLM {
	return &gatedLLM{started: make(chan string, 8), release: make(chan struct{})}
}

func (l *gatedLLM) Generate(ctx context.Context, req port.GenerateRequest) (port.Stream, error) {
	text := lastUserText(req.Messages)
	select {
	case l.started <- text:
	default:
	}
	select {
	case <-l.release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return &chunkStream{parts: []port.Delta{{Text: "echo " + text}}}, nil
}

func (l *gatedLLM) Models(context.Context) ([]port.ModelInfo, error) {
	return []port.ModelInfo{{Name: "test-model"}}, nil
}

func lastUserText(msgs []port.PromptMessage) string {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role != port.PromptUser {
			continue
		}
		for _, p := range msgs[i].Content {
			if p.Text != "" {
				return p.Text
			}
		}
	}
	return ""
}

type chunkStream struct {
	parts []port.Delta
	i     int
}

func (s *chunkStream) Recv() (port.Delta, error) {
	if s.i >= len(s.parts) {
		return port.Delta{}, io.EOF
	}
	d := s.parts[s.i]
	s.i++
	return d, nil
}

func (s *chunkStream) Close() error { return nil }

// ── 验收 ──────────────────────────────────────────────────────────────────

// TestHostRunsTwoSessionsWithoutCrossing A 跑着的时候切到 B，两边都跑完；A 的回答
// 没有跑进 B 的转写区，切回 A 之后它才铺出来。
func TestHostRunsTwoSessionsWithoutCrossing(t *testing.T) {
	t.Parallel()
	rig := newHostRig(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	a := rig.open(t, ctx)
	aID := a.id
	rig.route(t, ctx, port.UserInput{Text: "ask a"})
	rig.awaitStart(t, "ask a") // A 已经在跑，此时焦点还是 A

	// 焦点切到 B：A 还占着执行槽，这条命令若排在它的队列后面就等于「切不过去」。
	rig.route(t, ctx, port.UserInput{Command: &port.Command{Name: "new", Args: []string{"b"}}})
	b := rig.w.sessHost.focusRunner()
	if b == nil || b.id == aID {
		t.Fatalf("焦点没切到新会话：focus=%v", b)
	}
	bID := b.id

	rig.route(t, ctx, port.UserInput{Text: "ask b"})
	rig.awaitStart(t, "ask b") // 第二个会话在第一个没跑完时也起来了

	if !a.busy() || !b.busy() {
		t.Fatalf("两轮应同时在跑：a=%v b=%v", a.busy(), b.busy())
	}
	close(rig.llm.release) // 两个都放行
	rig.w.sessHost.waitIdle(ctx)

	ta := textsOf(rig.load(t, aID))
	tb := textsOf(rig.load(t, bID))
	for _, want := range []string{"ask a", "echo ask a"} {
		if !strings.Contains(ta, want) {
			t.Fatalf("A 的树缺 %q：%q", want, ta)
		}
	}
	for _, want := range []string{"ask b", "echo ask b"} {
		if !strings.Contains(tb, want) {
			t.Fatalf("B 的树缺 %q：%q", want, tb)
		}
	}
	if strings.Contains(ta, "ask b") || strings.Contains(tb, "ask a") {
		t.Fatalf("两个会话的树串了：\nA=%q\nB=%q", ta, tb)
	}

	// 不串流：A 的回答到达时焦点在 B，焦点门应当把它挡掉；B 的留在转写区。
	if got := rig.ui.stream(aID); got != "" {
		t.Fatalf("非焦点会话的增量进了转写区：%q", got)
	}
	if got := rig.ui.stream(bID); !strings.Contains(got, "echo ask b") {
		t.Fatalf("焦点会话的增量没进转写区：%q", got)
	}
	if !strings.Contains(rig.ui.saidAll(), string(bID)) {
		t.Fatalf("控制通道没有回执新会话 ID：%q", rig.ui.saidAll())
	}

	// 切回 A（此时 B 空闲，走的是普通命令路径）：换会话由执行槽自己 adopt 完成，
	// 之后它应当以 A 的身份重新登记。ID 给全：ULID 同毫秒创建的两个会话前缀相同，
	// 短前缀在这里是歧义的（真实用户也会撞上，`/list` 就是为了这个存在）。
	rig.route(t, ctx, port.UserInput{Command: &port.Command{Name: "switch", Args: []string{string(aID)}}})
	rig.w.sessHost.waitIdle(ctx)
	if r := rig.w.sessHost.byID(aID); r == nil {
		t.Fatalf("切回之后 A 没有执行槽")
	}
	if got := rig.ui.replay(aID); !strings.Contains(got, "echo ask a") {
		t.Fatalf("切回 A 后没有回放它的历史：%q", got)
	}
	if rig.w.sessPtr.Load() == nil || rig.w.sessPtr.Load().LiveID() != aID {
		t.Fatalf("焦点槽没有发布回 A：%v", rig.w.sessPtr.Load())
	}
}

// TestHostStopHitsFocusedSessionOnly 两个会话同时在跑时，停止键只取消焦点那个。
func TestHostStopHitsFocusedSessionOnly(t *testing.T) {
	t.Parallel()
	rig := newHostRig(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	a := rig.open(t, ctx)
	rig.route(t, ctx, port.UserInput{Text: "slow a"})
	rig.awaitStart(t, "slow a")

	rig.route(t, ctx, port.UserInput{Command: &port.Command{Name: "new", Args: []string{"b"}}})
	b := rig.w.sessHost.focusRunner()
	rig.route(t, ctx, port.UserInput{Text: "slow b"})
	rig.awaitStart(t, "slow b")

	if !rig.ui.isGenerating() {
		t.Fatal("焦点会话在跑，界面应当处于「生成中」")
	}
	rig.ui.stop() // 取消 B 那一轮，A 不该受影响
	if !a.busy() {
		t.Fatal("停止键把非焦点会话的轮次也取消了")
	}

	close(rig.llm.release)
	rig.w.sessHost.waitIdle(ctx)

	ta := textsOf(rig.load(t, a.id))
	if !strings.Contains(ta, "echo slow a") {
		t.Fatalf("A 应当照常跑完：%q", ta)
	}
	tb := textsOf(rig.load(t, b.id))
	if strings.Contains(tb, "echo slow b") {
		t.Fatalf("B 那一轮已被停止键取消，不该落结果：%q", tb)
	}
}
