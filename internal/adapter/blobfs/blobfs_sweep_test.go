package blobfs

// blobfs_sweep_test.go 人工清理（BLOBGC）：列库内文件、按 keep + 宽限期删无引用文件，
// 不碰 Put 的临时文件与刚写入的字节。

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
)

// TestFilesAndSweep 库内清单只认哈希名；清理删无引用的旧文件、放过有引用的与宽限期内的。
func TestFilesAndSweep(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	s, err := New(dir)
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	live := mustPut(t, s, "live")
	old := mustPut(t, s, "old-orphan")
	fresh := mustPut(t, s, "fresh-orphan")
	// 把孤儿之一推到宽限期之外（真实运行时由时间自然产生，测试里直接改 mtime）。
	before := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(filepath.Join(dir, old.Hash), before, before); err != nil {
		t.Fatalf("chtimes: %v", err)
	}
	// Put 残留的临时文件：清理不认它（不是哈希名）。
	tmp := filepath.Join(dir, ".put-stale.tmp")
	if err := os.WriteFile(tmp, []byte("half"), 0o600); err != nil {
		t.Fatalf("write tmp: %v", err)
	}

	files, err := s.Files(ctx)
	if err != nil {
		t.Fatalf("files: %v", err)
	}
	if len(files) != 3 {
		t.Fatalf("Files = %d 条, want 3（临时文件不该列进来）", len(files))
	}
	total := int64(0)
	for _, f := range files {
		total += f.Size
	}
	if want := int64(len("live") + len("old-orphan") + len("fresh-orphan")); total != want {
		t.Fatalf("总字节 = %d, want %d", total, want)
	}

	res, err := s.Sweep(ctx, map[string]bool{live.Hash: true}, time.Hour)
	if err != nil {
		t.Fatalf("sweep: %v", err)
	}
	if res.Files != 1 || res.Bytes != int64(len("old-orphan")) {
		t.Fatalf("Sweep = %+v, want 1 个 / %d 字节", res, len("old-orphan"))
	}
	if ok, _ := s.Stat(ctx, live); !ok {
		t.Fatal("被引用的附件不该删")
	}
	if ok, _ := s.Stat(ctx, fresh); !ok {
		t.Fatal("宽限期内的附件不该删")
	}
	if ok, _ := s.Stat(ctx, old); ok {
		t.Fatal("无引用的旧附件应删掉")
	}
	if _, err := os.Stat(tmp); err != nil {
		t.Fatalf("临时文件不该被清理动到: %v", err)
	}
}

// TestSweepEmptyKeep 空 keep = 只留宽限期内的：再点一次（宽限期已过）能把剩下的清干净。
func TestSweepEmptyKeep(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	s, err := New(dir)
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	ref := mustPut(t, s, "orphan")
	if res, err := s.Sweep(ctx, nil, time.Hour); err != nil || res.Files != 0 {
		t.Fatalf("宽限期内不应删: res = %+v, err = %v", res, err)
	}
	if res, err := s.Sweep(ctx, nil, 0); err != nil || res.Files != 1 {
		t.Fatalf("过宽限期应删掉: res = %+v, err = %v", res, err)
	}
	if ok, _ := s.Stat(ctx, ref); ok {
		t.Fatal("仍存在")
	}
}

func mustPut(t *testing.T, s *Store, body string) conversation.BlobRef {
	t.Helper()
	ref, err := s.Put(context.Background(), bytes.NewReader([]byte(body)), "application/octet-stream", body)
	if err != nil {
		t.Fatalf("put %s: %v", body, err)
	}
	return ref
}
