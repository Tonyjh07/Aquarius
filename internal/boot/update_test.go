package boot

// update_test.go 版本检查在装配根的三条边界：开关、地址、内嵌插件名。

import (
	"encoding/json"
	"testing"
)

// loadUpdateConfig 从一段 JSON 读配置（只关心 update 段）。
func loadUpdateConfig(t *testing.T, raw string) *fileConfig {
	t.Helper()
	var cfg fileConfig
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	return &cfg
}

// TestUpdateEnabledDefault 键缺失 = 开；显式 false 才关（这条决定了发布产物默认会不会查）。
func TestUpdateEnabledDefault(t *testing.T) {
	cases := []struct {
		raw  string
		want bool
	}{
		{`{}`, true},
		{`{"update":{}}`, true},
		{`{"update":{"enabled":true}}`, true},
		{`{"update":{"enabled":false}}`, false},
	}
	for _, c := range cases {
		if got := loadUpdateConfig(t, c.raw).updateEnabled(); got != c.want {
			t.Errorf("%s：enabled = %v, want %v", c.raw, got, c.want)
		}
	}
}

// TestUpdateRepo 空 = 内置缺省仓库；写了就原样用（镜像 / 私有仓 / 测试地址）。
func TestUpdateRepo(t *testing.T) {
	if got := loadUpdateConfig(t, `{}`).updateRepo(); got != defaultUpdateRepo {
		t.Errorf("缺省仓库 = %q", got)
	}
	if got := loadUpdateConfig(t, `{"update":{"repo":"  https://github.com/o/r  "}}`).updateRepo(); got != "https://github.com/o/r" {
		t.Errorf("自定义仓库 = %q（应去空白后原样使用）", got)
	}
}

// TestBuildPluginNames 默认构建没有内嵌插件（发布产物不含第三方插件的那条保证）。
func TestBuildPluginNames(t *testing.T) {
	saved := extFactories
	extFactories = nil
	defer func() { extFactories = saved }()
	if names := buildPluginNames(); len(names) != 0 {
		t.Fatalf("默认构建应无内嵌插件，实际 %v", names)
	}
}
