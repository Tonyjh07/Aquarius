package boot

// presets_test.go 提示词预设（PRESET）：config 到目录的展开与名字校验。

import (
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/app"
)

// TestPresetCatalogCompose 预设展开：每个预设用自己的 persona 引用与称呼；
// 空名字是全局规格；未知名字 ok=false；名字排序。
func TestPresetCatalogCompose(t *testing.T) {
	base := app.PromptSpec{
		Legacy: "GLOBAL RULES",
		Modules: map[string]app.PromptModule{
			"work": {Text: "WORK RULES"},
		},
	}
	cat := newPresetCatalog(base, app.RuntimeEnv{}, map[string]promptPresetConfig{
		"work": {UserName: "小明", Persona: []string{"@default", "work"}},
		"free": {Persona: []string{"@env"}},
	})
	if names := cat.Names(); strings.Join(names, ",") != "free,work" {
		t.Fatalf("名字 = %v", names)
	}
	global, ok := cat.Compose("")
	if !ok || !strings.Contains(global, "GLOBAL RULES") {
		t.Fatalf("全局 = %q ok=%v", global, ok)
	}
	work, ok := cat.Compose("work")
	if !ok || !strings.Contains(work, "WORK RULES") {
		t.Fatalf("work = %q ok=%v", work, ok)
	}
	if work == global {
		t.Fatal("预设展开结果与全局相同")
	}
	if _, ok := cat.Compose("nope"); ok {
		t.Fatal("未知预设应报 ok=false")
	}
}

// TestPresetNamesRejectAt 预设名不得以 @ 开头（保留给内置模块）。
func TestPresetNamesRejectAt(t *testing.T) {
	cfg := &fileConfig{Prompts: promptsConfig{Presets: map[string]promptPresetConfig{"@bad": {}}}}
	if _, err := cfg.presetNames(); err == nil {
		t.Fatal("以 @ 开头的预设名应被拒")
	}
}
