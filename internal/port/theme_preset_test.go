package port

import "testing"

// TestThemePresetVocabulary 配色预设词表：顺序稳定、Canonical 归一大小写与空白并拒
// 词表外值、Normalize 读侧缺失/未知回落默认 aqua。
func TestThemePresetVocabulary(t *testing.T) {
	want := []string{"aqua", "amber", "forest", "plum"}
	got := ThemePresetValues()
	if len(got) != len(want) {
		t.Fatalf("ThemePresetValues len = %d, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("ThemePresetValues[%d] = %q, want %q", i, got[i], want[i])
		}
		if n, ok := CanonicalThemePreset("  " + want[i] + " "); !ok || n != want[i] {
			t.Errorf("Canonical(%-8q) = (%q,%v), want (%q,true)", want[i], n, ok, want[i])
		}
		if n := NormalizeThemePreset(want[i]); n != want[i] {
			t.Errorf("Normalize(%q) = %q", want[i], n)
		}
	}
	if n, ok := CanonicalThemePreset(" Forest "); !ok || n != ThemePresetForest {
		t.Errorf("Canonical 应归一大小写与空白: (%q,%v)", n, ok)
	}
	for _, bad := range []string{"", "neon", "default", "aqua dark"} {
		if n, ok := CanonicalThemePreset(bad); ok {
			t.Errorf("Canonical(%q) 应拒写，却返回 %q", bad, n)
		}
		if n := NormalizeThemePreset(bad); n != ThemePresetDefault {
			t.Errorf("Normalize(%q) = %q, want %q", bad, n, ThemePresetDefault)
		}
	}
}
