package boot

import (
	"strings"
	"testing"
)

// TestSRV5Step3RuntimeFileRead 模型调 file_read：未绑定运行端时得到「本轮没有绑定运行环境」，
// 不是「没有这个工具」；绑定运行端后读到的是运行端上的文件，且上下文里有环境注记。
func TestSRV5Step3RuntimeFileRead(t *testing.T) {
	rtDir := t.TempDir()
	target := absIn(t, rtDir, "from-runtime.txt")
	writeFileForTest(t, target, "runtime-file-content-7f3a")

	llm := newSliceLLM(t, fileReadCall("c1", target), textReply("没有绑定环境"),
		fileReadCall("c2", target), textReply("读到了"))
	s := startSliceServer(t, llm)
	a := s.connectUI(t, "dev-a", "laptop-a")
	session := a.c.Current()

	// 无运行端：模型仍按名调用 file_read，工具回填「本轮没有绑定运行环境」。
	a.f.sendText("读一下文件")
	llm.waitRequest(t, 2)
	if strings.Contains(llm.request(1), `"file_read"`) {
		t.Fatalf("未绑定时 file_read 不应进入工具声明: %.400s", llm.request(1))
	}
	if !strings.Contains(llm.request(2), "no runtime environment is bound for this turn") {
		t.Fatalf("未绑定的工具结果缺说明: %.600s", llm.request(2))
	}
	if strings.Contains(llm.request(2), "unknown tool") {
		t.Fatalf("不该报成没有这个工具: %.400s", llm.request(2))
	}

	// 等第一轮完整落地（文本到达且轮结束），再接运行端：绑定在下一段开始时才自动固定。
	waitDelta(t, a, "没有绑定环境")
	waitSessionIdle(t, s, session)
	rt := s.startRuntime(t, "box1", rtDir)
	a.f.sendText("再读一次")
	llm.waitRequest(t, 3)
	req3 := llm.request(3)
	if !strings.Contains(req3, "Runtime environment: box1") || !strings.Contains(req3, jsonEscaped(rtDir)) {
		t.Fatalf("绑定后的上下文缺环境注记: %.600s", req3)
	}
	if !strings.Contains(req3, `"file_read"`) {
		t.Fatalf("绑定后 file_read 应进入声明: %.400s", req3)
	}
	llm.waitRequest(t, 4)
	if !strings.Contains(llm.request(4), "runtime-file-content-7f3a") {
		t.Fatalf("工具结果没带到运行端文件内容: %.600s", llm.request(4))
	}
	if snap := s.snapshot(session); snap.Env == nil || snap.Env.Binding == nil ||
		snap.Env.Binding.ID != rt.envID || !snap.Env.Binding.Online {
		t.Fatalf("snapshot env binding = %+v", snap.Env)
	}
}
