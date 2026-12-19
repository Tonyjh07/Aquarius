package boot

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/port/uiapi"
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

// TestSettingsSavePreservesTasks 设置窗保存只改自己认识的段，tasks 配置原样保留。
func TestSettingsSavePreservesTasks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	raw := strings.Replace(defaultConfig,
		`"tasks": { "notify": true, "auto_background": true }`,
		`"tasks": { "notify": false, "auto_background": false }`, 1)
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := persistSettingsTextKeys(path, uiapi.SettingsPatch{}); err != nil {
		t.Fatalf("persistSettingsTextKeys: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var saved struct {
		Tasks struct {
			Notify         *bool `json:"notify"`
			AutoBackground *bool `json:"auto_background"`
		} `json:"tasks"`
	}
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatalf("解析保存后的 config: %v", err)
	}
	if saved.Tasks.Notify == nil || *saved.Tasks.Notify ||
		saved.Tasks.AutoBackground == nil || *saved.Tasks.AutoBackground {
		t.Fatalf("设置窗保存改动了 tasks 段: %+v", saved.Tasks)
	}
}
