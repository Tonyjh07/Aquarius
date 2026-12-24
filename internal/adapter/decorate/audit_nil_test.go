package decorate

// 审计句柄为 nil 时的安全面（§8）：装配层在 audit.log 开不出来时留的就是 nil，
// 调用方（LLM 装饰器、策略写入、判定记录）不该为此到处判空。

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestNilAuditIsSafe(t *testing.T) {
	var a *Audit
	if err := a.Close(); err != nil {
		t.Fatalf("nil 审计关闭应返回 nil，实际 %v", err)
	}
	// 下面三个入口都是生产路径上会走到的：策略写入、判定记录、单行追加。
	a.Policy("user", "write", "allow", "workdir", "write", "", true, "")
	a.Decide(DecideRecord{})
	a.Secret("m/x", "model", true, "")
	a.PluginSecret("demo", "token", "put", 12, true, "")
	a.Plugin("web", "enable", "user", "plugin", true, "")
	a.ConfigSetting("permissions.max", "none", "strict", "user", "gui")
	if err := a.record(auditLine{Kind: "llm"}); !errors.Is(err, errAuditClosed) {
		t.Fatalf("nil 审计追加应报已关闭，实际 %v", err)
	}
}

// TestAuditConfigLine PERM：上限变更记成 kind=config，顶层带名称、归属与动作，载荷带新旧值。
func TestAuditConfigLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.log")
	a, err := NewAudit(path, 0)
	if err != nil {
		t.Fatalf("new audit: %v", err)
	}
	a.ConfigSetting("permissions.max", "none", "strict", "user", "gui")
	if err := a.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	lines := readLines(t, path)
	if len(lines) != 1 {
		t.Fatalf("行数 = %d, want 1", len(lines))
	}
	ln := lines[0]
	if ln.Kind != "config" || ln.Name != "permissions.max" || ln.Actor != "user" || ln.Client != "gui" {
		t.Fatalf("config 行 = %+v", ln)
	}
	if ln.Config == nil || ln.Config.Old != "none" || ln.Config.New != "strict" {
		t.Fatalf("config 载荷 = %+v", ln.Config)
	}
}

// TestAuditSecretLine kind=secret：只有名字与来源，没有值（SEC-7）。
func TestAuditSecretLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.log")
	a, err := NewAudit(path, 0)
	if err != nil {
		t.Fatalf("new audit: %v", err)
	}
	a.Secret("m/KEY", "model", true, "")
	a.Secret("m/BAD", "model", false, "secretbin: only m/ names")
	if err := a.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	lines := readLines(t, path)
	if len(lines) != 2 {
		t.Fatalf("行数 = %d, want 2", len(lines))
	}
	if lines[0].Kind != "secret" || lines[0].Name != "m/KEY" || lines[0].Origin != "model" || !lines[0].OK {
		t.Fatalf("成功行 = %+v", lines[0])
	}
	if lines[1].OK || lines[1].Err == "" {
		t.Fatalf("失败行应带原因: %+v", lines[1])
	}
}

func TestAuditPluginSecretLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.log")
	a, err := NewAudit(path, 0)
	if err != nil {
		t.Fatalf("new audit: %v", err)
	}
	a.PluginSecret("demo", "oauth_token", "put", 42, true, "")
	a.PluginSecret("demo", "oauth_token", "delete", 42, true, "")
	a.PluginSecret("demo", "bad key", "put", 0, false, "invalid key")
	if err := a.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	lines := readLines(t, path)
	if len(lines) != 3 {
		t.Fatalf("行数 = %d, want 3", len(lines))
	}
	ln := lines[0]
	if ln.Kind != "secret" || ln.Plugin != "demo" || ln.Name != "oauth_token" || ln.Origin != "plugin" ||
		ln.Action != "put" || ln.Bytes != 42 || !ln.OK {
		t.Fatalf("put 行 = %+v", ln)
	}
	if lines[1].Action != "delete" || lines[1].Bytes != 42 || lines[1].Plugin != "demo" {
		t.Fatalf("delete 行 = %+v", lines[1])
	}
	if lines[2].OK || lines[2].Err == "" || lines[2].Bytes != 0 {
		t.Fatalf("失败行 = %+v", lines[2])
	}
}

func TestAuditPluginLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.log")
	a, err := NewAudit(path, 0)
	if err != nil {
		t.Fatalf("new audit: %v", err)
	}
	a.Plugin("app", "auto-disable", "system", "plugin", true, "")
	a.Plugin("app", "enable", "user", "gui", false, "缺少依赖 base")
	if err := a.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	lines := readLines(t, path)
	if len(lines) != 2 {
		t.Fatalf("行数 = %d, want 2", len(lines))
	}
	if lines[0].Kind != "plugin" || lines[0].Name != "app" || lines[0].Action != "auto-disable" ||
		lines[0].Actor != "system" || lines[0].Client != "plugin" || !lines[0].OK {
		t.Fatalf("成功行 = %+v", lines[0])
	}
	if lines[1].OK || lines[1].Err == "" || lines[1].Action != "enable" || lines[1].Actor != "user" {
		t.Fatalf("失败行 = %+v", lines[1])
	}
}
