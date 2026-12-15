//go:build !nogui

package boot

// update_gui_test.go 关于页数据面的接线条件（nogui 构建没有这一段）。

import "testing"

// TestUpdateManagerWithoutProfile 没有 profile 目录（或开关关掉）时不给数据面：
// 关于页显示「本构建没有接版本检查」，不留一个点了没反应的按钮。
func TestUpdateManagerWithoutProfile(t *testing.T) {
	w := &wiring{cfg: loadUpdateConfig(t, `{}`), profileDir: ""}
	if mgr := w.updateManager(); mgr != nil {
		t.Fatal("没有 profile 目录时应返回 nil")
	}
	w = &wiring{cfg: loadUpdateConfig(t, `{"update":{"enabled":false}}`), profileDir: t.TempDir()}
	if mgr := w.updateManager(); mgr != nil {
		t.Fatal("开关关掉时应返回 nil")
	}
	w = &wiring{cfg: loadUpdateConfig(t, `{}`), profileDir: t.TempDir()}
	if mgr := w.updateManager(); mgr == nil {
		t.Fatal("开着且有 profile 时应给数据面")
	}
}
