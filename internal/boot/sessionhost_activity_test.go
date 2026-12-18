package boot

import (
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
)

// TestSessionRunnerEndIncrementsDoneCount 每轮收尾递增完成计数（界面据此判待查看）。
func TestSessionRunnerEndIncrementsDoneCount(t *testing.T) {
	h := &sessionHost{w: &wiring{}, runners: map[conversation.ID]*sessionRunner{}}
	r := &sessionRunner{host: h, id: "A"}
	r.begin(func() {})
	if !r.busy() {
		t.Fatal("begin 后应 busy")
	}
	r.end()
	if r.busy() {
		t.Fatal("end 后应不 busy")
	}
	r.mu.Lock()
	done := r.doneCount
	r.mu.Unlock()
	if done != 1 {
		t.Fatalf("doneCount = %d, want 1", done)
	}
}

// TestSessionHostActivities 活动投影返回焦点 ID 与各槽 busy/done；焦点切换立即可见。
func TestSessionHostActivities(t *testing.T) {
	h := &sessionHost{w: &wiring{}, runners: map[conversation.ID]*sessionRunner{}}
	rA := &sessionRunner{host: h, id: "A", running: true, doneCount: 3}
	rB := &sessionRunner{host: h, id: "B", running: false, doneCount: 1}
	h.runners["A"] = rA
	h.runners["B"] = rB
	h.focus = rA

	focus, acts := h.activities()
	if focus != "A" {
		t.Fatalf("focus = %q, want A", focus)
	}
	byID := map[conversation.ID]runnerActivity{}
	for _, a := range acts {
		byID[a.ID] = a
	}
	if a := byID["A"]; !a.Busy || a.Done != 3 {
		t.Fatalf("A = %+v, want busy done=3", a)
	}
	if a := byID["B"]; a.Busy || a.Done != 1 {
		t.Fatalf("B = %+v, want idle done=1", a)
	}

	h.mu.Lock()
	h.focus = rB
	h.mu.Unlock()
	if focus, _ := h.activities(); focus != "B" {
		t.Fatalf("切焦点后 focus = %q, want B", focus)
	}
}
