package boot

import (
	"strings"
	"testing"
	"time"
)

// TestSRV5Step6RuntimeDropFailsFastWithoutDrift 撤销运行端后：服务器立刻把绑定记为离线，
// 下一次调用失败并报因（env_offline），不挂死、也不漂移到服务器本机。
func TestSRV5Step6RuntimeDropFailsFastWithoutDrift(t *testing.T) {
	rtDir := t.TempDir()
	target := absIn(t, rtDir, "only-on-runtime.txt")
	writeFileForTest(t, target, "must-not-appear-if-offline-55e2")

	llm := newSliceLLM(t, textReply("在线"), fileReadCall("c3", target), textReply("读不到了"))
	s := startSliceServer(t, llm)
	a := s.connectUI(t, "dev-a", "laptop-a")
	session := a.c.Current()
	rt := s.startRuntime(t, "box1", rtDir)

	// 第一轮固定绑定，确保离线前绑定在线。
	a.f.sendText("先打个招呼")
	llm.waitRequest(t, 1)
	waitDelta(t, a, "在线")
	waitSessionIdle(t, s, session)
	if b := s.snapshot(session).Env; b == nil || b.Binding == nil || !b.Binding.Online {
		t.Fatalf("binding should be online: %+v", b)
	}

	// 拔掉运行端连接：不等心跳超时，断流即离线。
	rt.stop()
	droppedAt := time.Now()
	deadline := time.Now().Add(5 * time.Second)
	for {
		snap := s.snapshot(session)
		if snap.Env != nil && snap.Env.Binding != nil && !snap.Env.Binding.Online {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("binding still online after runtime drop: %+v", snap.Env)
		}
		time.Sleep(20 * time.Millisecond)
	}

	// 待执行的调用（模型要读那台机器上的文件）失败并报因，不挂死。
	a.f.sendText("读文件")
	llm.waitRequest(t, 2)
	llm.waitRequest(t, 3)
	result := llm.request(3)
	if !strings.Contains(result, "env_offline") || !strings.Contains(result, "is offline") {
		t.Fatalf("offline call should fail with env_offline: %.600s", result)
	}
	if strings.Contains(result, "must-not-appear-if-offline-55e2") {
		t.Fatalf("offline call drifted to the server filesystem: %.600s", result)
	}
	if elapsed := time.Since(droppedAt); elapsed > 10*time.Second {
		t.Fatalf("offline detected too slowly: %v", elapsed)
	}
	waitDelta(t, a, "读不到了")
	waitSessionIdle(t, s, session)
}
