package uigui

import (
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

// TestPageHasGlobalSave 无全局表单字段的页不渲染底栏（保存并应用），其余页保留。
func TestPageHasGlobalSave(t *testing.T) {
	noSave := map[string]bool{
		"memory": true, "session": true, "plugins": true, "logs": true, "storage": true, "backup": true,
	}
	for p := 0; p < settingsPageCount; p++ {
		key := settingsPages[p].Key()
		if got := pageHasGlobalSave(p); got == noSave[key] {
			t.Errorf("page %s: pageHasGlobalSave = %v, want %v", key, got, !noSave[key])
		}
	}
}

// TestNavGroupHeads 左栏分组头覆盖且有序，并且每个标题在 zh/en 两表都有文案。
func TestNavGroupHeads(t *testing.T) {
	last := -1
	for p := 0; p < settingsPageCount; p++ {
		key, ok := navGroupTitle(p)
		if !ok {
			continue
		}
		if p <= last {
			t.Fatalf("分组头次序错乱: page %d after %d", p, last)
		}
		last = p
		if got := i18n.T(key); got == "" || got == key {
			t.Errorf("缺分组文案 %s", key)
		}
	}
	if _, ok := navGroupTitle(pageGeneral); !ok {
		t.Fatal("首组应从「常规」开始")
	}
	if last != pageAdv {
		t.Fatalf("末组应落在「高级」，got page %d", last)
	}
}
