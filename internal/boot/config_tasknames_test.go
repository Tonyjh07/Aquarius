package boot

// config_tasknames_test.go 旧任务工具名的加载迁移（TASK）：permissions.overrides、
// tools.disabled、tools.defer 里的 term_exec/job_start 并入 job_run、job_status 并入
// job_list，并写回磁盘，旧策略不静默失效。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLegacyToolNamesMigration(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	raw := `{
		"note": "keep-me",
		"permissions": {
			"level": "strict",
			"overrides": [
				{"origin": "toolrun", "tool": "term_exec", "mode": "allow"},
				{"origin": "toolrun", "tool": "job_start", "mode": "ask"},
				{"origin": "toolrun", "tool": "job_status", "mode": "assist"},
				{"origin": "toolrun", "tool": "job_run", "mode": "assist"}
			]
		},
		"tools": {
			"disabled": ["term_exec", "job_start", "file_read"],
			"defer": {"term_exec": true, "job_status": false, "job_run": false, "mcp:*": true}
		}
	}`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadConfig(path)
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if got := strings.Join(cfg.Tools.Disabled, ","); got != "job_run,file_read" {
		t.Fatalf("tools.disabled = %q, want job_run,file_read", got)
	}
	if cfg.Tools.Defer == nil {
		t.Fatal("tools.defer 不应消失")
	}
	d := *cfg.Tools.Defer
	// 显式写的 job_run=false 优先于旧名映射进来的 true。
	if v, ok := d["job_run"]; !ok || v {
		t.Fatalf("defer[job_run] = %v (ok=%v), want 显式 false 保留", v, ok)
	}
	if v, ok := d["job_list"]; !ok || v {
		t.Fatalf("defer[job_list] = %v (ok=%v), want false", v, ok)
	}
	if v, ok := d["mcp:*"]; !ok || !v {
		t.Fatalf("defer[mcp:*] = %v (ok=%v), want true", v, ok)
	}
	for _, old := range []string{"term_exec", "job_start", "job_status"} {
		if _, ok := d[old]; ok {
			t.Fatalf("defer 残留旧名 %q: %v", old, d)
		}
	}
	// 重复映射到 job_run 取更严档位：term_exec=allow 与 job_start=ask 并存 → ask。
	// 显式 job_run=assist 也映射后合并，最终只留 job_run=ask 与 job_list=assist。
	if len(cfg.Permissions.Overrides) != 2 {
		t.Fatalf("overrides = %+v, want 2 条", cfg.Permissions.Overrides)
	}
	o0, o1 := cfg.Permissions.Overrides[0], cfg.Permissions.Overrides[1]
	if o0.Tool != "job_run" || o0.Mode != "ask" {
		t.Fatalf("overrides[0] = %+v, want job_run ask", o0)
	}
	if o1.Tool != "job_list" || o1.Mode != "assist" {
		t.Fatalf("overrides[1] = %+v, want job_list assist", o1)
	}
	// 写回磁盘：旧名消失，无关字段保留。
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	written := string(data)
	for _, old := range []string{"term_exec", "job_start", "job_status"} {
		if strings.Contains(written, old) {
			t.Fatalf("写回文件仍含旧名 %q:\n%s", old, written)
		}
	}
	if !strings.Contains(written, "job_run") || !strings.Contains(written, "job_list") ||
		!strings.Contains(written, "keep-me") {
		t.Fatalf("写回文件缺新名或丢了无关键:\n%s", written)
	}
	// 再加载一次不改写（幂等）。
	if _, err := loadConfig(path); err != nil {
		t.Fatalf("second loadConfig: %v", err)
	}
	data2, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data2) != written {
		t.Fatalf("二次加载改写了已迁移配置:\n前: %s\n后: %s", written, data2)
	}
}

// TestLegacyToolNamesNoLegacyNoWrite 无旧名的配置不触发写回。
func TestLegacyToolNamesNoLegacyNoWrite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	raw := `{"tools": {"disabled": ["file_read"]}}`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	before, _ := os.Stat(path)
	cfg, err := loadConfig(path)
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if len(cfg.Tools.Disabled) != 1 || cfg.Tools.Disabled[0] != "file_read" {
		t.Fatalf("disabled = %v", cfg.Tools.Disabled)
	}
	data, _ := os.ReadFile(path)
	if string(data) != raw {
		t.Fatalf("无旧名配置被改写:\n%s", data)
	}
	_ = before
}
