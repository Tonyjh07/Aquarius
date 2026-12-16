package boot

// presets_test.go 提示词预设（PRESET）：内置五个预设、config 覆盖、名字校验、尾段展开。

import (
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/app"
)

// TestPresetCatalogCompose 预设展开：内置五个可用、用户预设用自己的 persona 引用与称呼；
// 空名字是全局规格；未知名字 ok=false；名字排序；尾注入段一并展开。
func TestPresetCatalogCompose(t *testing.T) {
	base := app.PromptSpec{
		Legacy: "GLOBAL RULES",
		Modules: map[string]app.PromptModule{
			"work": {Text: "WORK RULES\n\n[[tail]]\nWORK TAIL"},
		},
	}
	cat := newPresetCatalog(base, app.RuntimeEnv{}, map[string]promptPresetConfig{
		"work": {UserName: "小明", Persona: []string{"@default", "work"}},
	})
	names := cat.Names()
	for _, want := range []string{"direct", "explain", "formal", "tutor", "work", "writing"} {
		found := false
		for _, n := range names {
			if n == want {
				found = true
			}
		}
		if !found {
			t.Fatalf("预设名缺 %q: %v", want, names)
		}
	}
	if !cat.Builtin("direct") || cat.Builtin("work") {
		t.Fatalf("内置标记不对: direct=%v work=%v", cat.Builtin("direct"), cat.Builtin("work"))
	}
	global, globalTail, ok := cat.Compose("")
	if !ok || !strings.Contains(global, "GLOBAL RULES") || globalTail != "" {
		t.Fatalf("全局 = %q tail=%q ok=%v", global, globalTail, ok)
	}
	work, workTail, ok := cat.Compose("work")
	if !ok || !strings.Contains(work, "WORK RULES") || workTail != "WORK TAIL" {
		t.Fatalf("work = %q tail=%q ok=%v", work, workTail, ok)
	}
	if strings.Contains(work, "WORK TAIL") {
		t.Fatalf("尾段不应进人格首段: %q", work)
	}
	direct, directTail, ok := cat.Compose("direct")
	if !ok || !strings.Contains(direct, "Answer style: direct.") || directTail == "" {
		t.Fatalf("direct = %q tail=%q ok=%v", direct, directTail, ok)
	}
	if strings.Contains(direct, directTail) {
		t.Fatalf("内置预设尾段漏进了首段")
	}
	if _, _, ok := cat.Compose("nope"); ok {
		t.Fatal("未知预设应报 ok=false")
	}
}

// TestPresetOverrideBuiltin 同名配置整条覆盖内置预设。
func TestPresetOverrideBuiltin(t *testing.T) {
	base := app.PromptSpec{Legacy: "GLOBAL RULES"}
	cat := newPresetCatalog(base, app.RuntimeEnv{}, map[string]promptPresetConfig{
		"direct": {Persona: []string{"@default"}},
	})
	if cat.Builtin("direct") {
		t.Fatal("被同名配置覆盖后不应再算内置")
	}
	text, _, ok := cat.Compose("direct")
	if !ok || text != "GLOBAL RULES" {
		t.Fatalf("覆盖后的 direct = %q ok=%v", text, ok)
	}
}

// TestPresetNamesRejectAt 预设名不得以 @ 开头（保留给内置模块）。
func TestPresetNamesRejectAt(t *testing.T) {
	cfg := &fileConfig{Prompts: promptsConfig{Presets: map[string]promptPresetConfig{"@bad": {}}}}
	if _, err := cfg.presetNames(); err == nil {
		t.Fatal("以 @ 开头的预设名应被拒")
	}
}
