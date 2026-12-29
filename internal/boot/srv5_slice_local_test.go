package boot

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// runLocalRepl 以全量端本地模式（repl 前端）跑一段输入，返回标准输出。
func runLocalRepl(t *testing.T, dir, input string) string {
	t.Helper()
	var out bytes.Buffer
	if code := run([]string{"-data", dir}, strings.NewReader(input), &out, io.Discard); code != 0 {
		t.Fatalf("local repl exit = %d, out = %q", code, out.String())
	}
	return out.String()
}

func countConvFiles(t *testing.T, profDir string) int {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(profDir, "conversations"))
	if err != nil {
		t.Fatalf("read conversations: %v", err)
	}
	n := 0
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".json") {
			n++
		}
	}
	return n
}

func waitTitle(t *testing.T, s *sliceServer, title string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		for _, it := range s.sessions() {
			if it.Title == title {
				return
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("session title %q never appeared", title)
}

// TestSRV5Step5bLocalAndRemoteListsStaySeparate 两边会话不共享：远程界面端只列服务器会话，
// 远程会话不落客户端；切回全量端本地视图，本地会话列表原样可用且不见服务器会话。
func TestSRV5Step5bLocalAndRemoteListsStaySeparate(t *testing.T) {
	// 1. 本地全量端 profile 里已有自己的会话。
	localDir := t.TempDir()
	localLLM := newSliceLLM(t, textReply("本地回答"))
	writeConfig(t, localDir, localLLM.srv.URL, "m")
	if out := runLocalRepl(t, localDir, "本地专用开场白\n/quit\n"); !strings.Contains(out, "本地回答") {
		t.Fatalf("local answer missing: %q", out)
	}
	localProf := filepath.Join(localDir, "profiles", "default")
	before := countConvFiles(t, localProf)
	if before != 1 {
		t.Fatalf("local conversations = %d, want 1", before)
	}

	// 2. 服务器有自己的会话与标题；远程界面端只看得到服务器的列表。
	srvLLM := newSliceLLM(t)
	s := startSliceServer(t, srvLLM)
	a := s.connectUI(t, "dev-a", "laptop-a")
	a.f.sendText("/title 服务器专用标题")
	waitTitle(t, s, "服务器专用标题")
	for _, it := range a.c.SessionsList() {
		if it.Title == "本地专用开场白" {
			t.Fatalf("remote UI lists local session: %+v", it)
		}
	}
	if got := countConvFiles(t, localProf); got != before {
		t.Fatalf("remote session leaked into client profile: conversations %d -> %d", before, got)
	}
	s.stop()

	// 3. 切回本地全量端：本地列表原样，看不见服务器会话。
	out := runLocalRepl(t, localDir, "/list\n/quit\n")
	if !strings.Contains(out, "本地专用开场白") {
		t.Fatalf("local list missing local session: %q", out)
	}
	if strings.Contains(out, "服务器专用标题") {
		t.Fatalf("local list shows server session: %q", out)
	}
}
