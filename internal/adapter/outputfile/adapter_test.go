package outputfile

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

func TestDeliverAppendsTextOnly(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	a := New(dir, "notes/mirror.md")
	a.now = func() time.Time {
		return time.Date(2026, 12, 28, 19, 6, 30, 0, time.FixedZone("CST", 8*3600))
	}
	req := port.OutputRequest{
		Session: "sess-1",
		Parts: []conversation.Part{
			{Kind: conversation.PartText, Text: "  first line\n\nsecond line  "},
			{Kind: conversation.PartThinking, Text: "secret thought"},
			{Kind: conversation.PartTool, Tool: &conversation.ToolPart{Name: "job_run", Args: []byte(`{"cmd":"x"}`)}},
			{Kind: conversation.PartText, Text: "tail"},
		},
	}
	if err := a.Deliver(context.Background(), req); err != nil {
		t.Fatalf("deliver: %v", err)
	}
	req2 := port.OutputRequest{
		Session: "sess-2",
		Message: conversation.Message{Content: []conversation.Part{{Kind: conversation.PartText, Text: "fallback body"}}},
	}
	if err := a.Deliver(context.Background(), req2); err != nil {
		t.Fatalf("deliver second: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "notes", "mirror.md"))
	if err != nil {
		t.Fatalf("read mirror: %v", err)
	}
	want := "## 2026-12-28 19:06:30 +08:00 · sess-1\n" +
		"first line\n\nsecond line\n\ntail\n\n" +
		"## 2026-12-28 19:06:30 +08:00 · sess-2\nfallback body\n\n"
	if string(raw) != want {
		t.Fatalf("mirror =\n%q\nwant\n%q", string(raw), want)
	}
	for _, banned := range []string{"secret thought", "job_run", "cmd"} {
		if strings.Contains(string(raw), banned) {
			t.Fatalf("非正文内容进了镜像文件: %q", banned)
		}
	}
}

func TestDeliverSkipsEmptyTextAndDisabledPath(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	a := New(dir, "")
	if err := a.Deliver(context.Background(), port.OutputRequest{
		Parts: []conversation.Part{{Kind: conversation.PartText, Text: "ignored"}},
	}); err != nil {
		t.Fatalf("disabled deliver: %v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("关闭时不应创建文件: %v", entries)
	}

	target := filepath.Join(dir, "m.md")
	a.SetPath(target)
	if err := a.Deliver(context.Background(), port.OutputRequest{
		Parts: []conversation.Part{{Kind: conversation.PartThinking, Text: "only thinking"}},
	}); err != nil {
		t.Fatalf("empty text deliver: %v", err)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("空正文不应创建文件, stat err = %v", err)
	}
	if err := a.Deliver(context.Background(), port.OutputRequest{
		Parts: []conversation.Part{{Kind: conversation.PartText, Text: "kept"}},
	}); err != nil {
		t.Fatalf("enabled deliver: %v", err)
	}
	// 清空路径即停写。
	a.SetPath("  ")
	if err := a.Deliver(context.Background(), port.OutputRequest{
		Parts: []conversation.Part{{Kind: conversation.PartText, Text: "stopped"}},
	}); err != nil {
		t.Fatalf("stopped deliver: %v", err)
	}
	raw, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if !strings.Contains(string(raw), "kept") || strings.Contains(string(raw), "stopped") {
		t.Fatalf("清空路径后仍应停写: %q", string(raw))
	}
}

func TestDeliverWriteFailureReturnsError(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	a := New(dir, dir) // 目标路径是已有目录 → 写文件失败
	err := a.Deliver(context.Background(), port.OutputRequest{
		Parts: []conversation.Part{{Kind: conversation.PartText, Text: "x"}},
	})
	if err == nil || !strings.Contains(err.Error(), dir) {
		t.Fatalf("期望带路径的写失败错误，得到 %v", err)
	}

	blocker := filepath.Join(dir, "blocker")
	if werr := os.WriteFile(blocker, []byte("x"), 0o644); werr != nil {
		t.Fatalf("write blocker: %v", werr)
	}
	b := New(dir, filepath.Join("blocker", "nested", "m.md"))
	if err := b.Deliver(context.Background(), port.OutputRequest{
		Parts: []conversation.Part{{Kind: conversation.PartText, Text: "x"}},
	}); err == nil {
		t.Fatal("父路径是文件时建目录应失败")
	}
}

func TestDeliverConcurrentKeepsBlocksWhole(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	a := New(dir, "m.md")
	a.now = func() time.Time { return time.Date(2026, 12, 28, 19, 0, 0, 0, time.UTC) }
	const n = 24
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			text := "answer-" + string(rune('A'+i))
			if err := a.Deliver(context.Background(), port.OutputRequest{
				Session: "s", Parts: []conversation.Part{{Kind: conversation.PartText, Text: text}},
			}); err != nil {
				t.Errorf("deliver %d: %v", i, err)
			}
		}(i)
	}
	wg.Wait()
	raw, err := os.ReadFile(filepath.Join(dir, "m.md"))
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	chunks := strings.Split(strings.TrimSpace(string(raw)), "## ")
	if len(chunks) != n+1 || chunks[0] != "" {
		t.Fatalf("块数 = %d, want %d", len(chunks)-1, n)
	}
	for _, c := range chunks[1:] {
		lines := strings.SplitN(c, "\n", 2)
		if len(lines) != 2 || len(lines[1]) == 0 {
			t.Fatalf("块被截断或交错: %q", c)
		}
		body := strings.TrimSpace(lines[1])
		if !strings.HasPrefix(body, "answer-") || strings.Count(body, "answer-") != 1 {
			t.Fatalf("块混入其他回答: %q", c)
		}
	}
}

func TestNameAndContextCancel(t *testing.T) {
	t.Parallel()
	a := New(t.TempDir(), "m.md")
	if a.Name() != "file" {
		t.Fatalf("Name = %q", a.Name())
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := a.Deliver(ctx, port.OutputRequest{
		Parts: []conversation.Part{{Kind: conversation.PartText, Text: "x"}},
	}); err == nil {
		t.Fatal("已取消的 ctx 应返回错误")
	}
}
