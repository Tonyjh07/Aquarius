package app

// session_env_test.go 运行环境绑定（SRV4b）：自动默认、/bind 显式换绑/清空、
// 环境注记只在变化时追加、段 ctx 带绑定、无环境子系统时命令隐藏且行为不变。

import (
	"context"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/common/modeltext"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

type fakeEnvDirectory struct {
	infos []port.EnvInfo
}

func (f *fakeEnvDirectory) List() []port.EnvInfo {
	return append([]port.EnvInfo(nil), f.infos...)
}

func (f *fakeEnvDirectory) Lookup(id string) (port.EnvInfo, bool) {
	for _, e := range f.infos {
		if e.ID == id {
			return e, true
		}
	}
	return port.EnvInfo{}, false
}

func (f *fakeEnvDirectory) Default() (port.EnvInfo, bool) {
	for _, e := range f.infos {
		if e.Online {
			return e, true
		}
	}
	return port.EnvInfo{}, false
}

type envBindCall struct {
	sessionID, envID, source, actor, client string
}

type fakeEnvAudit struct{ calls []envBindCall }

func (a *fakeEnvAudit) EnvBind(sessionID, envID, source, actor, client string) {
	a.calls = append(a.calls, envBindCall{sessionID, envID, source, actor, client})
}

func newEnvSession(t *testing.T, dir port.EnvDirectory) (*Session, *fakeEnvAudit, *recorder) {
	t.Helper()
	audit := &fakeEnvAudit{}
	rec := &recorder{}
	s, err := NewSession(context.Background(), SessionDeps{
		Store:        newMemStore(),
		Agent:        newAgent(t, &scriptLLM{t: t}, rec, Deps{}, Config{}),
		IDs:          &seqIDs{},
		Clock:        fixedClock{testTime},
		UI:           rec,
		EnvDirectory: dir,
		EnvAudit:     audit,
		Actor:        "user",
		Client:       "gui",
	})
	if err != nil {
		t.Fatalf("new session: %v", err)
	}
	return s, audit, rec
}

func envNotes(c *conversation.Conversation) []conversation.Message {
	var out []conversation.Message
	for _, m := range c.Path() {
		if m.Role == conversation.RoleInject && strings.HasPrefix(m.Source, "env") {
			out = append(out, m)
		}
	}
	return out
}

func noteText(m conversation.Message) string {
	if len(m.Content) == 0 {
		return ""
	}
	return m.Content[0].Text
}

// TestSessionEnvAutoBindAndSwitch 首轮自动解析默认环境并落注记（只一次）；
// /bind 按名字换绑、按 none 清空、未知/离线拒绝，注记只在变化时追加，全程留痕。
func TestSessionEnvAutoBindAndSwitch(t *testing.T) {
	dir := &fakeEnvDirectory{infos: []port.EnvInfo{
		{ID: "e1", Name: "alpha", Platform: "linux", WorkDir: "/srv/a", Online: true},
		{ID: "e2", Name: "beta", Platform: "windows", WorkDir: `C:\b`, Online: true},
	}}
	s, audit, _ := newEnvSession(t, dir)
	ctx := context.Background()

	// 自动解析：默认第一个在线环境，EnvChosen 固定，注记带主机名/平台/目录。
	b, err := s.syncEnvBinding(ctx)
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	if b.ID != "e1" || !b.Online || s.Current().Environment != "e1" || !s.Current().EnvChosen {
		t.Fatalf("auto binding = %+v meta=%q/%v", b, s.Current().Environment, s.Current().EnvChosen)
	}
	notes := envNotes(s.Current())
	if len(notes) != 1 {
		t.Fatalf("env notes = %d, want 1", len(notes))
	}
	if n := notes[0]; n.Source != "env:e1" || n.Trust != conversation.TrustHost || n.Trigger ||
		!strings.Contains(noteText(n), "alpha") || !strings.Contains(noteText(n), "/srv/a") {
		t.Fatalf("first env note = %+v text=%q", n, noteText(n))
	}
	if len(audit.calls) != 1 || audit.calls[0].source != "auto" || audit.calls[0].envID != "e1" {
		t.Fatalf("auto audit = %+v", audit.calls)
	}
	if bnd, ok := s.EnvBindingSnapshot(); !ok || bnd.ID != "e1" {
		t.Fatalf("env snapshot = %+v ok=%v", bnd, ok)
	}

	// 绑定不变：不追加第二条注记、不重复审计。
	if _, err := s.syncEnvBinding(ctx); err != nil {
		t.Fatalf("sync again: %v", err)
	}
	if got := len(envNotes(s.Current())); got != 1 {
		t.Fatalf("unchanged binding added notes: %d", got)
	}
	if len(audit.calls) != 1 {
		t.Fatalf("unchanged binding audited again: %+v", audit.calls)
	}

	// /bind beta：按名字解析，追加注记，留痕 source=user。
	if _, err := handleCmd(s, "bind", "beta"); err != nil {
		t.Fatalf("/bind beta: %v", err)
	}
	if s.Current().Environment != "e2" || !s.Current().EnvChosen {
		t.Fatalf("after /bind beta meta = %q/%v", s.Current().Environment, s.Current().EnvChosen)
	}
	notes = envNotes(s.Current())
	if len(notes) != 2 || notes[1].Source != "env:e2" || !strings.Contains(noteText(notes[1]), "beta") {
		t.Fatalf("after switch notes = %+v", notes)
	}
	if len(audit.calls) != 2 || audit.calls[1].envID != "e2" || audit.calls[1].source != "user" {
		t.Fatalf("switch audit = %+v", audit.calls)
	}

	// 列表：显示当前环境与两个已知环境。
	out, err := handleCmd(s, "bind")
	if err != nil {
		t.Fatalf("/bind list: %v", err)
	}
	if !strings.Contains(out, "alpha") || !strings.Contains(out, "beta") || !strings.Contains(out, "beta") {
		t.Fatalf("/bind list = %q", out)
	}

	// 未知环境 / 离线环境拒绝，绑定与注记不变。
	if _, err := handleCmd(s, "bind", "nope"); err == nil {
		t.Fatal("/bind nope should fail")
	}
	dir.infos[1].Online = false
	if _, err := handleCmd(s, "bind", "beta"); err == nil {
		t.Fatal("/bind offline env should fail")
	}
	if s.Current().Environment != "e2" || len(envNotes(s.Current())) != 2 {
		t.Fatalf("failed bind mutated state: env=%q notes=%d", s.Current().Environment, len(envNotes(s.Current())))
	}

	// /bind none：明确空绑定，落空绑定注记，快照为空。
	if _, err := handleCmd(s, "bind", "none"); err != nil {
		t.Fatalf("/bind none: %v", err)
	}
	if s.Current().Environment != "" || !s.Current().EnvChosen {
		t.Fatalf("after /bind none meta = %q/%v", s.Current().Environment, s.Current().EnvChosen)
	}
	notes = envNotes(s.Current())
	if len(notes) != 3 || notes[2].Source != "env" || noteText(notes[2]) != modeltext.EnvEmptyNote {
		t.Fatalf("empty note = %+v", notes)
	}
	if bnd, ok := s.EnvBindingSnapshot(); !ok || bnd.ID != "" {
		t.Fatalf("empty snapshot = %+v ok=%v", bnd, ok)
	}
	if len(audit.calls) != 3 || audit.calls[2].envID != "" {
		t.Fatalf("clear audit = %+v", audit.calls)
	}
	// 空绑定固定：后续同步不会自动重新选默认环境。
	if b, err := s.syncEnvBinding(ctx); err != nil || b.ID != "" {
		t.Fatalf("empty binding not sticky: %+v err=%v", b, err)
	}

	// 切回 alpha：注记再次追加（与最近一条空绑定不同）。
	dir.infos[0].Online = true
	if _, err := handleCmd(s, "bind", "e1"); err != nil {
		t.Fatalf("/bind e1: %v", err)
	}
	if got := len(envNotes(s.Current())); got != 4 {
		t.Fatalf("switch back notes = %d, want 4", got)
	}
}

// TestSessionEnvTurnContextAndAbsentSubsystem ctx 带绑定；没有环境子系统时命令隐藏、
// 行为与 SRV4a 完全相同（快照 ok=false，ctx 原样）。
func TestSessionEnvTurnContextAndAbsentSubsystem(t *testing.T) {
	dir := &fakeEnvDirectory{infos: []port.EnvInfo{
		{ID: "e1", Name: "alpha", Platform: "linux", WorkDir: "/srv/a", Online: true},
	}}
	s, _, _ := newEnvSession(t, dir)
	ctx, err := s.envTurnContext(context.Background())
	if err != nil {
		t.Fatalf("envTurnContext: %v", err)
	}
	b, ok := port.EnvBindingFrom(ctx)
	if !ok || b.ID != "e1" || b.Name != "alpha" {
		t.Fatalf("ctx binding = %+v ok=%v", b, ok)
	}
	if got := len(envNotes(s.Current())); got != 1 {
		t.Fatalf("notes = %d, want 1", got)
	}

	// 无环境目录（全量端本地模式）：同步原样返回、快照不可用、/bind 不可达。
	local, _, _ := newEnvSession(t, nil)
	if _, ok := local.EnvBindingSnapshot(); ok {
		t.Fatal("local session must not expose env snapshot")
	}
	plain := context.Background()
	if got, err := local.envTurnContext(plain); err != nil || got != plain {
		t.Fatalf("local envTurnContext changed ctx: err=%v", err)
	}
	if b, err := local.syncEnvBinding(plain); err != nil || b.ID != "" {
		t.Fatalf("local sync = %+v err=%v", b, err)
	}
	if _, err := handleCmd(local, "bind", "x"); err == nil {
		t.Fatal("/bind must be hidden/unavailable without env subsystem")
	}
	if got := len(envNotes(local.Current())); got != 0 {
		t.Fatalf("local session gained env notes: %d", got)
	}
}

// TestSessionConflictEnvIncludesBindingEvents 绑定变化会发 EnvChangedEvent（界面 chip）。
func TestSessionConflictEnvIncludesBindingEvents(t *testing.T) {
	dir := &fakeEnvDirectory{infos: []port.EnvInfo{
		{ID: "e1", Name: "alpha", Platform: "linux", WorkDir: "/srv/a", Online: true},
		{ID: "e2", Name: "beta", Platform: "windows", WorkDir: `C:\b`, Online: true},
	}}
	s, _, rec := newEnvSession(t, dir)
	if _, err := s.syncEnvBinding(context.Background()); err != nil {
		t.Fatalf("sync: %v", err)
	}
	if _, err := handleCmd(s, "bind", "beta"); err != nil {
		t.Fatalf("/bind beta: %v", err)
	}
	var envs []port.EnvChangedEvent
	for _, ev := range rec.events {
		if e, ok := ev.(port.EnvChangedEvent); ok {
			envs = append(envs, e)
		}
	}
	if len(envs) < 2 || envs[0].Binding.ID != "e1" || envs[len(envs)-1].Binding.ID != "e2" {
		t.Fatalf("env events = %+v", envs)
	}
	for _, e := range envs {
		if e.Session != s.Current().ID {
			t.Fatalf("event session = %q, want %q", e.Session, s.Current().ID)
		}
	}
}

// TestEnvNoteRefreshesWhenSameEnvMetadataChanges 同一个环境 ID 重新登记后换了名字/工作目录，
// 注记必须刷新（不能只看 ID 就认为没变）；正文相同则仍不重复追加。
func TestEnvNoteRefreshesWhenSameEnvMetadataChanges(t *testing.T) {
	dir := &fakeEnvDirectory{infos: []port.EnvInfo{
		{ID: "e1", Name: "alpha", Platform: "linux", WorkDir: "/srv/a", Online: true},
	}}
	s, _, _ := newEnvSession(t, dir)
	ctx := context.Background()
	if _, err := s.syncEnvBinding(ctx); err != nil {
		t.Fatalf("sync: %v", err)
	}
	if got := len(envNotes(s.Current())); got != 1 {
		t.Fatalf("initial notes = %d, want 1", got)
	}
	if strings.Contains(noteText(envNotes(s.Current())[0]), "previous environment") {
		t.Fatalf("first note should not mention a previous environment: %q", noteText(envNotes(s.Current())[0]))
	}
	// 同一环境 ID 换了名字与工作目录：追加新注记并提醒旧路径不再有效。
	dir.infos[0].Name = "alpha-moved"
	dir.infos[0].WorkDir = "/srv/b"
	if _, err := s.syncEnvBinding(ctx); err != nil {
		t.Fatalf("sync after move: %v", err)
	}
	notes := envNotes(s.Current())
	if len(notes) != 2 {
		t.Fatalf("notes after move = %d, want 2", len(notes))
	}
	last := noteText(notes[1])
	if !strings.Contains(last, "alpha-moved") || !strings.Contains(last, "/srv/b") ||
		!strings.Contains(last, "previous environment") {
		t.Fatalf("updated note = %q", last)
	}
	// 正文没变：再同步不追加。
	if _, err := s.syncEnvBinding(ctx); err != nil {
		t.Fatalf("sync again: %v", err)
	}
	if got := len(envNotes(s.Current())); got != 2 {
		t.Fatalf("notes after stable sync = %d, want 2", got)
	}
}
