package boot

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

// TestSRV5Step1ServerStartsHeadless 服务器角色不带窗口起 HTTP + SSE，监听写进运行日志；
// 未加运行端时环境视图为空。
func TestSRV5Step1ServerStartsHeadless(t *testing.T) {
	llm := newSliceLLM(t)
	s := startSliceServer(t, llm)

	// 页面与端点都在同一端口上。
	req, _ := http.NewRequest(http.MethodGet, s.base+"/", nil)
	req.Header.Set("Authorization", "Bearer "+s.token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	_, _ = io.Copy(io.Discard, res.Body)
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("GET / = %d, want 200", res.StatusCode)
	}

	// 启动即有一个可用会话，且没有运行端时环境绑定为空、清单为空。
	session := s.defaultSession()
	snap := s.snapshot(session)
	if snap.Env != nil && (len(snap.Env.Environments) > 0 || (snap.Env.Binding != nil && snap.Env.Binding.ID != "")) {
		t.Fatalf("no runtime connected, env should be empty: %+v", snap.Env)
	}

	// 监听地址写进了运行日志（部署与排查都看这一行）。
	logDir := filepath.Join(s.prof, "logs")
	raw, err := os.ReadFile(filepath.Join(logDir, "aquarius-"+time.Now().Format("2006-01-02")+".log"))
	if err != nil {
		// 跨零点边界时可能落在前一天的文件里。
		files, gerr := filepath.Glob(filepath.Join(logDir, "aquarius-*.log"))
		if gerr != nil || len(files) == 0 {
			t.Fatalf("read log: %v", err)
		}
		raw, err = os.ReadFile(files[0])
		if err != nil {
			t.Fatalf("read log: %v", err)
		}
	}
	if !strings.Contains(string(raw), s.addr) {
		t.Fatalf("log has no listening address %s: %s", s.addr, raw)
	}
}

// waitDelta 等一台界面端的流式草稿包含给定文本。
func waitDelta(t *testing.T, u *sliceUI, want string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(u.f.deltaText(), want) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for delta %q, has %q", want, u.f.deltaText())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestSRV5Step2TwoUIsShareStreamAndBothStop 两台界面端同连一个会话：看到同一份增量；
// 任一台都能插话、都能停止；第二台按同一个按钮得到「本轮已停止」而不是错误。
func TestSRV5Step2TwoUIsShareStreamAndBothStop(t *testing.T) {
	first := textReply("第一段", "第二段")
	first.pauseAt = 1
	second := textReply("插话的回答")
	third := textReply("长回答开头", "长回答结尾")
	third.pauseAt = 1
	llm := newSliceLLM(t, first, second, third)
	s := startSliceServer(t, llm)
	a := s.connectUI(t, "dev-a", "laptop-a")
	b := s.connectUI(t, "dev-b", "laptop-b")
	if a.c.Current() != b.c.Current() {
		t.Fatalf("两台界面端初始会话不同：%q vs %q", a.c.Current(), b.c.Current())
	}

	// 第一台输入一句，脚本模型分两片流式回答。
	a.f.sendText("你好")
	llm.waitRequest(t, 1)
	waitDelta(t, a, "第一段")
	waitDelta(t, b, "第一段")

	// 第二台在流到一半时插话：输入被接收，当前轮结束后接着处理。
	b.f.sendText("插一句")
	first.releaseNow()
	llm.waitRequest(t, 2)
	if !strings.Contains(llm.request(2), "插一句") {
		t.Fatalf("second request missing interjection: %.500s", llm.request(2))
	}
	waitDelta(t, a, "插话的回答")
	waitDelta(t, b, "插话的回答")
	gotA, gotB := a.f.deltaText(), b.f.deltaText()
	if gotA != "第一段第二段插话的回答" || gotB != gotA {
		t.Fatalf("增量不一致：A=%q B=%q", gotA, gotB)
	}

	// 再起一轮长回答，第一台按停止：轮被取消，已生成部分以 cancelled 终态提交。
	a.f.sendText("来一段长的")
	llm.waitRequest(t, 3)
	waitDelta(t, a, "长回答开头")
	waitDelta(t, b, "长回答开头")
	a.f.stopTurn()
	commitA := a.f.waitEvent(t, "cancelled commit", func(ev port.Event) bool {
		ce, ok := ev.(port.CommittedEvent)
		return ok && ce.Message.Role == "assistant" && ce.Message.Outcome == "cancelled"
	})
	_ = commitA
	b.f.waitEvent(t, "cancelled commit on B", func(ev port.Event) bool {
		ce, ok := ev.(port.CommittedEvent)
		return ok && ce.Message.Role == "assistant" && ce.Message.Outcome == "cancelled"
	})
	third.releaseNow()

	// 第二台按同一个按钮：200 + ok=false（已经停了，不是错误）。
	code, body := s.post("/cancel", map[string]any{
		"session": a.c.Current(), "client_id": "dev-b", "name": "laptop-b",
	}, nil)
	var out struct {
		OK bool `json:"ok"`
	}
	_ = json.Unmarshal([]byte(body), &out)
	if code != http.StatusOK || out.OK {
		t.Fatalf("second cancel = %d %s, want 200 ok=false", code, body)
	}

	// 两个前端都没有因停止收到错误事件。
	for name, u := range map[string]*sliceUI{"A": a, "B": b} {
		u.f.mu.Lock()
		for _, ev := range u.f.events {
			if _, isErr := ev.(port.ErrorEvent); isErr {
				t.Errorf("%s 收到了错误事件：%+v", name, ev)
			}
		}
		u.f.mu.Unlock()
	}
	_ = context.Background
}
