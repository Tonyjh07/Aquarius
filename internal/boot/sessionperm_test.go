package boot

// sessionperm_test.go 会话级活值的验收台（S4）：权限档与无人值守按会话。
//
// 这一组只验一件事——「这一轮属于谁，就按谁的档判」。两个会话各改一档，读回来的必须是
// 改过的那一个；读进程级的那一份，后改的会把前一个盖掉。

import (
	"context"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/domain/perm"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// run 在会话自己的 goroutine 里跑一条命令（树变更只许发生在 Handle 内，§7.5）。
func (g *hostRig) run(t *testing.T, ctx context.Context, r *sessionRunner, name string, args ...string) {
	t.Helper()
	done := make(chan struct{})
	if !r.postFn(func(hctx context.Context) {
		defer close(done)
		if _, err := r.sess.Handle(hctx, port.UserInput{Command: &port.Command{Name: name, Args: args}}); err != nil {
			t.Errorf("%s %v: %v", name, args, err)
		}
	}) {
		t.Fatalf("%s 投不进队列", name)
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatalf("%s 没跑完", name)
	}
}

// TestHostKeepsPermissionPerSession A 调到 full-access 并打开无人值守，B 留在 strict：
// 两边各记各的，工具侧按 ctx 找会话，界面侧跟着焦点走。
func TestHostKeepsPermissionPerSession(t *testing.T) {
	t.Parallel()
	rig := newHostRig(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	a := rig.open(t, ctx)
	aID := a.id
	// 让 A 真的跑起来，再按 /new：焦点槽忙的时候 /new 走控制通道，B 会在**另一个**
	// 执行槽里开（槽空闲时 /new 是就地换会话，同一槽 rebind 到新 ID，验不出「两份活值」）。
	rig.route(t, ctx, port.UserInput{Text: "ask a"})
	rig.awaitStart(t, "ask a")
	rig.route(t, ctx, port.UserInput{Command: &port.Command{Name: "new", Args: []string{"b"}}})
	b := rig.w.sessHost.focusRunner()
	if b == nil || b.id == aID {
		t.Fatalf("焦点没切到新会话：%v", b)
	}
	bID := b.id
	close(rig.llm.release)
	rig.w.sessHost.waitIdle(ctx)

	rig.run(t, ctx, a, "permission", "full-access")
	rig.run(t, ctx, a, "unattended", "on")
	rig.run(t, ctx, b, "permission", "strict") // B 显式落一档：两边各记各的，不是「没设过」
	rig.w.sessHost.waitIdle(ctx)

	if got := a.sess.LevelNow(); got != perm.FullAccess {
		t.Fatalf("A 的活档位 = %q，want full-access", got)
	}
	if got := b.sess.LevelNow(); got != perm.Strict {
		t.Fatalf("B 的活档位 = %q，want strict", got)
	}
	if !a.sess.UnattendedNow() || b.sess.UnattendedNow() {
		t.Fatalf("无人值守串了：A=%v B=%v", a.sess.UnattendedNow(), b.sess.UnattendedNow())
	}

	// 工具判定与确认链拿到的是同一个解析函数：按 ctx 里的会话 ID 找活值。
	ctxA := port.WithSessionID(context.Background(), aID)
	ctxB := port.WithSessionID(context.Background(), bID)
	if got := rig.w.levelFor(ctxA); got != perm.FullAccess {
		t.Fatalf("A 那一轮档位 = %q，want full-access", got)
	}
	if got := rig.w.levelFor(ctxB); got != perm.Strict {
		t.Fatalf("B 那一轮档位 = %q，want strict", got)
	}
	if !rig.w.unattendedFor(ctxA) {
		t.Fatal("A 那一轮应当是无人值守")
	}
	if rig.w.unattendedFor(ctxB) {
		t.Fatal("B 那一轮不该是无人值守")
	}

	// 界面看焦点（此刻是 B）：状态行报 B 的档，不跟后台那个会话跑。
	if got := rig.w.focusLevel(); got != perm.Strict {
		t.Fatalf("焦点档位 = %q，want strict", got)
	}
	if rig.w.focusUnattended() {
		t.Fatal("焦点是 B，无人值守标记不该跟着 A 亮")
	}
}
