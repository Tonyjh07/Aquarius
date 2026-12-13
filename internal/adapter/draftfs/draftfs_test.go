package draftfs

// draftfs_test.go 草稿目录（DRAFT/D397）：往返、空即删、ID 白名单、上限、启动清理。

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
)

const sid = conversation.ID("01JQZ0R5T8K3M4N5P6Q7R8S9TA")

// TestRoundTrip 存进去、读出来；覆盖写取新值；清掉之后读回空串。
func TestRoundTrip(t *testing.T) {
	t.Parallel()
	s := Open(t.TempDir())
	if got, err := s.Load(sid); err != nil || got != "" {
		t.Fatalf("没有草稿时 Load = %q, %v；想要空串", got, err)
	}
	if err := s.Save(sid, "half-typed\nsecond line"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Load(sid); got != "half-typed\nsecond line" {
		t.Fatalf("Load = %q，换行没保住", got)
	}
	if err := s.Save(sid, "edited"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Load(sid); got != "edited" {
		t.Fatalf("覆盖写之后 Load = %q", got)
	}
	if err := s.Clear(sid); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Load(sid); got != "" {
		t.Fatalf("清理之后 Load = %q", got)
	}
	if err := s.Clear(sid); err != nil { // 重复清理不算错（发送后与退出时都会调到）
		t.Fatalf("重复 Clear 报错: %v", err)
	}
}

// TestEmptySaveRemovesFile 空文本不落文件：删光了字就该没有草稿，不留一个空文件。
func TestEmptySaveRemovesFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s := Open(dir)
	if err := s.Save(sid, "text"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, string(sid)+suffix)); err != nil {
		t.Fatalf("草稿文件不在: %v", err)
	}
	for _, text := range []string{"", "   ", "\n\n"} {
		if err := s.Save(sid, "reset"); err != nil {
			t.Fatal(err)
		}
		if err := s.Save(sid, text); err != nil {
			t.Fatalf("Save(%q) 报错: %v", text, err)
		}
		if _, err := os.Stat(filepath.Join(dir, string(sid)+suffix)); !os.IsNotExist(err) {
			t.Fatalf("Save(%q) 之后文件还在（err=%v）", text, err)
		}
	}
}

// TestRejectsTraversal ID 是拼接路径的输入，一律当不可信：越界字符直接拒，且不落文件。
func TestRejectsTraversal(t *testing.T) {
	t.Parallel()
	parent := t.TempDir()
	dir := filepath.Join(parent, "drafts")
	s := Open(dir)
	bad := []conversation.ID{
		"",
		"../../etc/passwd",
		"..",
		"a/b",
		`a\b`,
		"a b",
		"a.txt",
		conversation.ID(strings.Repeat("A", 65)),
	}
	for _, id := range bad {
		if err := s.Save(id, "x"); !errors.Is(err, ErrBadID) {
			t.Fatalf("Save(%q) = %v，想要 ErrBadID", id, err)
		}
		if _, err := s.Load(id); !errors.Is(err, ErrBadID) {
			t.Fatalf("Load(%q) = %v，想要 ErrBadID", id, err)
		}
	}
	// 目录里不该有任何东西：越界的那几次连文件都没建。
	if ents, err := os.ReadDir(dir); err == nil && len(ents) != 0 {
		t.Fatalf("草稿目录里多出了 %d 个文件", len(ents))
	}
}

// TestTooLargeIsRefused 超出上限不落盘，报一个能分辨的错（界面据此静默）。
func TestTooLargeIsRefused(t *testing.T) {
	t.Parallel()
	s := Open(t.TempDir())
	big := strings.Repeat("x", MaxBytes+1)
	if err := s.Save(sid, big); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("Save(超限) = %v，想要 ErrTooLarge", err)
	}
	if got, _ := s.Load(sid); got != "" {
		t.Fatal("超限的草稿不该落盘")
	}
}

// TestSaveLeavesNoTemp 原子写不该在目录里留下临时文件（留着的话下次启动会当成陌生文件）。
func TestSaveLeavesNoTemp(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s := Open(dir)
	for i := 0; i < 5; i++ {
		if err := s.Save(sid, "内容"+strings.Repeat("x", i)); err != nil {
			t.Fatal(err)
		}
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ents {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Fatalf("留下了临时文件 %s", e.Name())
		}
	}
}

// TestPruneDropsStaleAndExcess 启动清理：超期（30 天没写）与超量（超过 200 份）的都丢掉，
// 只留最近的 keep 份；别的后缀不碰。
func TestPruneDropsStaleAndExcess(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-stale - time.Hour)
	staleName := filepath.Join(dir, "OLD"+suffix)
	if err := os.WriteFile(staleName, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(staleName, old, old); err != nil {
		t.Fatal(err)
	}
	keepMe := filepath.Join(dir, "NOTES.md")
	if err := os.WriteFile(keepMe, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	// 205 份新的，写入时间依次递增，方便核对留下的是哪 200 份。
	base := time.Now().Add(-time.Hour)
	for i := 0; i < keep+5; i++ {
		name := filepath.Join(dir, padID(i)+suffix)
		if err := os.WriteFile(name, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		ts := base.Add(time.Duration(i) * time.Minute)
		if err := os.Chtimes(name, ts, ts); err != nil {
			t.Fatal(err)
		}
	}
	Open(dir) // 清理发生在 Open

	if _, err := os.Stat(staleName); !os.IsNotExist(err) {
		t.Fatal("超期草稿没被清掉")
	}
	if _, err := os.Stat(keepMe); err != nil {
		t.Fatal("非草稿文件被误删")
	}
	for i := 0; i < 5; i++ { // 最旧的五份应被清掉
		if _, err := os.Stat(filepath.Join(dir, padID(i)+suffix)); !os.IsNotExist(err) {
			t.Fatalf("第 %d 份（最旧）没被清掉", i)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, padID(keep+4)+suffix)); err != nil {
		t.Fatal("最新的一份被清掉了")
	}
}

// padID 造一个合法的假会话 ID（26 位、定长，便于按序号比较）。
func padID(i int) string {
	head := "01JQZ0R5T8K3M4N5P6Q7R8S9"
	return head + string(rune('A'+i%26)) + string(rune('A'+i/26))
}
