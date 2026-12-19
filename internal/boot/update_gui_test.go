//go:build !nogui

package boot

// update_gui_test.go 关于页数据面的接线条件（nogui 构建没有这一段）。

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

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

// TestUpdateBlocked 一键更新的两道拦截：带内嵌插件的构建、开发构建。
func TestUpdateBlocked(t *testing.T) {
	mgr := updateAdmin{w: &wiring{cfg: loadUpdateConfig(t, `{}`)}, current: "v1.6.0"}
	if got := mgr.Blocked(); got != "" {
		t.Fatalf("普通构建不该被挡住：%q", got)
	}
	dev := updateAdmin{w: mgr.w, current: "dev"}
	if got := dev.Blocked(); got != i18n.T("ui.page.about.blocked_dev") {
		t.Fatalf("开发构建应被挡住：%q", got)
	}
	empty := updateAdmin{w: mgr.w}
	if got := empty.Blocked(); got == "" {
		t.Fatal("空版本号应被挡住")
	}
	// 「带内嵌插件」那条分支取决于编译期接入的插件，测试进程里为空——它的成句与拦截
	// 在 uigui 侧按注入的原因验证（行与按钮都换成一句说明）。
}

// TestUpdateAutoRoundTrip 开关默认关，写回后读得回来，其它键不受影响。
func TestUpdateAutoRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(`{"model":{"name":"m1"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	mgr := updateAdmin{w: &wiring{cfgPath: path}}
	if mgr.Auto() {
		t.Fatal("键缺失时应是关")
	}
	if err := mgr.SetAuto(true); err != nil {
		t.Fatal(err)
	}
	if !mgr.Auto() {
		t.Fatal("写回之后应是开")
	}
	cfg, err := loadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Update.Auto == nil || !*cfg.Update.Auto {
		t.Fatalf("配置里的 update.auto = %v", cfg.Update.Auto)
	}
	if cfg.Model.Name != "m1" {
		t.Fatalf("写回动了别的键：model.name = %q", cfg.Model.Name)
	}
	if err := mgr.SetAuto(false); err != nil {
		t.Fatal(err)
	}
	if mgr.Auto() {
		t.Fatal("关掉之后应是关")
	}
}
