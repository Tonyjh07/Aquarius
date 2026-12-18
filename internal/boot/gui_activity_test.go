//go:build !nogui

package boot

import (
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/adapter/ctl"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
)

// TestGuiActivityProjection 装配根把执行槽活动与确认中转挂起数合成给 Gio 的投影。
func TestGuiActivityProjection(t *testing.T) {
	w := &wiring{}
	h := &sessionHost{w: w, runners: map[conversation.ID]*sessionRunner{}}
	rA := &sessionRunner{host: h, id: "A", running: true, doneCount: 2}
	rB := &sessionRunner{host: h, id: "B", running: false, doneCount: 1}
	h.runners["A"] = rA
	h.runners["B"] = rB
	h.focus = rA
	w.sessHostPtr.Store(h)

	log := ctl.NewEventLog(0)
	b := newConfirmBroker(log)
	b.pending["c1"] = &pendingConfirm{info: ctl.Pending{ID: "c1", Session: "A"}}
	b.pending["c2"] = &pendingConfirm{info: ctl.Pending{ID: "c2", Session: "C"}}
	w.ctlConfirms = b

	snap := w.guiActivity()
	if snap.Focus != "A" {
		t.Fatalf("focus = %q, want A", snap.Focus)
	}
	if len(snap.Sessions) != 3 {
		t.Fatalf("sessions = %+v, want 3 条", snap.Sessions)
	}
	byID := map[conversation.ID]int{}
	for i, s := range snap.Sessions {
		byID[s.ID] = i
	}
	if s := snap.Sessions[byID["A"]]; !s.Busy || s.Done != 2 || s.Pending != 1 {
		t.Fatalf("A = %+v, want busy done=2 pending=1", s)
	}
	if s := snap.Sessions[byID["B"]]; s.Busy || s.Done != 1 || s.Pending != 0 {
		t.Fatalf("B = %+v, want idle done=1", s)
	}
	if s := snap.Sessions[byID["C"]]; s.Pending != 1 {
		t.Fatalf("C = %+v, want pending=1（无槽但有挂起确认）", s)
	}
}
