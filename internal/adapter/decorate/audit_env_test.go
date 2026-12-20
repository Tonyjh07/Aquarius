package decorate

// audit_env_test.go SRV4b：bind 审计与工具审计的 env 字段（旧行不带字段兼容）。

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

func TestAuditEnvBindAndToolEnv(t *testing.T) {
	a, err := NewAudit(filepath.Join(t.TempDir(), "audit.log"), 0)
	if err != nil {
		t.Fatalf("new audit: %v", err)
	}
	defer a.Close()

	a.EnvBind("s1", "env-1", "user", "user", "gui")
	r := AuditTool(&fakeRunner{res: tool.Result{OK: true}}, a)
	if _, err := r.Execute(port.WithEnvBinding(context.Background(), port.EnvBinding{ID: "env-1"}), tool.Call{Name: "file_read"}); err != nil {
		t.Fatalf("execute: %v", err)
	}
	if _, err := r.Execute(context.Background(), tool.Call{Name: "file_read"}); err != nil {
		t.Fatalf("execute local: %v", err)
	}
	lines := readLines(t, a.path)
	if len(lines) != 3 {
		t.Fatalf("lines = %d, want 3", len(lines))
	}
	b := lines[0]
	if b.Kind != "bind" || b.SessionID != "s1" || b.Env != "env-1" || b.EnvSource != "user" ||
		b.Actor != "user" || b.Client != "gui" || b.Action != "bind" || !b.OK {
		t.Fatalf("bind line = %+v", b)
	}
	if lines[1].Kind != "tool" || lines[1].Env != "env-1" {
		t.Fatalf("env tool line = %+v", lines[1])
	}
	if lines[2].Kind != "tool" || lines[2].Env != "" || lines[2].EnvSource != "" {
		t.Fatalf("local tool line must omit env: %+v", lines[2])
	}
}

func TestAuditConfirmLost(t *testing.T) {
	a, err := NewAudit(filepath.Join(t.TempDir(), "audit.log"), 0)
	if err != nil {
		t.Fatalf("new audit: %v", err)
	}
	defer a.Close()
	a.ConfirmLost("s1", "h-old", "rep-new")
	lines := readLines(t, a.path)
	if len(lines) != 1 || lines[0].Kind != "confirm" || lines[0].Action != "lost_after_restart" ||
		lines[0].SessionID != "s1" || lines[0].Target != "h-old" || lines[0].Err != "rep-new" {
		t.Fatalf("confirm lost line = %+v", lines[0])
	}
}
