package boot

import (
	"strings"
	"testing"
	"time"
)

// TestSRV5Step5RebindInjectsNoteAndSwitchesTools 同一会话把运行环境换到另一台：
// 下一轮上下文有换绑注记（旧路径不再有效），工具调用改由新环境执行。
func TestSRV5Step5RebindInjectsNoteAndSwitchesTools(t *testing.T) {
	dir1, dir2 := t.TempDir(), t.TempDir()
	file2 := absIn(t, dir2, "in-box2.txt")
	writeFileForTest(t, file2, "second-env-content-9c1d")

	llm := newSliceLLM(t, textReply("第一台已就绪"), fileReadCall("c2", file2), textReply("第二台读到了"))
	s := startSliceServer(t, llm)
	a := s.connectUI(t, "dev-a", "laptop-a")
	session := a.c.Current()
	s.startRuntime(t, "box1", dir1)

	// 第一轮落在自动绑定的第一台上。
	a.f.sendText("先打个招呼")
	llm.waitRequest(t, 1)
	waitDelta(t, a, "第一台已就绪")
	waitSessionIdle(t, s, session)
	if b := s.snapshot(session).Env; b == nil || b.Binding == nil || b.Binding.Name != "box1" {
		t.Fatalf("first binding = %+v", b)
	}

	// 第二台接入后显式换绑（/bind 只在 turn 边界执行）。
	box2 := s.startRuntime(t, "box2", dir2)
	a.f.sendText("/bind box2")
	deadline := time.Now().Add(10 * time.Second)
	for {
		snap := s.snapshot(session)
		if snap.Env != nil && snap.Env.Binding != nil && snap.Env.Binding.ID == box2.envID && snap.Env.Binding.Online {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("bind did not switch to box2: %+v", snap.Env)
		}
		time.Sleep(20 * time.Millisecond)
	}
	waitSessionIdle(t, s, session)

	// 下一轮：上下文含新环境注记与换绑提醒，file_read 走新环境。
	a.f.sendText("读第二台的文件")
	llm.waitRequest(t, 2)
	req := llm.request(2)
	if !strings.Contains(req, "Runtime environment: box2") || !strings.Contains(req, jsonEscaped(dir2)) {
		t.Fatalf("换绑后的上下文缺新环境注记: %.600s", req)
	}
	if !strings.Contains(req, "Paths from a previous environment are not valid here.") {
		t.Fatalf("换绑后的上下文缺旧路径提醒: %.600s", req)
	}
	llm.waitRequest(t, 3)
	if !strings.Contains(llm.request(3), "second-env-content-9c1d") {
		t.Fatalf("换绑后工具结果没走到新环境: %.500s", llm.request(3))
	}
}
