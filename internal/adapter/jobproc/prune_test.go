package jobproc

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestPruneLogsByCountAndAge 启动清理：超过份数上限或天数上限的旧日志被删，受台账保护的
// 与不是任务日志的文件保持不动。
func TestPruneLogsByCountAndAge(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	files := []struct {
		name string
		age  time.Duration
	}{
		{"j001.log", 4 * 24 * time.Hour}, // 太旧且超份数：删
		{"j002.log", 36 * time.Hour},     // 未超天数但超份数：删
		{"j003.log", 2 * time.Hour},      // 两份保留内：留
		{"j004.log", time.Hour},          // 最新：留
		{"notes.txt", 30 * 24 * time.Hour},
	}
	for _, f := range files {
		p := filepath.Join(dir, f.name)
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		mt := now.Add(-f.age)
		if err := os.Chtimes(p, mt, mt); err != nil {
			t.Fatal(err)
		}
	}
	m, err := New(dir, Options{LogMaxFiles: 2, LogMaxAge: 48 * time.Hour})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer m.Close()
	exists := func(name string) bool {
		_, err := os.Stat(filepath.Join(dir, name))
		return err == nil
	}
	for _, gone := range []string{"j001.log", "j002.log"} {
		if exists(gone) {
			t.Fatalf("%s 应被清理", gone)
		}
	}
	for _, kept := range []string{"j003.log", "j004.log", "notes.txt"} {
		if !exists(kept) {
			t.Fatalf("%s 不该被清理", kept)
		}
	}
}

// TestPruneLogsProtectsLedger 台账里尚未收尾任务的日志即使又旧又超份数也不删。
func TestPruneLogsProtectsLedger(t *testing.T) {
	dir := t.TempDir()
	oldPath := filepath.Join(dir, "j001.log")
	freshPath := filepath.Join(dir, "j002.log")
	for _, p := range []string{oldPath, freshPath} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-30 * 24 * time.Hour)
	if err := os.Chtimes(oldPath, old, old); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ledgerName), []byte(`{
		"version":1,
		"entries":[{"id":"j001","command":"srv","log_path":`+quoteJSON(oldPath)+`}]
	}`), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := New(dir, Options{LogMaxFiles: 1, LogMaxAge: 24 * time.Hour})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer m.Close()
	if _, err := os.Stat(oldPath); err != nil {
		t.Fatalf("台账里的日志被误删: %v", err)
	}
	if _, err := os.Stat(freshPath); err != nil {
		t.Fatalf("最新日志被误删: %v", err)
	}
}

func quoteJSON(s string) string {
	b := make([]byte, 0, len(s)+2)
	b = append(b, '"')
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\\' || c == '"' {
			b = append(b, '\\')
		}
		b = append(b, c)
	}
	return string(append(b, '"'))
}
