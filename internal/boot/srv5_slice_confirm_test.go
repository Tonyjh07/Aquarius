package boot

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/port"
	"github.com/Tonyjh07/Aquarius/internal/port/wire"
)

// fileWriteCall 构造一条 file_write 工具调用响应。
func fileWriteCall(id, path, content string) *sliceResp {
	args, _ := json.Marshal(map[string]any{"path": path, "content": content})
	return &sliceResp{lines: []string{toolCallData(id, "file_write", string(args))}}
}

// TestSRV5Step4ConfirmBroadcastFirstAnswerWins 确认广播给两台界面端（带执行环境），
// 先答者生效，后答者得到「已由某设备批准」而不是再执行一次。
func TestSRV5Step4ConfirmBroadcastFirstAnswerWins(t *testing.T) {
	rtDir := t.TempDir()
	target := absIn(t, rtDir, "written-by-runtime.txt")

	llm := newSliceLLM(t, fileWriteCall("w1", target, "written-by-runtime"), textReply("写好了"))
	s := startSliceServer(t, llm)
	a := s.connectUI(t, "dev-a", "laptop-a")
	b := s.connectUI(t, "dev-b", "laptop-b")
	s.startRuntime(t, "box1", rtDir)
	session := a.c.Current()
	watch := s.watchSSE(t, session, "dev-watch")

	// 严格档下写 sandbox 外的路径要确认；两台界面端都收到同一份请求。
	a.f.sendText("帮我写个文件")
	reqA := a.f.findConfirm(t, "file_write on A")
	reqB := b.f.findConfirm(t, "file_write on B")
	if reqA.Tool != "file_write" || reqB.Tool != "file_write" {
		t.Fatalf("两台收到的确认不对：A=%+v B=%+v", reqA, reqB)
	}
	if reqA.Env == nil || reqA.Env.Name != "box1" || reqB.Env == nil || reqB.Env.Name != "box1" {
		t.Fatalf("确认没带执行环境：A=%+v B=%+v", reqA.Env, reqB.Env)
	}
	ask := watch.wait(t, "confirm.request", func(env wire.Envelope) bool {
		return env.Type == wire.TypeConfirmAsk
	})
	var askPayload wire.ConfirmRequest
	if err := json.Unmarshal(ask.Payload, &askPayload); err != nil || askPayload.RequestID == "" {
		t.Fatalf("bad confirm.request: %s (%v)", ask.Payload, err)
	}

	// 先答者（A）批准：轮继续，工具在运行端执行。
	a.f.answerCh <- port.ConfirmAnswer{Allow: true}
	llm.waitRequest(t, 2)
	if !strings.Contains(llm.request(2), "wrote ") {
		t.Fatalf("批准后工具结果应成功: %.500s", llm.request(2))
	}
	waitDelta(t, a, "写好了")
	if got, err := os.ReadFile(target); err != nil || string(got) != "written-by-runtime" {
		t.Fatalf("运行端文件 = %q, %v", got, err)
	}

	// 另一台（B）被关窗并提示由哪台设备批准。
	b.f.waitSaid(t, "other UI approved", "laptop-a")

	// 后答者再提交同一 request_id：409，带先答者信息，不重放执行。
	code, body := s.post("/confirm", map[string]any{
		"request_id": askPayload.RequestID, "allow": false, "session": session,
		"client_id": "dev-c", "name": "tablet-c",
	}, nil)
	if code != http.StatusConflict || !strings.Contains(body, "laptop-a") {
		t.Fatalf("后答者 confirm = %d %s, want 409 with laptop-a", code, body)
	}
}
