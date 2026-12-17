package boot

import (
	"os"
	"path/filepath"
	"testing"
)

// TestTasksConfigDefaults 缺省（键缺失）两个任务开关都按开处理。
func TestTasksConfigDefaults(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(`{"limits":{"tool_timeout_sec":30}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadConfig(path)
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if !cfg.Tasks.notifyEnabled() || !cfg.Tasks.autoBackgroundEnabled() {
		t.Fatalf("缺省任务开关应都开: %+v", cfg.Tasks)
	}
}

// TestTasksConfigExplicitOff 显式关掉后按配置生效。
func TestTasksConfigExplicitOff(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	raw := `{"tasks":{"notify":false,"auto_background":false}}`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadConfig(path)
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.Tasks.notifyEnabled() || cfg.Tasks.autoBackgroundEnabled() {
		t.Fatalf("显式关闭应生效: %+v", cfg.Tasks)
	}
}
