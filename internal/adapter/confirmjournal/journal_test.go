package confirmjournal

import (
	"os"
	"path/filepath"
	"testing"
)

// TestJournalPersistsAndClears 标记落盘、重开可读、清理后文件同步；Clear/Remove 幂等。
func TestJournalPersistsAndClears(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "pending-confirms.json")
	j, err := Open(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if len(j.Pending()) != 0 {
		t.Fatal("new journal not empty")
	}
	if err := j.Mark("s1", "h1"); err != nil {
		t.Fatalf("mark: %v", err)
	}
	if err := j.Mark("s2", "h2"); err != nil {
		t.Fatalf("mark s2: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("journal file not written: %v", err)
	}

	// 重启：重新打开读到两条标记，顺序稳定。
	j2, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	p := j2.Pending()
	if len(p) != 2 || p[0].Session != "s1" || p[0].Head != "h1" || p[1].Session != "s2" || p[1].Head != "h2" {
		t.Fatalf("pending after reopen = %+v", p)
	}
	if p[0].At.IsZero() {
		t.Fatal("marker timestamp not recorded")
	}

	if err := j2.Clear("s1"); err != nil {
		t.Fatalf("clear: %v", err)
	}
	if err := j2.Clear("s1"); err != nil {
		t.Fatalf("clear twice should be idempotent: %v", err)
	}
	if err := j2.Remove("s2"); err != nil {
		t.Fatalf("remove: %v", err)
	}
	j3, err := Open(path)
	if err != nil {
		t.Fatalf("reopen empty: %v", err)
	}
	if got := j3.Pending(); len(got) != 0 {
		t.Fatalf("pending after clears = %+v", got)
	}
}

// TestJournalRejectsCorruptFile 损坏的 sidecar 报错（由 boot 降级为不启用，不静默丢历史）。
func TestJournalRejectsCorruptFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pending-confirms.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path); err == nil {
		t.Fatal("corrupt journal should fail to open")
	}
}
