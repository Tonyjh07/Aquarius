package httplink

// env_test.go SRV4b：快照环境视图、确认请求/裁决携带执行环境、待答确认按会话过滤。

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/port"
	"github.com/Tonyjh07/Aquarius/internal/port/wire"
)

func TestSnapshotEnvView(t *testing.T) {
	want := &wire.EnvState{
		Binding: &wire.EnvRef{ID: "env-1", Name: "build-box", Platform: "windows", WorkDir: `C:\work`, Online: true},
		Chosen:  true,
		Environments: []wire.EnvInfo{{
			ID: "env-1", Name: "build-box", Platform: "windows", WorkDir: `C:\work`, Online: true, Tools: []string{"file_read"},
		}},
	}
	be := &fakeBackend{snap: SnapshotData{Session: "s1", Env: want}}
	s := newTestServer(t, Options{Backend: be})
	res := httpGet(s, "/snapshot?session=s1")
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("snapshot status = %d", res.StatusCode)
	}
	var snap Snapshot
	if err := json.NewDecoder(res.Body).Decode(&snap); err != nil {
		t.Fatal(err)
	}
	if snap.Env == nil || snap.Env.Binding == nil || snap.Env.Binding.ID != "env-1" || !snap.Env.Chosen {
		t.Fatalf("snapshot env = %+v", snap.Env)
	}
	if len(snap.Env.Environments) != 1 || snap.Env.Environments[0].Name != "build-box" {
		t.Fatalf("snapshot env list = %+v", snap.Env.Environments)
	}
}

func TestConfirmCarriesEnv(t *testing.T) {
	be := &fakeBackend{snap: SnapshotData{Session: "s1"}}
	s := newTestServer(t, Options{Backend: be})
	st := openSSE(t, s, "session=s1&client_id=d1&name=web")
	st.next(t) // hello

	type result struct {
		ans port.ConfirmAnswer
		err error
	}
	got := make(chan result, 1)
	go func() {
		ctx := port.WithSessionID(context.Background(), "s1")
		ans, err := s.Confirm(ctx, port.ConfirmRequest{
			Tool: "file_write", Prompt: "写文件？", CanPersist: true,
			Env: &port.EnvBinding{ID: "env-1", Name: "build-box", Platform: "windows", WorkDir: `C:\work`, Online: true},
		})
		got <- result{ans, err}
	}()

	ask := nextEnvelopeType(t, st, wire.TypeConfirmAsk)
	var req wire.ConfirmRequest
	if err := json.Unmarshal(ask.Payload, &req); err != nil {
		t.Fatal(err)
	}
	if req.Env == nil || req.Env.ID != "env-1" || req.Env.Name != "build-box" || !req.Env.Online {
		t.Fatalf("confirm request env = %+v", req.Env)
	}
	if res := post(t, s, "/confirm", `{"request_id":"`+req.RequestID+`","allow":true,"session":"s1","client_id":"d1","name":"web"}`); res.StatusCode != http.StatusOK {
		t.Fatalf("confirm status = %d", res.StatusCode)
	}
	select {
	case r := <-got:
		if r.err != nil || !r.ans.Allow {
			t.Fatalf("confirm answer = %+v err=%v", r.ans, r.err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("confirm did not return")
	}
	done := nextEnvelopeType(t, st, wire.TypeConfirmDone)
	var resolved wire.ConfirmResolved
	if err := json.Unmarshal(done.Payload, &resolved); err != nil {
		t.Fatal(err)
	}
	if resolved.Env == nil || resolved.Env.ID != "env-1" {
		t.Fatalf("resolved env = %+v", resolved.Env)
	}
}

func TestSnapshotPendingFilteredBySession(t *testing.T) {
	be := &fakeBackend{snap: SnapshotData{Session: "s1"}}
	s := newTestServer(t, Options{Backend: be})
	ctx1, cancel1 := context.WithCancel(port.WithSessionID(context.Background(), "s1"))
	defer cancel1()
	ctx2, cancel2 := context.WithCancel(port.WithSessionID(context.Background(), "s2"))
	defer cancel2()
	go func() { _, _ = s.Confirm(ctx1, port.ConfirmRequest{Prompt: "s1?"}) }()
	go func() { _, _ = s.Confirm(ctx2, port.ConfirmRequest{Prompt: "s2?"}) }()
	deadline := time.Now().Add(2 * time.Second)
	for {
		s.mu.Lock()
		n := len(s.pending)
		s.mu.Unlock()
		if n == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("pending confirms = %d, want 2", n)
		}
		time.Sleep(5 * time.Millisecond)
	}
	res := httpGet(s, "/snapshot?session=s1")
	defer res.Body.Close()
	var snap Snapshot
	if err := json.NewDecoder(res.Body).Decode(&snap); err != nil {
		t.Fatal(err)
	}
	if len(snap.Pending) != 1 || snap.Pending[0].Session != "s1" || snap.Pending[0].Prompt != "s1?" {
		t.Fatalf("snapshot pending = %+v", snap.Pending)
	}
}
