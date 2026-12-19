package app

import (
	"context"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/perm"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// TestComboAlwaysAskUnattendedGuard 防呆（D402）：always-ask 与无人值守叠加前必须过
// 二次确认；取消任一侧保持原状，确认后生效。
func TestComboAlwaysAskUnattendedGuard(t *testing.T) {
	conf := &scriptConfirmer{t: t, answers: []bool{false, true, false, true}}
	agent := newAgent(t, &scriptLLM{t: t}, &recorder{}, Deps{}, Config{})
	s, err := NewSession(context.Background(), SessionDeps{
		Store:     newMemStore(),
		Agent:     agent,
		IDs:       &seqIDs{},
		Clock:     fixedClock{testTime},
		Perms:     &fakePerms{},
		Confirmer: conf,
	})
	if err != nil {
		t.Fatalf("new session: %v", err)
	}

	// 打开无人值守（当前 strict，不触发防呆）。
	if out, err := s.Handle(context.Background(), port.UserInput{Command: &port.Command{Name: "unattended", Args: []string{"on"}}}); err != nil || !s.UnattendedNow() {
		t.Fatalf("unattended on: %q, %v", out, err)
	}

	// 切 always-ask：取消 → 档位不变，提示已取消。
	out, err := s.Handle(context.Background(), port.UserInput{Command: &port.Command{Name: "permission", Args: []string{"always-ask"}}})
	if err != nil {
		t.Fatalf("permission always-ask (cancel): %v", err)
	}
	if !strings.Contains(out, i18n.Tf("session.permission.combo_canceled", "level", perm.Strict)) {
		t.Fatalf("cancel output = %q", out)
	}
	if s.LevelNow() != perm.Strict {
		t.Fatalf("cancel 后档位 = %q, want strict", s.LevelNow())
	}

	// 切 always-ask：确认 → 生效。
	out, err = s.Handle(context.Background(), port.UserInput{Command: &port.Command{Name: "permission", Args: []string{"always-ask"}}})
	if err != nil || !strings.Contains(out, "always-ask") {
		t.Fatalf("permission always-ask (ok): %q, %v", out, err)
	}
	if s.LevelNow() != perm.AlwaysAsk {
		t.Fatalf("确认后档位 = %q, want always-ask", s.LevelNow())
	}
	// 上面 /unattended on 已开；先关掉再测 /unattended on 方向的防呆。
	if _, err := s.Handle(context.Background(), port.UserInput{Command: &port.Command{Name: "unattended", Args: []string{"off"}}}); err != nil {
		t.Fatalf("unattended off: %v", err)
	}
	if s.UnattendedNow() {
		t.Fatal("unattended 应已关")
	}

	// always-ask 下开无人值守：取消 → 保持关。
	out, err = s.Handle(context.Background(), port.UserInput{Command: &port.Command{Name: "unattended", Args: []string{"on"}}})
	if err != nil {
		t.Fatalf("unattended on (cancel): %v", err)
	}
	if !strings.Contains(out, i18n.T("session.unattended.combo_canceled")) || s.UnattendedNow() {
		t.Fatalf("cancel output=%q unattended=%v", out, s.UnattendedNow())
	}
	// 确认 → 开。
	if out, err = s.Handle(context.Background(), port.UserInput{Command: &port.Command{Name: "unattended", Args: []string{"on"}}}); err != nil || !s.UnattendedNow() {
		t.Fatalf("unattended on (ok): %q, %v", out, err)
	}
	if len(conf.asked) != 4 {
		t.Fatalf("确认次数 = %d, want 4", len(conf.asked))
	}
	for i, a := range conf.asked {
		if !strings.Contains(a.prompt, i18n.T("session.combo.always_ask_unattended")[:20]) {
			t.Fatalf("第 %d 次确认提示 = %q", i, a.prompt)
		}
	}
}
