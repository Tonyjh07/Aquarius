package storejson

// quota_test.go 预算台账与服务目录同放（BUDGET）：quota-*.json 不是会话文件，
// List 与 Audit/AuditDir 都跳过，不能被当成损坏会话或被旧格式检查拦下。

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestQuotaLedgerIgnoredByListAndAudit(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	ctx := context.Background()
	c := mustConv(t)
	if err := s.Save(ctx, c); err != nil {
		t.Fatalf("save: %v", err)
	}
	// 合法台帐与无法解析的 quota 临时残片都不该影响会话列表或体检结果。
	ledger := `{"version":1,"day":"2026-12-21","currencies":{"USD":{"total":1.5,"calls":1}}}`
	if err := os.WriteFile(filepath.Join(s.dir, "quota-2026-12-21.json"), []byte(ledger), 0o644); err != nil {
		t.Fatalf("write ledger: %v", err)
	}
	if err := os.WriteFile(filepath.Join(s.dir, "quota-broken.json"), []byte("{oops"), 0o644); err != nil {
		t.Fatalf("write broken quota: %v", err)
	}

	list, err := s.List(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != 1 || list[0].ID != c.ID {
		t.Fatalf("List = %+v, want 仅会话 %s", list, c.ID)
	}
	total, broken, err := s.Audit(ctx)
	if err != nil {
		t.Fatalf("audit: %v", err)
	}
	if total != 1 || len(broken) != 0 {
		t.Fatalf("Audit total=%d broken=%+v, want 1/空（quota 文件被跳过）", total, broken)
	}
	total, broken, err = AuditDir(ctx, s.dir)
	if err != nil || total != 1 || len(broken) != 0 {
		t.Fatalf("AuditDir total=%d broken=%+v err=%v", total, broken, err)
	}
}

func TestIsQuotaLedgerFile(t *testing.T) {
	for _, name := range []string{"quota-2026-12-21.json", "quota-x.json"} {
		if !isQuotaLedgerFile(name) {
			t.Fatalf("%q 应识别为预算台账", name)
		}
	}
	for _, name := range []string{"quota-2026-12-21.json.bak", "myquota-1.json", "quota-1.txt", "conv-quota-1.json"} {
		if isQuotaLedgerFile(name) {
			t.Fatalf("%q 不应识别为预算台账", name)
		}
	}
}
